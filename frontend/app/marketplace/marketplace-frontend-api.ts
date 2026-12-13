import pTimeout from 'p-timeout';
import { shallowRef } from 'vue';
import type { LogApi } from '../../platform/log/log-api.js';
import type { BrowserPluginTarget, PluginBackendState } from '../../plugin/runtime/plugin-browser-api.js';
import {
	PluginRuntimeListSchema,
	PluginRuntimeStateTopic,
	type PluginRuntimeInfo,
} from '../../plugin/runtime/plugin-state-types.js';
import type { StateClient } from '../../platform/state/state-api.js';
import {
	MarketplacePreloginSchema,
	MarketplacePluginListSchema,
	marketplaceFrontendBase,
	marketplacePreloginPath,
} from './marketplace-http-types.js';
import { CodedError } from '../../platform/errors/error-api.js';
import {
	MarketplaceFrontendsSchema,
	MarketplaceFrontendsTopic,
	MarketplacePluginId,
	type MarketplaceFrontend,
} from './marketplace-types.js';

export async function readMarketplaceInstalled(signal: AbortSignal) {
	const response = await fetch(`/api/plugins/${encodeURIComponent(MarketplacePluginId)}/manager/plugins`, { signal });
	if (!response.ok) {
		await response.body?.cancel();
		throw new CodedError('MARKETPLACE_PLUGINS_READ_FAILED');
	}
	const { items } = MarketplacePluginListSchema.parse(await response.json());
	signal.throwIfAborted();
	return items;
}

interface FrontendSourceOptions {
	readonly log: Pick<LogApi, 'report'>;
	readonly sync: (targets: readonly BrowserPluginTarget[]) => Promise<void>;
	readonly loadEntry: (href: string, signal: AbortSignal) => Promise<unknown>;
}

interface EntryLoader {
	readonly href: string;
	readonly load: NonNullable<BrowserPluginTarget['load']>;
	loadFailed: boolean;
}

const pending: PluginBackendState = Object.freeze({ runtime: 'starting', readiness: { state: 'pending' } as const });

/** 安装清单决定代码入口，运行快照只决定有后端插件的服务准入。 */
export class MarketplaceFrontendSource {
	readonly #sync: FrontendSourceOptions['sync'];
	readonly #log: FrontendSourceOptions['log'];
	readonly #loadEntry: FrontendSourceOptions['loadEntry'];
	#installed: readonly MarketplaceFrontend[] = [];
	readonly #runtime = shallowRef<ReadonlyMap<string, PluginRuntimeInfo>>();
	#preloginRuntime = new Map<string, PluginBackendState & Pick<PluginRuntimeInfo, 'version'>>();
	#loaders = new Map<string, EntryLoader>();

	constructor({ log, sync, loadEntry }: FrontendSourceOptions) {
		this.#sync = sync;
		this.#log = log;
		this.#loadEntry = loadEntry;
	}

	get runtime(): ReadonlyMap<string, PluginRuntimeInfo> | undefined {
		return this.#runtime.value;
	}

	connect(state: Pick<StateClient, 'subscribe'>, onInitialSync: () => void): void {
		this.#preloginRuntime.clear();
		let confirmed = false;
		let ready = false;
		let revision = 0;

		// 运行状态和安装清单可交错到达，只有最新一轮已确认的清单能结束首屏等待。
		const sync = async (retryFailedLoads = false): Promise<void> => {
			const current = ++revision;
			await this.#reconcile(retryFailedLoads);
			if (ready || !confirmed || current !== revision) return;

			ready = true;
			onInitialSync();
		};

		state.subscribe(MarketplaceFrontendsTopic, MarketplaceFrontendsSchema, {
			updated: (value) => {
				this.#installed = value;
				confirmed = true;
				void sync(true);
			},

			unconfirmed: (reason) => {
				confirmed = reason === 'unavailable';
				if (!confirmed) return;
				this.#installed = [];
				void sync();
			},
		});
		state.subscribe(PluginRuntimeStateTopic, PluginRuntimeListSchema, {
			updated: (value) => {
				this.#runtime.value = new Map(value.map((entry) => [entry.pluginId, entry]));
				void sync();
			},

			unconfirmed: (reason) => {
				// 断线或补丁重同步期间沿用最后确认的同版本运行状态。
				if (reason !== 'unavailable') return;
				this.#runtime.value = undefined;
				void sync();
			},
		});
	}

	/** 匿名阶段使用当前允许的公开清单及其依赖状态。 */
	async refreshPrelogin(signal: AbortSignal): Promise<void> {
		const response = await fetch(`/api${marketplacePreloginPath}`, { signal });
		if (!response.ok) {
			await response.body?.cancel();
			throw new CodedError('MARKETPLACE_PRELOGIN_READ_FAILED');
		}
		const { items } = MarketplacePreloginSchema.parse(await response.json());
		signal.throwIfAborted();
		this.#installed = items;
		this.#preloginRuntime = new Map(
			items.flatMap(({ pluginId, version, backend }) => (backend ? [[pluginId, { ...backend, version }]] : [])),
		);
		await this.#reconcile(true);
	}

	/** 撤销会话后移除所有已交付的入口。短暂断网仍保留页面和组件实例。 */
	reset(): Promise<void> {
		this.#installed = [];
		this.#runtime.value = undefined;
		this.#preloginRuntime.clear();
		return this.#reconcile();
	}

	#reconcile(retryFailedLoads = false): Promise<void> {
		const loaders = new Map<string, EntryLoader>();
		const targets: BrowserPluginTarget[] = [];
		for (const { pluginId, version, dependsOn, entryURL, hasBackend } of this.#installed) {
			const backend = (this.#runtime.value ?? this.#preloginRuntime).get(pluginId);
			if (entryURL) {
				const url = URL.parse(entryURL, location.origin);
				const prefix = `${marketplaceFrontendBase}/${encodeURIComponent(pluginId)}/`;
				if (
					!url ||
					url.origin !== location.origin ||
					!url.pathname.startsWith(prefix) ||
					url.search ||
					url.hash
				) {
					this.#log.report({
						source: 'marketplace',
						level: 'warn',
						code: 'MARKETPLACE_FRONTEND_ENTRY_INVALID',
						pluginId,
					});
					continue;
				}
				const href = url.href;
				const previous = this.#loaders.get(pluginId);
				const entry: EntryLoader =
					previous?.href === href && !(retryFailedLoads && previous.loadFailed)
						? previous
						: {
								href,
								loadFailed: false,

								load: async (signal) => {
									entry.loadFailed = false;
									try {
										// 动态导入可能忽略取消。仅在加载阶段记录超时，避免重复执行已开始的激活。
										return await pTimeout(this.#loadEntry(href, signal), {
											milliseconds: Infinity,
											signal,
										});
									} catch (cause) {
										entry.loadFailed = signal.aborted || cause instanceof TypeError;
										throw cause;
									}
								},
							};
				loaders.set(pluginId, entry);
			}
			targets.push({
				id: pluginId,
				version,
				dependsOn,
				enabled: true,
				load: loaders.get(pluginId)?.load,
				backend: hasBackend ? (backend?.version === version ? backend : pending) : null,
			});
		}
		this.#loaders = loaders;
		return this.#sync(targets).catch(() =>
			this.#log.report({
				source: 'marketplace',
				level: 'error',
				code: 'MARKETPLACE_FRONTENDS_SYNC_FAILED',
			}),
		);
	}
}
