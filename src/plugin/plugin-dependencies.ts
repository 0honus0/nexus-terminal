import { Graph, alg, type Label } from '@dagrejs/graphlib';
import semver from 'semver';
import { CodedError } from '../utils/error.js';
import type { PluginScopeApi } from './plugin-api.js';
import { PluginScope } from './plugin-api.js';
import { PluginServiceSelectionSchema, type PluginServiceSelection } from './plugin-service-types.js';
import { PluginReadinessUpdateSchema, type PluginReadiness, type PluginRuntimeIssue } from './plugin-state-types.js';

export interface PluginIdentity {
	readonly id: string;
	readonly version: string;
	readonly dependsOn: Readonly<Record<string, string>>;
}

interface ServiceRegistration {
	readonly ownerId: string;
	readonly value: unknown;
	readonly isCurrent: () => boolean;
}

interface DependencyScope extends PluginScopeApi {
	readonly plugin: Readonly<Record<string, unknown>>;
	provide(name: string, value: unknown): () => void;
}

type Cleanup = Parameters<PluginScopeApi['onDispose']>[0];

type Setup = (scope: DependencyScope) => void | Cleanup | Promise<void | Cleanup>;

/** 一次实际交付的服务绑定，依赖恢复会创建新的绑定和子作用域。 */
interface ServiceBinding {
	readonly services: readonly ServiceRegistration[];
	readonly scope: PluginScope;
	readonly setup: Promise<void>;
	cleanup?: BindingCleanup;
}

interface BindingCleanup {
	readonly settled: Promise<PromiseSettledResult<void>>;
	readonly finish: (result: PromiseSettledResult<void>) => void;
	started: boolean;
}

/** ctx.use() 的登记会跨服务变化保留，并记住最近一次失败的服务组合。 */
interface ServiceUse {
	readonly selection: PluginServiceSelection;
	readonly setup: Setup;
	removed: boolean;
	binding?: ServiceBinding;
	failed?: readonly ServiceRegistration[];
}

export interface PluginDependencyOwner extends PluginIdentity {
	readonly scope: PluginScope;
	readonly canProvide: () => boolean;
	readonly services: Map<string, ServiceRegistration>;
	readonly uses: Set<ServiceUse>;
	state: 'starting' | 'running' | 'stopping';
	readiness: PluginReadiness;
}

interface PluginOwnerTopology {
	readonly graph: Graph<Label, PluginDependencyOwner>;
	readonly startOrder: readonly PluginDependencyOwner[];
	readonly stopOrder: readonly PluginDependencyOwner[];
}

type ReportFailure = (
	id: string,
	code: 'PLUGIN_DEPENDENCY_SETUP_FAILED' | 'PLUGIN_DEPENDENCY_CLEANUP_FAILED',
	cause: unknown,
) => void;

/** 边从提供方指向消费者。调用方决定哪些包参与当前计划。 */
export function buildPluginDependencyGraph<Plugin extends Pick<PluginIdentity, 'id' | 'dependsOn'>>(
	plugins: Iterable<Plugin>,
): Graph<Label, Plugin> {
	const graph = new Graph<Label, Plugin>({ directed: true });
	for (const plugin of plugins) graph.setNode(plugin.id, plugin);
	for (const id of graph.nodes()) {
		for (const dependency of Object.keys(graph.node(id).dependsOn)) {
			if (graph.hasNode(dependency)) graph.setEdge(dependency, id);
		}
	}
	return graph;
}

/**
 * 管理插件间的 provide/use。入口成功后实例进入 running，服务交付还要检查
 * 提供方 readiness、版本与传递依赖。每次交付都拥有单独的清理作用域。
 */
export class PluginDependencies {
	readonly #owners = new Map<string, PluginDependencyOwner>();
	readonly #report: ReportFailure;
	readonly #onChange: () => void;
	readonly #Scope: typeof PluginScope;
	#topology: PluginOwnerTopology | undefined;
	#scheduled = false;

	constructor(report: ReportFailure, onChange: () => void, Scope: typeof PluginScope = PluginScope) {
		this.#report = report;
		this.#onChange = onChange;
		this.#Scope = Scope;
	}

	register(
		{ id, version, dependsOn }: PluginIdentity,
		scope: PluginScope,
		canProvide = () => true,
	): PluginDependencyOwner {
		if (this.#owners.has(id)) throw new CodedError('PLUGIN_DUPLICATE_ID');
		const owner: PluginDependencyOwner = {
			id,
			version,
			dependsOn,
			scope,
			canProvide,
			services: new Map(),
			uses: new Set(),
			state: 'starting',
			readiness: Object.freeze({ state: 'pending' }),
		};
		this.#owners.set(id, owner);
		this.#topology = undefined;
		try {
			this.#ownerTopology();
		} catch (cause) {
			this.#owners.delete(id);
			throw cause;
		}
		return owner;
	}

	activate(owner: PluginDependencyOwner): void {
		owner.state = 'running';
		this.refresh();
	}

	setReadiness(owner: PluginDependencyOwner, update: unknown): void {
		this.#assertOwnerOpen(owner);
		const parsed = PluginReadinessUpdateSchema.safeParse(update);
		if (!parsed.success) throw new CodedError('PLUGIN_READINESS_INVALID', { cause: parsed.error });
		this.#assertOwnerOpen(owner);
		owner.readiness = parsed.data;
		this.refresh();
	}

	issues(
		{ id, dependsOn }: PluginIdentity,
		knownVersion: (pluginId: string) => string | undefined,
	): PluginRuntimeIssue[] {
		const issues = Object.entries(dependsOn).flatMap(([pluginId, required]): PluginRuntimeIssue[] => {
			const provider = this.#owners.get(pluginId);
			const actual = provider?.version ?? knownVersion(pluginId);
			if (actual && !semver.satisfies(actual, required)) {
				return [{ code: 'PLUGIN_DEPENDENCY_VERSION_MISMATCH', pluginId, required, actual }];
			}
			if (!provider || provider.state === 'stopping')
				return [{ code: 'PLUGIN_DEPENDENCY_NOT_RUNNING', pluginId }];
			if (!this.#isAvailable(pluginId, required)) return [{ code: 'PLUGIN_DEPENDENCY_NOT_READY', pluginId }];
			return [];
		});
		const owner = this.#owners.get(id);
		if (owner && [...owner.uses].some((use) => use.failed && sameServices(this.#resolve(owner, use), use.failed))) {
			issues.push({ code: 'PLUGIN_DEPENDENCY_SETUP_FAILED', pluginId: id });
		}
		return issues;
	}

	markStopping(owner: PluginDependencyOwner): void {
		owner.state = 'stopping';
	}

	async drain(owner: PluginDependencyOwner): Promise<void> {
		this.refresh();
		// 显式停用只等待自己的绑定及受影响的下游，其他分支由日常协调处理。
		const affected = new Set(alg.preorder(this.#ownerTopology().graph, [owner.id]));
		const failures: unknown[] = [];
		for (;;) {
			const pending: Promise<PromiseSettledResult<void>>[] = [];
			for (const consumer of this.stopOrder()) {
				for (const { binding } of consumer.uses) {
					if (
						binding?.cleanup &&
						(consumer === owner || binding.services.some(({ ownerId }) => affected.has(ownerId)))
					)
						pending.push(binding.cleanup.settled);
				}
			}
			if (!pending.length) break;
			for (const result of await Promise.all(pending)) {
				if (result.status === 'rejected') failures.push(result.reason);
			}
		}
		if (failures.length) throw new AggregateError(failures, 'PLUGIN_DEPENDENCY_CLEANUP_FAILED');
	}

	remove(owner: PluginDependencyOwner): void {
		this.#owners.delete(owner.id);
		this.#topology = undefined;
		owner.services.clear();
		owner.uses.clear();
	}

	stopOrder(): readonly PluginDependencyOwner[] {
		return this.#ownerTopology().stopOrder;
	}

	/** 服务随登记作用域撤销。根插件或某次依赖绑定都能提供服务。 */
	provide(
		owner: PluginDependencyOwner,
		scope: PluginScope,
		name: string,
		value: unknown,
		isCurrent = () => !scope.signal.aborted,
	): () => void {
		this.#assertOwnerOpen(owner);
		if (!isCurrent()) throw new CodedError('PLUGIN_CONTEXT_EXPIRED');
		if (typeof name !== 'string' || !name) throw new CodedError('PLUGIN_SERVICE_NAME_INVALID');
		if (owner.services.has(name)) throw new CodedError('PLUGIN_SERVICE_DUPLICATE');
		const registration: ServiceRegistration = { ownerId: owner.id, value, isCurrent };
		owner.services.set(name, registration);

		const revoke = () => {
			if (owner.services.get(name) !== registration) return;
			owner.services.delete(name);
			untrack();
			this.refresh();
		};

		const untrack = scope.onDispose(revoke);
		this.refresh();
		return revoke;
	}

	/** 登记消费者的需求。等协调任务拿到整组服务后再运行 setup。 */
	use(owner: PluginDependencyOwner, selection: PluginServiceSelection, setup: Setup): () => void {
		this.#assertOwnerOpen(owner);
		const parsed = PluginServiceSelectionSchema.safeParse(selection);
		if (!parsed.success) throw new CodedError('PLUGIN_SERVICE_SELECTION_INVALID', { cause: parsed.error });
		if (typeof setup !== 'function') throw new CodedError('PLUGIN_SERVICE_SETUP_INVALID');
		for (const [providerId] of Object.values(parsed.data)) {
			if (!Object.hasOwn(owner.dependsOn, providerId)) throw new CodedError('PLUGIN_DEPENDENCY_UNDECLARED');
		}
		this.#assertOwnerOpen(owner);
		const use: ServiceUse = { selection: parsed.data, setup, removed: false };
		owner.uses.add(use);
		this.refresh();

		return () => {
			if (use.removed) return;
			use.removed = true;
			this.refresh();
		};
	}

	/** 服务、就绪状态或宿主准入条件变化后，重新检查现有及等待中的绑定。 */
	refresh(): void {
		// 同步失效，异步清理。快速恢复的服务也不能让旧句柄重新可用。
		this.#invalidateBindings();
		if (!this.#scheduled) {
			this.#scheduled = true;
			queueMicrotask(() => {
				this.#scheduled = false;
				this.#reconcile();
			});
		}
		this.#onChange();
	}

	#reconcile(): void {
		const { graph, stopOrder } = this.#ownerTopology();
		const cleaning = new Set<string>();
		const waitingForConsumers = new Set<string>();
		for (const owner of stopOrder) {
			const waiting = waitingForConsumers.has(owner.id);
			// 同一实例按登记逆序清理，提供方等下游释放后再清理。
			const uses = [...owner.uses];
			const use =
				uses.find(({ binding }) => binding?.cleanup?.started) ??
				uses.findLast(({ binding }) => binding?.cleanup);
			if (use) {
				cleaning.add(owner.id);
				const binding = use.binding!;
				const cleanup = binding.cleanup!;
				if (!waiting && !cleanup.started) void this.#closeBinding(owner, use, binding, cleanup);
			}
			if (use || waiting) {
				for (const provider of graph.predecessors(owner.id) ?? []) waitingForConsumers.add(provider);
			}
		}
		this.#bindAvailable(cleaning);
	}

	#invalidateBindings(): void {
		const invalidated: ServiceBinding[] = [];
		for (const owner of this.stopOrder()) {
			for (const use of owner.uses) {
				if (use.failed && !this.#resolve(owner, use)) use.failed = undefined;
				const binding = use.binding;
				if (!binding || binding.cleanup || this.#isCurrent(owner, use, binding)) continue;
				let finish!: BindingCleanup['finish'];
				const settled = new Promise<PromiseSettledResult<void>>((resolve) => (finish = resolve));
				binding.cleanup = { settled, finish, started: false };
				invalidated.push(binding);
			}
		}
		// Notify consumers before their next render can read an expired proxy.
		// Setup settlement and cleanup still follow the ordered drain.
		for (const binding of invalidated) binding.scope.abort();
	}

	async #closeBinding(
		owner: PluginDependencyOwner,
		use: ServiceUse,
		binding: ServiceBinding,
		cleanup: BindingCleanup,
	) {
		cleanup.started = true;
		let result: PromiseSettledResult<void> = { status: 'fulfilled', value: undefined };
		try {
			// setup 可能仍在异步创建资源，等待它交回清理函数。
			await binding.setup;
			await binding.scope.close();
		} catch (cause) {
			result = { status: 'rejected', reason: cause };
			this.#report(owner.id, 'PLUGIN_DEPENDENCY_CLEANUP_FAILED', cause);
		} finally {
			use.binding = undefined;
			cleanup.finish(result);
			this.refresh();
		}
	}

	#bindAvailable(cleaning: Set<string>): void {
		for (const owner of this.#ownerTopology().startOrder) {
			if (Object.keys(owner.dependsOn).some((id) => cleaning.has(id))) cleaning.add(owner.id);
			for (const use of owner.uses) {
				if (use.removed) {
					if (!use.binding) owner.uses.delete(use);
					continue;
				}
				const services = this.#resolve(owner, use);
				if (!services) use.failed = undefined;
				else if (!cleaning.has(owner.id) && !use.binding && !sameServices(use.failed, services))
					this.#bind(owner, use, services);
			}
		}
	}

	#bind(owner: PluginDependencyOwner, use: ServiceUse, services: readonly ServiceRegistration[]): void {
		const scope = new this.#Scope((cause) => this.#report(owner.id, 'PLUGIN_DEPENDENCY_CLEANUP_FAILED', cause));

		const isCurrent = () => this.#isCurrent(owner, use, binding);

		const guard = () => {
			if (!isCurrent()) throw new CodedError('PLUGIN_SERVICE_EXPIRED');
		};

		// 推迟到绑定写入 use.binding 后运行，setup 和服务访问共用同一有效性检查。
		const setup = Promise.resolve()
			.then(async () => {
				if (!isCurrent()) return;
				const plugin = Object.freeze(
					Object.fromEntries(
						Object.keys(use.selection).map((alias, index) => [
							alias,
							bindService(services[index].value, guard),
						]),
					),
				);
				const unregisterHandles = new WeakSet<Cleanup>();
				const context: DependencyScope = {
					plugin,
					signal: scope.signal,

					provide: (name: string, value: unknown) => this.provide(owner, scope, name, value, isCurrent),

					onDispose(cleanup) {
						const unregister = scope.onDispose(cleanup);
						unregisterHandles.add(unregister);
						return unregister;
					},
				};
				const cleanup = await scope.run(() => use.setup(context));
				// A concise setup may return scope.onDispose(...). Its cleanup is already registered.
				if (typeof cleanup === 'function' && !unregisterHandles.has(cleanup)) scope.onDispose(cleanup);
			})
			.catch((cause: unknown) => {
				if (!isCurrent()) return;
				// 同一组服务失败后等待依赖变化，避免协调任务立即重试同一个回调。
				use.failed = services;
				this.#report(owner.id, 'PLUGIN_DEPENDENCY_SETUP_FAILED', cause);
				this.refresh();
			});
		const binding: ServiceBinding = { scope, services, setup };
		use.binding = binding;
	}

	#isCurrent(owner: PluginDependencyOwner, use: ServiceUse, binding: ServiceBinding): boolean {
		return (
			use.binding === binding &&
			!binding.cleanup &&
			!binding.scope.signal.aborted &&
			!sameServices(use.failed, binding.services) &&
			sameServices(this.#resolve(owner, use), binding.services)
		);
	}

	#resolve(owner: PluginDependencyOwner, use: ServiceUse): ServiceRegistration[] | undefined {
		if (use.removed || owner.state !== 'running' || owner.scope.signal.aborted) return;
		const services: ServiceRegistration[] = [];
		for (const [id, name] of Object.values(use.selection)) {
			const provider = this.#owners.get(id);
			const registration = provider?.services.get(name);
			if (!provider || !registration || !this.#isAvailable(id, owner.dependsOn[id]) || !registration.isCurrent())
				return;
			services.push(registration);
		}
		return services;
	}

	#isAvailable(id: string, range: string): boolean {
		const provider = this.#owners.get(id);
		return (
			!!provider &&
			provider.state === 'running' &&
			provider.readiness.state === 'ready' &&
			provider.canProvide() &&
			!provider.scope.signal.aborted &&
			semver.satisfies(provider.version, range) &&
			Object.entries(provider.dependsOn).every(([dependency, required]) =>
				this.#isAvailable(dependency, required),
			)
		);
	}

	#ownerTopology(): PluginOwnerTopology {
		if (this.#topology) return this.#topology;
		// 服务登记和 readiness 只改变可用性，实例加入或离开时才重算拓扑。
		const graph = buildPluginDependencyGraph(this.#owners.values());
		try {
			const startOrder = alg.topsort(graph).map((id) => graph.node(id));
			return (this.#topology = { graph, startOrder, stopOrder: startOrder.toReversed() });
		} catch (cause) {
			if (cause instanceof alg.CycleException) throw new CodedError('PLUGIN_DEPENDENCY_CYCLE', { cause });
			throw cause;
		}
	}

	#assertOwnerOpen(owner: PluginDependencyOwner): void {
		if (owner.state === 'stopping' || owner.scope.signal.aborted) throw new CodedError('PLUGIN_CONTEXT_EXPIRED');
	}
}

function sameServices(
	current: readonly ServiceRegistration[] | undefined,
	expected: readonly ServiceRegistration[],
): boolean {
	return current?.length === expected.length && expected.every((service, index) => service === current[index]);
}

/** 每次访问已绑定的 API 都复核作用域。方法返回的资源句柄由服务和调用方管理。 */
function bindService(value: unknown, guard: () => void): unknown {
	const cache = new WeakMap<object, object>();

	const bind = (member: unknown, receiver?: object): unknown => {
		if (typeof member === 'function') {
			return new Proxy(member, {
				apply(target, thisArg, args) {
					guard();
					return Reflect.apply(target, receiver ?? thisArg, args);
				},

				construct(target, args, newTarget) {
					guard();
					return Reflect.construct(target, args, newTarget);
				},
			});
		}
		if (!member || typeof member !== 'object') return member;
		const existing = cache.get(member);
		if (existing) return existing;
		// Array.isArray and JSON serialization use the proxy target’s internal array brand.
		const shadow: object = Array.isArray(member) ? [] : Object.create(null);
		const proxy = new Proxy(shadow, {
			get(_target, key) {
				guard();
				return bind(Reflect.get(member, key, member), member);
			},

			set(_target, key, replacement) {
				guard();
				return Reflect.set(member, key, replacement, member);
			},

			has(_target, key) {
				guard();
				return Reflect.has(member, key);
			},

			ownKeys() {
				guard();
				return Reflect.ownKeys(member);
			},

			getOwnPropertyDescriptor(target, key) {
				guard();
				if (key === 'length' && Array.isArray(target)) {
					// Array targets always own a non-configurable, writable length property.
					return { configurable: false, enumerable: false, writable: true, value: Reflect.get(member, key) };
				}
				const descriptor = Reflect.getOwnPropertyDescriptor(member, key);
				if (!descriptor) return;
				return {
					configurable: true,
					enumerable: descriptor.enumerable,

					get: () => {
						guard();
						return bind(Reflect.get(member, key, member), member);
					},
				};
			},
		});
		cache.set(member, proxy);
		return proxy;
	};

	return bind(value);
}
