import { request as httpRequest } from '../../infra/http/http-api.js';
import pTimeout from 'p-timeout';
import { CodedError } from '../../infra/errors/error-api.js';
import type { LogApi } from '../../system/log/log-api.js';
import type { BrowserPluginTarget, PluginBackendState } from '../runtime/plugin-browser-api.js';
import {
	PluginRuntimeListSchema,
	PluginRuntimeStateTopic,
	type PluginRuntimeInfo,
} from '../services/plugin-state-types.js';
import type { StateClient } from '../../system/state/state-api.js';
import { PluginPreloginSchema, pluginFrontendBase, pluginPreloginPath } from './registry-http-types.js';
import { PluginFrontendsSchema, PluginFrontendsTopic, type PluginFrontend } from './registry-types.js';

interface FrontendSourceOptions {
	readonly log: Pick<LogApi, 'report'>;
	readonly sync: (
		targets: readonly BrowserPluginTarget[],
		live: ReadonlyMap<string, PluginRuntimeInfo> | undefined,
	) => Promise<void>;
	readonly loadEntry: (href: string, signal: AbortSignal) => Promise<unknown>;
}

interface EntryLoader {
	readonly href: string;
	readonly load: NonNullable<BrowserPluginTarget['load']>;
	loadFailed: boolean;
}

const pending: PluginBackendState = Object.freeze({ runtime: 'starting', readiness: { state: 'pending' } as const });

/** 安装清单决定代码入口，运行快照与对应目标一起交给运行时。 */
export class PluginFrontendSource {
	readonly #sync: FrontendSourceOptions['sync'];
	readonly #log: FrontendSourceOptions['log'];
	readonly #loadEntry: FrontendSourceOptions['loadEntry'];
	#installed: readonly PluginFrontend[] = [];
	#runtime?: ReadonlyMap<string, PluginRuntimeInfo>;
	#preloginRuntime = new Map<string, PluginBackendState & Pick<PluginRuntimeInfo, 'version'>>();
	#loaders = new Map<string, EntryLoader>();

	constructor({ log, sync, loadEntry }: FrontendSourceOptions) {
		this.#sync = sync;
		this.#log = log;
		this.#loadEntry = loadEntry;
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

		state.subscribe(PluginFrontendsTopic, PluginFrontendsSchema, {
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
				this.#runtime = new Map(value.map((entry) => [entry.pluginId, entry]));
				void sync();
			},

			unconfirmed: (reason) => {
				// 断线或补丁重同步期间沿用最后确认的同版本运行状态。
				if (reason !== 'unavailable') return;
				this.#runtime = undefined;
				void sync();
			},
		});
	}

	/** 匿名阶段使用当前允许的公开清单及其依赖状态。 */
	async refreshPrelogin(signal: AbortSignal): Promise<void> {
		const response = await httpRequest(`/api${pluginPreloginPath}`, { signal });
		if (!response.ok) {
			await response.body?.cancel();
			throw new CodedError('REGISTRY_PRELOGIN_READ_FAILED');
		}
		const { items } = PluginPreloginSchema.parse(await response.json());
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
		this.#runtime = undefined;
		this.#preloginRuntime.clear();
		return this.#reconcile();
	}

	#reconcile(retryFailedLoads = false): Promise<void> {
		const loaders = new Map<string, EntryLoader>();
		const targets: BrowserPluginTarget[] = [];
		for (const { pluginId, version, dependsOn, optionalServices, entryURL, hasBackend } of this.#installed) {
			const backend = (this.#runtime ?? this.#preloginRuntime).get(pluginId);
			if (entryURL) {
				const url = URL.parse(entryURL, location.origin);
				const prefix = `${pluginFrontendBase}/${encodeURIComponent(pluginId)}/`;
				if (
					!url ||
					url.origin !== location.origin ||
					!url.pathname.startsWith(prefix) ||
					url.search ||
					url.hash
				) {
					this.#log.report({
						source: 'registry',
						level: 'warn',
						code: 'REGISTRY_FRONTEND_ENTRY_INVALID',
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
				optionalServices,
				enabled: true,
				load: loaders.get(pluginId)?.load,
				backend: hasBackend ? (backend?.version === version ? backend : pending) : null,
			});
		}
		this.#loaders = loaders;
		return this.#sync(targets, this.#runtime).catch(() =>
			this.#log.report({
				source: 'registry',
				level: 'error',
				code: 'REGISTRY_FRONTENDS_SYNC_FAILED',
			}),
		);
	}
}
