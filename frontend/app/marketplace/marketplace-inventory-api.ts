import pTimeout from 'p-timeout';
import { computed, shallowReadonly, shallowRef, watch, type Ref } from 'vue';
import { CodedError } from '../../platform/errors/error-api.js';
import type { LogApi } from '../../platform/log/log-api.js';
import { marketplaceDependencyBlocks } from './marketplace-dependencies.js';
import { MarketplacePluginListSchema } from './marketplace-http-types.js';
import { MarketplacePluginId, type MarketplaceOperation, type MarketplacePlugin } from './marketplace-types.js';

const installedURL = `/api/plugins/${encodeURIComponent(MarketplacePluginId)}/manager/plugins`;

async function readInstalled(signal: AbortSignal) {
	const response = await fetch(installedURL, { signal });
	if (!response.ok) {
		await response.body?.cancel();
		throw new CodedError('MARKETPLACE_PLUGINS_READ_FAILED');
	}
	const result: unknown = await response.json();
	signal.throwIfAborted();
	return MarketplacePluginListSchema.parse(result).items;
}

/** 登录会话拥有安装清单。桌面入口、磁贴与市场窗口使用同一份已确认数据。 */
export class MarketplaceInventoryApi {
	readonly #initialDeadline = AbortSignal.timeout(5000);
	readonly #installed = shallowRef<readonly MarketplacePlugin[]>();
	readonly #settled = shallowRef(false);
	readonly #read = shallowRef<AbortController>();
	readonly installed = shallowReadonly(this.#installed);
	readonly initialReadSettled = shallowReadonly(this.#settled);
	readonly loading = computed(() => !!this.#read.value);
	readonly byId = computed(
		() => this.#installed.value && new Map(this.#installed.value.map((item) => [item.pluginId, item])),
	);
	readonly dependencyBlocks = computed(() => marketplaceDependencyBlocks(this.byId.value ?? new Map()));
	readonly blockedPlugins = computed(() => new Set(this.dependencyBlocks.value.keys()));

	constructor(
		private readonly signal: AbortSignal,
		private readonly log: Pick<LogApi, 'report'>,
	) {}

	primaryBlock(pluginId: string) {
		return this.dependencyBlocks.value.get(pluginId)?.[0];
	}

	async refresh(): Promise<void> {
		if (this.signal.aborted) return;
		const previous = this.#read.value;
		const read = new AbortController();
		this.#read.value = read;
		previous?.abort();
		const signal = AbortSignal.any([
			this.signal,
			read.signal,
			...(this.#settled.value ? [] : [this.#initialDeadline]),
		]);
		try {
			signal.throwIfAborted();
			const items = await pTimeout(readInstalled(signal), { milliseconds: Infinity, signal });
			if (!signal.aborted) this.#installed.value = items;
		} catch {
			if (!this.signal.aborted && !read.signal.aborted)
				this.log.report({ source: 'marketplace', level: 'warn', code: 'MARKETPLACE_PLUGINS_READ_FAILED' });
		} finally {
			if (this.#read.value === read) {
				this.#read.value = undefined;
				if (!this.signal.aborted) this.#settled.value = true;
			}
		}
	}
}

/** 订阅跟随桌面，市场窗口的开关不影响操作完成后的清单更新。 */
export function useMarketplaceInventoryUpdates(
	inventory: MarketplaceInventoryApi,
	operations: Readonly<Ref<readonly MarketplaceOperation[]>>,
	contributions: Readonly<Ref<ReadonlySet<string>>>,
	ready: Readonly<Ref<boolean>>,
): void {
	watch(contributions, (current, previous) => {
		const records = inventory.byId.value;
		// 清单可能先于前端撤销到达，撤销后重新核对是否停用或卸载。
		if (ready.value && records && [...previous].some((id) => !current.has(id) && records.get(id)?.enabled !== true))
			void inventory.refresh();
	});
	watch(operations, (current, previous) => {
		const prior = new Map(previous.map((item) => [item.id, item]));
		if (
			current.some(({ id, state, change, committed }) => {
				const last = prior.get(id);
				if ((state === 'succeeded' || state === 'failed') && last?.state !== state) return true;
				return (
					committed && !last?.committed && (change.action === 'set-enabled' || change.action === 'uninstall')
				);
			})
		)
			void inventory.refresh();
	});
}
