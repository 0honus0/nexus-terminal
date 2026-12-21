import { alg } from '@dagrejs/graphlib';
import pTimeout from 'p-timeout';
import { computed, shallowReactive, shallowReadonly, shallowRef, triggerRef, type ShallowRef } from 'vue';
import { PluginBrowserLog, type PluginLogSink } from './plugin-log-api.js';
import { PluginHttpClient } from './plugin-http-client-api.js';
import type { LogApi } from '../../platform/log/log-api.js';
import { PluginStateClient, type StateClientSource } from './plugin-state-client-api.js';
import { Tasks } from '../../platform/task/task-api.js';
import { CodedError } from '../../platform/errors/error-api.js';
import type { PluginWindowLauncherApi } from './plugin-window-api.js';
import { PluginWsClient } from './plugin-ws-client-api.js';
import type { PluginAppApi, PluginBackendState, PluginContextApi, PluginModuleApi } from './plugin-context-api.js';
import {
	buildPluginDependencyGraph,
	checkPluginDependencies,
	PluginDependencies,
	type PluginDependencyOwner,
	type PluginIdentity,
} from './plugin-dependencies.js';
import { PluginScope } from './plugin-api.js';
import { PluginReadinessSchema, PluginStatus, type PluginRuntimeInfo } from './plugin-state-types.js';
import {
	pluginStatusForVersion,
	resolvePluginStatus,
	type BrowserPluginFailure,
	type PluginInstallation,
	type PluginStatuses,
	type PluginStatusInfo,
} from './plugin-status-api.js';
import {
	PluginContributionRegistry,
	PluginContributionBatch,
	type PluginContributionList,
} from './plugin-contributions.js';
import { BrowserPluginScope } from './plugin-scope.js';

/** 宿主提供稳定的入口加载器。更新后端状态时复用加载器，版本变化时交付新的入口。 */
export interface BrowserPluginTarget extends PluginIdentity {
	readonly enabled: boolean;
	/** 只有后端入口的依赖仍参与就绪判断。 */
	readonly load?: (signal: AbortSignal) => Promise<unknown>;
	readonly backend?: PluginBackendState | null;
}

interface PluginRuntimeOptions {
	readonly inventory?: () => {
		readonly installed?: ReadonlyMap<string, PluginInstallation>;
		readonly blocks?: ReadonlyMap<string, unknown>;
	};
	readonly services: {
		readonly lifecycle: PluginAppApi['lifecycle'];
		readonly log: Pick<LogApi, 'report'> & PluginLogSink;
		readonly state: StateClientSource;
		readonly windows: {
			bind(pluginId: string, signal: AbortSignal): PluginWindowLauncherApi;
		};
	};
}

interface Instance {
	readonly scope: BrowserPluginScope;
	readonly views: PluginScope;
	readonly owner: ShallowRef<PluginDependencyOwner>;
	readonly context: PluginContextApi;
	module?: PluginModuleApi;
	stopping?: Promise<void>;
}

interface PluginRecord {
	readonly target: BrowserPluginTarget;
	activation?: Promise<void>;
	instance?: Instance;
	failure?: BrowserPluginFailure;
}

interface TargetPlan {
	readonly byId: ReadonlyMap<string, BrowserPluginTarget>;
	readonly order: readonly BrowserPluginTarget[];
	readonly cyclic: ReadonlySet<string>;
}

const activationTimeout = 15_000;

const emptyTargets = { byId: new Map(), order: [], cyclic: new Set() } satisfies TargetPlan;

function sameProviders(left: PluginIdentity['dependsOn'] = {}, right: PluginIdentity['dependsOn'] = {}): boolean {
	return (
		Object.keys(left).length === Object.keys(right).length &&
		Object.entries(left).every(([id, range]) => Object.hasOwn(right, id) && right[id] === range)
	);
}

function sameEntry(left: BrowserPluginTarget, right: BrowserPluginTarget): boolean {
	return (
		left.version === right.version &&
		left.load === right.load &&
		sameProviders(left.dependsOn, right.dependsOn) &&
		sameProviders(left.optionalServices, right.optionalServices)
	);
}

function checkModule(input: unknown): PluginModuleApi {
	if (typeof input !== 'object' || input === null || !('activate' in input) || typeof input.activate !== 'function')
		throw new CodedError('PLUGIN_MODULE_ACTIVATE_MISSING');
	if ('deactivate' in input && input.deactivate !== undefined && typeof input.deactivate !== 'function')
		throw new CodedError('PLUGIN_MODULE_INVALID');
	if ('stylesheet' in input && input.stylesheet !== undefined && typeof input.stylesheet !== 'string')
		throw new CodedError('PLUGIN_MODULE_INVALID');
	return input as PluginModuleApi;
}

/** 每批清单只计算一次排序，更新与取消共用该批目标。 */
function planTargets(byId: ReadonlyMap<string, BrowserPluginTarget>): TargetPlan {
	const graph = buildPluginDependencyGraph([...byId.values()].filter((target) => target.enabled));
	const cyclic = new Set(alg.findCycles(graph).flat());
	for (const id of cyclic) graph.removeNode(id);
	return { byId, cyclic, order: alg.topsort(graph).map((id) => graph.node(id)) };
}

/** 管理当前浏览器的插件实例、依赖服务和组件贡献。 */
export class PluginRuntime {
	readonly #services: PluginRuntimeOptions['services'];
	readonly #records = shallowReactive(new Map<string, PluginRecord>());
	readonly #contributions = new PluginContributionRegistry();
	readonly #dependencies: PluginDependencies;
	#plan: TargetPlan = emptyTargets;
	readonly #inventory: PluginRuntimeOptions['inventory'];
	readonly #published = shallowRef<{ targets: TargetPlan['byId']; live?: ReadonlyMap<string, PluginRuntimeInfo> }>({
		targets: emptyTargets.byId,
	});
	readonly #statuses = computed<PluginStatuses>(() => {
		const { targets, live } = this.#published.value;
		if (this.#closing) return shallowReadonly(new Map<string, PluginStatusInfo>());
		const inventory = this.#inventory?.();
		const installed = inventory?.installed;
		const applications = new Map<string, { id: string; key: string }[]>();
		for (const entry of this.#contributions.entries.value) {
			if (entry.kind !== 'applications') continue;
			const id = entry.context.self.id;
			const entries = applications.get(id);
			if (entries) entries.push(entry);
			else applications.set(id, [entry]);
		}

		// 清单与实例可能先后到达。尚未撤销的实例也要保留，以免误删桌面布局。
		const statuses = new Map<string, PluginStatusInfo>();
		for (const id of new Set([...targets.keys(), ...(installed?.keys() ?? [])])) {
			const target = targets.get(id);
			const installation = installed?.get(id);
			if (!installation && !target?.enabled) continue;
			const record = this.#records.get(id);
			const current = record && target?.enabled && sameEntry(record.target, target) ? record : undefined;
			const owner = current?.instance?.owner.value;
			const info = resolvePluginStatus({
				version: target?.version ?? installation!.version,
				installation,
				blocked: inventory?.blocks?.has(id),
				live: live?.get(id),
				backend: target?.backend,
				failure: current?.failure,
				activated: owner?.state === 'running' && !owner.scope.signal.aborted ? owner.readiness : undefined,
				applications: applications.get(id),
			});
			statuses.set(id, Object.freeze(info));
		}
		return shallowReadonly(statuses);
	});

	#queue: Promise<unknown> = Promise.resolve();
	#closing: Promise<void> | undefined;

	constructor({ services, inventory }: PluginRuntimeOptions) {
		this.#inventory = inventory;
		this.#services = { ...services };
		this.#dependencies = new PluginDependencies((id, code) => this.#report(code, id));
	}

	get statuses(): PluginStatuses {
		return this.#statuses.value;
	}

	get contributions(): PluginContributionList {
		return this.#contributions.entries;
	}

	/** 清单变化立即取消过期实例，独立入口可在旧分支清理期间初始化。 */
	async sync(targets: readonly BrowserPluginTarget[], live?: ReadonlyMap<string, PluginRuntimeInfo>): Promise<void> {
		this.#assertOpen();
		const next = new Map<string, BrowserPluginTarget>();
		for (const target of targets) {
			if (next.has(target.id)) throw new CodedError('PLUGIN_DUPLICATE_ID');
			checkPluginDependencies(target);
			const { backend } = target;
			next.set(target.id, {
				...target,
				dependsOn: Object.freeze({ ...target.dependsOn }),
				optionalServices: target.optionalServices && Object.freeze({ ...target.optionalServices }),
				backend:
					backend &&
					Object.freeze({
						runtime: backend.runtime,
						readiness: PluginReadinessSchema.parse(backend.readiness),
					}),
			});
		}
		const plan = planTargets(next);
		this.#plan = plan;
		this.#cancel(({ target }) => {
			const replacement = next.get(target.id);
			return !replacement?.enabled || !sameEntry(target, replacement) || plan.cyclic.has(target.id);
		});
		if (this.#closing || this.#plan !== plan) return;
		// 同步侦听器看到新后端状态时，旧服务句柄必须已被撤销。
		this.#published.value = { targets: next, live };

		const independent = this.#startAvailable(plan);
		const remaining = await this.#enqueue(() => this.#reconcile(plan));
		await Promise.all([...independent, ...remaining]);
	}

	close(): Promise<void> {
		if (this.#closing) return this.#closing;
		// 先保存同一次关闭任务，再取消实例，防止取消回调重新提交命令。
		this.#closing = this.#enqueue(() => this.#close());
		this.#cancel(() => true);
		return this.#closing;
	}

	#enqueue<Result>(operation: () => Promise<Result>): Promise<Result> {
		const pending = this.#queue.then(operation);
		this.#queue = pending.catch(() => undefined);
		return pending;
	}

	async #reconcile(plan: TargetPlan): Promise<Promise<void>[]> {
		if (this.#closing || this.#plan !== plan) return [];
		for (const owner of this.#dependencies.stopOrder()) {
			const record = this.#records.get(owner.id);
			if (record?.instance?.scope.signal.aborted) await this.#stop(record).catch(() => undefined);
		}
		if (this.#closing || this.#plan !== plan) return [];

		const { byId, cyclic } = plan;
		for (const [id, record] of this.#records) {
			const target = byId.get(id);
			const canRetry =
				!record.instance &&
				(!record.failure || (record.failure === 'PLUGIN_DEPENDENCY_CYCLE' && !cyclic.has(id)));
			if (target?.enabled && sameEntry(record.target, target) && !canRetry) continue;

			// 绑定失败时可能还在释放已取得的宿主资源，重建实例前先等待回滚。
			await record.activation;
			if (this.#closing || this.#plan !== plan) return [];
			this.#records.delete(id);
		}
		if (this.#closing || this.#plan !== plan) return [];
		for (const id of cyclic) {
			if (this.#records.get(id)?.failure !== 'PLUGIN_DEPENDENCY_CYCLE') {
				this.#records.set(id, { target: byId.get(id)!, failure: 'PLUGIN_DEPENDENCY_CYCLE' });
				this.#report('PLUGIN_DEPENDENCY_CYCLE', id);
			}
		}

		return this.#startAvailable(plan);
	}

	#startAvailable(plan: TargetPlan): Promise<void>[] {
		const { byId, cyclic, order } = plan;
		const stopping = new Set<string>();
		for (const [id, record] of this.#records) {
			const target = byId.get(id);
			if (cyclic.has(id) && record.failure === 'PLUGIN_DEPENDENCY_CYCLE') continue;
			if (
				!target?.enabled ||
				!sameEntry(record.target, target) ||
				cyclic.has(id) ||
				record.instance?.scope.signal.aborted ||
				record.failure === 'PLUGIN_DEPENDENCY_CYCLE'
			)
				stopping.add(id);
		}
		// 仅等待同一实例和被替换的依赖。普通后端待就绪仍可先初始化页面。
		const activations: Promise<void>[] = [];
		for (const target of order) {
			if (this.#closing || this.#plan !== plan) break;
			if (stopping.has(target.id) || Object.keys(target.dependsOn).some((id) => stopping.has(id))) {
				stopping.add(target.id);
				continue;
			}
			const record = this.#records.get(target.id) ?? this.#start(target);
			if (record.activation) activations.push(record.activation);
		}
		return activations;
	}

	#start(target: BrowserPluginTarget): PluginRecord {
		const { id } = target;
		const record = shallowReactive<PluginRecord>({ target });
		this.#records.set(id, record);
		const scope = new BrowserPluginScope(() => this.#report('PLUGIN_CLEANUP_FAILED', id));
		const views = new PluginScope(() => this.#report('PLUGIN_VIEW_CLEANUP_FAILED', id));
		const batch = new PluginContributionBatch();

		const backend = () => this.#published.value.targets.get(id)?.backend ?? null;

		const statuses = this.#statuses;

		try {
			const { lifecycle, log, state, windows } = this.#services;
			const http = new PluginHttpClient(id, scope.signal);
			const pluginLog = new PluginBrowserLog(log, id, scope.signal);
			scope.signal.throwIfAborted();
			const app: PluginAppApi = {
				http,
				lifecycle: {
					state: lifecycle.state,

					onResume: (listener, signal) => {
						const active = signal ? AbortSignal.any([scope.signal, signal]) : scope.signal;
						if (active.aborted) return () => {};
						return lifecycle.onResume(async () => {
							if (active.aborted) return;
							try {
								await listener();
							} catch {
								if (!active.aborted) this.#report('PLUGIN_LIFECYCLE_RESUME_FAILED', id);
							}
						}, active);
					},
				},
				log: pluginLog,
				state: new PluginStateClient(id, scope.signal, state, log),
				tasks: new Tasks(scope.signal, (failure) => {
					const background = failure === 'background';
					// Framework failures use host messages rather than the plugin's own dictionary.
					log.report({
						source: id,
						pluginId: id,
						level: 'error',
						code: background ? 'PLUGIN_BACKGROUND_TASK_FAILED' : 'PLUGIN_TASK_LISTENER_FAILED',
						userVisible: background,
					});
				}),
				ws: new PluginWsClient(id, scope.signal, log),
				windows: windows.bind(id, scope.signal),
			};
			scope.signal.throwIfAborted();
			this.#assertOpen();
			const owner = this.#dependencies.register(target, scope, () => {
				const state = this.#plan.byId.get(id)?.backend ?? null;
				return state === null || (state.runtime === 'running' && state.readiness.state === 'ready');
			});
			// 以依赖管理器持有的实例为准，撤销旧服务后再通知同步观察者。
			const publishedOwner = shallowRef(owner);
			const dependencies = this.#dependencies;
			const context: PluginContextApi = {
				app,
				signal: scope.signal,
				self: {
					id,

					get status() {
						scope.signal.throwIfAborted();
						return (
							pluginStatusForVersion(statuses.value, id, target.version)?.status ?? PluginStatus.Starting
						);
					},

					get backend() {
						scope.signal.throwIfAborted();
						return backend();
					},

					readiness: {
						get value() {
							scope.signal.throwIfAborted();
							return publishedOwner.value.readiness;
						},

						set(update) {
							dependencies.setReadiness(owner, update);
							triggerRef(publishedOwner);
						},
					},
				},

				onDispose: (cleanup) => scope.onDispose(cleanup),

				provide: (name: string, value: unknown) => dependencies.provide(owner, scope, name, value),

				use: (selection, setup) =>
					dependencies.use(owner, selection, setup as Parameters<PluginDependencies['use']>[2]),

				contribute: (declarations) => {
					scope.signal.throwIfAborted();
					if (owner.state !== 'starting') throw new CodedError('PLUGIN_CONTRIBUTIONS_ACTIVATION_ONLY');
					batch.add(declarations, scope.signal);
				},
			};
			// Contributions retain this instance's identity and capability bindings throughout activation.
			Object.freeze(app.lifecycle);
			Object.freeze(app);
			Object.freeze(context.self.readiness);
			Object.freeze(context.self);
			Object.freeze(context);
			const instance: Instance = { context, scope, views, owner: publishedOwner };
			record.instance = instance;
			record.activation = Promise.resolve().then(() => this.#activate(record, instance, batch));
		} catch {
			record.failure = 'PLUGIN_START_FAILED';
			this.#report(record.failure, id);
			record.activation = scope.close().catch(() => this.#report('PLUGIN_CLEANUP_FAILED', id));
		}
		return record;
	}

	async #activate(record: PluginRecord, instance: Instance, batch: PluginContributionBatch): Promise<void> {
		const { target } = record;
		const { scope, views, context, owner } = instance;
		try {
			const load = target.load;
			scope.signal.throwIfAborted();
			if (!load) {
				context.self.readiness.set({ state: 'ready' });
				this.#dependencies.activate(owner.value);
				triggerRef(owner);
				return;
			}
			const module = await pTimeout(
				Promise.resolve().then(async () => {
					scope.signal.throwIfAborted();
					const loaded = await load(scope.signal);
					scope.signal.throwIfAborted();
					const module = checkModule(loaded);
					if (module.stylesheet) {
						const link = document.createElement('link');
						link.rel = 'stylesheet';
						link.href = module.stylesheet;
						scope.onDispose(() => link.remove());
						document.head.append(link);
					}
					await scope.run(() => module.activate(context));
					return module;
				}),
				{
					milliseconds: activationTimeout,
					signal: scope.signal,
					message: new CodedError('PLUGIN_ACTIVATION_TIMEOUT'),
				},
			);
			scope.signal.throwIfAborted();
			instance.module = module;
			this.#contributions.publish(batch, context, views);
			scope.signal.throwIfAborted();
			this.#dependencies.activate(owner.value);
			triggerRef(owner);
		} catch {
			if (scope.signal.aborted) return;
			record.failure = 'PLUGIN_START_FAILED';
			this.#report(record.failure, target.id);
			await this.#stop(record).catch(() => undefined);
		}
	}

	#cancel(matches: (record: PluginRecord) => boolean): void {
		const stopping: Instance[] = [];
		for (const owner of this.#dependencies.stopOrder()) {
			const record = this.#records.get(owner.id);
			if (record?.instance && matches(record)) stopping.push(record.instance);
		}
		// 一次清单变更先撤销整批服务，再允许任何取消回调运行。
		this.#dependencies.refresh(stopping.map(({ owner }) => owner.value));
		for (const { scope, views } of stopping) {
			scope.abort();
			views.abort();
		}
	}

	#stop(record: PluginRecord): Promise<void> {
		const instance = record.instance;
		if (!instance) return Promise.resolve();
		if (instance.stopping) return instance.stopping;
		instance.stopping = Promise.resolve().then(async () => {
			const { module, context, scope, views } = instance;
			const owner = instance.owner.value;
			const failures: unknown[] = [];
			// 先排空下游依赖与已撤销的组件，再通知插件停用并释放根资源。
			for (const close of [
				() => this.#dependencies.drain(owner),
				() => views.close(),
				() => module?.deactivate?.(context),
				() => scope.close(),
			]) {
				try {
					await close();
				} catch (cause) {
					failures.push(cause);
				}
			}
			this.#dependencies.remove(owner);
			record.instance = undefined;
			if (failures.length) {
				record.failure ??= 'PLUGIN_STOP_FAILED';
				this.#report('PLUGIN_STOP_FAILED', owner.id);
				throw new AggregateError(failures, 'PLUGIN_STOP_FAILED');
			}
		});
		if (!instance.scope.signal.aborted) this.#cancel((candidate) => candidate === record);
		return instance.stopping;
	}

	async #close(): Promise<void> {
		const failures: unknown[] = [];
		for (const owner of this.#dependencies.stopOrder()) {
			try {
				const record = this.#records.get(owner.id);
				if (record) await this.#stop(record);
			} catch (cause) {
				failures.push(cause);
			}
		}
		this.#plan = emptyTargets;
		this.#published.value = { targets: emptyTargets.byId };
		await Promise.allSettled([...this.#records.values()].map(({ activation }) => activation));
		this.#records.clear();
		if (failures.length) throw new AggregateError(failures, 'PLUGIN_RUNTIME_CLOSE_FAILED');
	}

	#assertOpen(): void {
		if (this.#closing) throw new CodedError('PLUGIN_RUNTIME_CLOSED');
	}

	#report(code: string, pluginId: string): void {
		this.#services.log.report({ source: 'plugin.runtime', level: 'error', code, pluginId });
	}
}
