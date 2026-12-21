import pTimeout from 'p-timeout';
import { computed, shallowReadonly, shallowRef } from 'vue';
import type { LogApi } from '../../system/log/log-api.js';
import { pluginDependencyBlocks } from './plugin-dependencies-api.js';
import type { InstalledPlugin } from './registry-types.js';

export interface InventoryProvider {
	read(signal: AbortSignal): Promise<{ revision: string; items: readonly InstalledPlugin[] }>;
	subscribe(observer: { updated(revision: string): void; unconfirmed(): void }, signal: AbortSignal): () => void;
}

/** 登录会话拥有安装清单。桌面入口、磁贴与市场窗口使用同一份已确认数据。 */
export class PluginInventoryApi {
	#revision?: string;
	// Revisions are content hashes. A → B → A must still invalidate an in-flight read.
	#notification?: { revision: string };
	#disconnect?: () => void;
	#retry?: ReturnType<typeof setTimeout>;
	readonly #initialDeadline = AbortSignal.timeout(5000);
	readonly #installed = shallowRef<readonly InstalledPlugin[]>();
	readonly #settled = shallowRef(false);
	readonly #read = shallowRef<AbortController>();
	readonly installed = shallowReadonly(this.#installed);
	readonly initialReadSettled = shallowReadonly(this.#settled);
	readonly loading = computed(() => !!this.#read.value);
	readonly byId = computed(
		() => this.#installed.value && new Map(this.#installed.value.map((item) => [item.pluginId, item])),
	);
	readonly dependencyBlocks = computed(() => pluginDependencyBlocks(this.byId.value ?? new Map()));

	constructor(
		private readonly signal: AbortSignal,
		private readonly log: Pick<LogApi, 'report'>,
		private readonly provider: InventoryProvider,
	) {
		signal.addEventListener(
			'abort',
			() => {
				clearTimeout(this.#retry);
				this.#disconnect?.();
			},
			{ once: true },
		);
	}

	connect() {
		this.signal.throwIfAborted();
		this.#disconnect?.();
		this.#disconnect = this.provider.subscribe(
			{
				updated: (revision) => {
					if (this.#notification?.revision !== revision) this.#notification = { revision };
					if (!this.#read.value && revision !== this.#revision) void this.refresh();
				},

				unconfirmed: () => {
					this.#notification = undefined;
				},
			},
			this.signal,
		);
	}

	primaryBlock(pluginId: string) {
		return this.dependencyBlocks.value.get(pluginId)?.[0];
	}

	async refresh(): Promise<void> {
		if (this.signal.aborted) return;
		clearTimeout(this.#retry);
		const requested = this.#notification;
		const previous = this.#read.value;
		const read = new AbortController();
		this.#read.value = read;
		previous?.abort();
		const signal = AbortSignal.any([
			this.signal,
			read.signal,
			this.#settled.value ? AbortSignal.timeout(10000) : this.#initialDeadline,
		]);
		try {
			signal.throwIfAborted();
			const { items, revision } = await pTimeout(this.provider.read(signal), { milliseconds: Infinity, signal });
			if (signal.aborted) return;
			// A different notification during the read may have overtaken the HTTP snapshot.
			// Read again only if the response didn't already include that change.
			if (this.#notification && requested !== this.#notification && revision !== this.#notification.revision) {
				void this.refresh();
				return;
			}
			this.#revision = revision;
			this.#installed.value = items;
		} catch {
			if (!this.signal.aborted && !read.signal.aborted) {
				this.log.report({ source: 'registry', level: 'warn', code: 'REGISTRY_PLUGINS_READ_FAILED' });
				if (this.#notification && this.#notification.revision !== this.#revision)
					this.#retry = setTimeout(() => void this.refresh(), 3000);
			}
		} finally {
			if (this.#read.value === read) {
				this.#read.value = undefined;
				if (!this.signal.aborted) this.#settled.value = true;
			}
		}
	}
}
