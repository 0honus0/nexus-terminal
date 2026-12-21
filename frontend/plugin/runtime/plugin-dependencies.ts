import { Graph, alg, type Label } from '@dagrejs/graphlib';
import satisfies from 'semver/functions/satisfies.js';
import { CodedError } from '../../infra/errors/error-api.js';
import { validOptionalServices } from './plugin-manifest-types.js';
import { BrowserPluginScope } from './plugin-scope.js';
import type { PluginScope, PluginScopeApi } from '../services/plugin-api.js';
import { PluginServiceSelectionSchema, type PluginServiceSelection } from '../services/plugin-service-types.js';
import { PluginReadinessUpdateSchema, type PluginReadiness } from '../services/plugin-state-types.js';

export interface PluginIdentity {
	readonly id: string;
	readonly version: string;
	readonly dependsOn: Readonly<Record<string, string>>;
	readonly optionalServices?: Readonly<Record<string, string>>;
}

export function checkPluginDependencies({ id, dependsOn, optionalServices }: PluginIdentity): void {
	if (Object.hasOwn(dependsOn, id)) throw new CodedError('PLUGIN_SELF_DEPENDENCY');
	if (!validOptionalServices(id, dependsOn, optionalServices))
		throw new CodedError('PLUGIN_OPTIONAL_SERVICES_INVALID');
}

function providerRange(
	{ id: ownerId, linked, dependsOn, optionalServices }: PluginDependencyOwner,
	id: string,
): string | undefined {
	if (linked && ownerId !== id) return '*';
	if (Object.hasOwn(dependsOn, id)) return dependsOn[id];
	if (optionalServices && Object.hasOwn(optionalServices, id)) return optionalServices[id];
}

interface ServiceRegistration {
	readonly scope: PluginScope;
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
	readonly owner: PluginDependencyOwner;
	readonly use: ServiceUse;
	readonly services: readonly ServiceRegistration[];
	readonly scope: PluginScope;
	readonly setup: Promise<void | Cleanup>;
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
	readonly linked: boolean;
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
	readonly #bindings = new Set<ServiceBinding>();
	readonly #available = new Map<string, string>();
	#topology: PluginOwnerTopology | undefined;
	#scheduled = false;

	constructor(report: ReportFailure) {
		this.#report = report;
	}

	registerLinked(identity: Pick<PluginIdentity, 'id' | 'version'>, scope: PluginScope): PluginDependencyOwner {
		return this.#register({ ...identity, dependsOn: {} }, scope, () => true, true);
	}

	register(identity: PluginIdentity, scope: PluginScope, canProvide = () => true): PluginDependencyOwner {
		return this.#register(identity, scope, canProvide, false);
	}

	#register(
		identity: PluginIdentity,
		scope: PluginScope,
		canProvide: () => boolean,
		linked: boolean,
	): PluginDependencyOwner {
		checkPluginDependencies(identity);
		const { id, version, dependsOn, optionalServices } = identity;
		if (this.#owners.has(id)) throw new CodedError('PLUGIN_DUPLICATE_ID');
		const owner: PluginDependencyOwner = {
			linked,
			id,
			version,
			dependsOn,
			optionalServices,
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

	async drain(owner: PluginDependencyOwner): Promise<void> {
		this.refresh();
		// 显式停用只等待自己的绑定及受影响的下游，其他分支由日常协调处理。
		const affected = new Set(alg.preorder(this.#ownerTopology().graph, [owner.id]));
		const failures: unknown[] = [];
		for (;;) {
			const pending: Promise<PromiseSettledResult<void>>[] = [];
			const scopes = new Set<PluginScope>();
			for (const binding of this.#bindings) {
				if (!binding.cleanup) continue;
				if (
					binding.owner === owner ||
					binding.services.some(({ ownerId, scope }) => affected.has(ownerId) || scopes.has(scope))
				) {
					scopes.add(binding.scope);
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
		const registration: ServiceRegistration = { ownerId: owner.id, scope, value, isCurrent };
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
			if (providerRange(owner, providerId) === undefined) throw new CodedError('PLUGIN_DEPENDENCY_UNDECLARED');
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

	/** 先标记本批停用的实例，再根据服务、就绪状态与宿主准入条件检查所有绑定。 */
	refresh(stopping: readonly PluginDependencyOwner[] = []): void {
		for (const owner of stopping) owner.state = 'stopping';
		// 同步失效，异步清理。快速恢复的服务也不能让旧句柄重新可用。
		this.#invalidateBindings();
		if (!this.#scheduled) {
			this.#scheduled = true;
			queueMicrotask(() => {
				this.#scheduled = false;
				this.#reconcile();
			});
		}
	}

	#reconcile(): void {
		const { graph, stopOrder } = this.#ownerTopology();
		const cleaning = new Set<string>();
		// 实际转交的服务必须等接收它的绑定清理完成。双向可选声明不能让两个根实例互等。
		const waitingScopes = new Set<PluginScope>();
		for (const binding of this.#bindings) {
			if (!binding.cleanup) continue;
			// 可选绑定只阻止该次 use 重绑，不暂停独立的必需服务和下游。
			if (binding.services.every(({ ownerId }) => Object.hasOwn(binding.owner.dependsOn, ownerId))) {
				cleaning.add(binding.owner.id);
			}
			for (const service of binding.services) waitingScopes.add(service.scope);
		}
		const waitingForConsumers = new Set<string>();
		for (const owner of stopOrder) {
			const waiting = waitingForConsumers.has(owner.id);
			// 同一实例按登记逆序清理，提供方等下游释放后再清理。
			const uses = [...owner.uses];
			const use =
				uses.find(({ binding }) => binding?.cleanup?.started) ??
				uses.findLast(({ binding }) => binding?.cleanup && !waitingScopes.has(binding.scope));
			if (use) {
				const binding = use.binding!;
				if (!waiting && !binding.cleanup!.started) void this.#closeBinding(binding);
			}
			if (use || waiting) {
				for (const provider of graph.predecessors(owner.id) ?? []) waitingForConsumers.add(provider);
			}
		}
		this.#bindAvailable(cleaning);
	}

	#invalidateBindings(): void {
		const invalidated: ServiceBinding[] = [];
		// 按提供方到消费者的顺序计算一次准入。共享上游只查一次，转交的服务也能同步失效。
		this.#available.clear();
		for (const owner of this.#ownerTopology().startOrder) {
			if (
				owner.state === 'running' &&
				!owner.scope.signal.aborted &&
				owner.readiness.state === 'ready' &&
				owner.canProvide() &&
				Object.entries(owner.dependsOn).every(([id, range]) => this.#availableFor(id, range))
			)
				this.#available.set(owner.id, owner.version);
		}
		// 可选服务与必需依赖拓扑无关。实际绑定总晚于提供其服务的作用域，按交付顺序传播失效。
		for (const binding of this.#bindings) {
			if (binding.cleanup) continue;
			const { owner, use } = binding;
			const services = this.#resolve(owner, use);
			if (!sameServices(use.failed, binding.services) && sameServices(services, binding.services)) continue;
			let finish!: BindingCleanup['finish'];
			const settled = new Promise<PromiseSettledResult<void>>((resolve) => (finish = resolve));
			binding.cleanup = { settled, finish, started: false };
			invalidated.push(binding);
		}
		// 即使同一轮事件中服务就已恢复，曾经失败的绑定也应有一次重试机会。
		for (const owner of this.#owners.values()) {
			for (const use of owner.uses) {
				if (use.failed && !this.#resolve(owner, use)) use.failed = undefined;
			}
		}
		// 所有旧句柄均已失效，再按下游优先的顺序通知插件。
		for (const binding of invalidated.reverse()) binding.scope.abort();
	}

	async #closeBinding(binding: ServiceBinding) {
		const { owner, use } = binding;
		const cleanup = binding.cleanup!;
		cleanup.started = true;
		let result: PromiseSettledResult<void> = { status: 'fulfilled', value: undefined };
		try {
			try {
				const lateCleanup = await binding.setup;
				await lateCleanup?.();
			} finally {
				await binding.scope.close();
			}
		} catch (cause) {
			result = { status: 'rejected', reason: cause };
			this.#report(owner.id, 'PLUGIN_DEPENDENCY_CLEANUP_FAILED', cause);
		} finally {
			this.#bindings.delete(binding);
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
		const scope = new BrowserPluginScope((cause) =>
			this.#report(owner.id, 'PLUGIN_DEPENDENCY_CLEANUP_FAILED', cause),
		);

		const isCurrent = () => use.binding === binding && !binding.cleanup && !scope.signal.aborted;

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
				if (typeof cleanup !== 'function' || unregisterHandles.has(cleanup)) return;
				// 取消后 onDispose 会立即调度清理。迟到的返回值必须等下游排空后再执行。
				if (scope.signal.aborted) return cleanup;
				scope.onDispose(cleanup);
			})
			.catch((cause: unknown) => {
				if (!isCurrent()) return;
				// 同一组服务失败后等待依赖变化，避免协调任务立即重试同一个回调。
				use.failed = services;
				this.refresh();
				this.#report(owner.id, 'PLUGIN_DEPENDENCY_SETUP_FAILED', cause);
			});
		const binding: ServiceBinding = { owner, use, scope, services, setup };
		this.#bindings.add(binding);
		use.failed = undefined;
		use.binding = binding;
	}

	#resolve(owner: PluginDependencyOwner, use: ServiceUse): ServiceRegistration[] | undefined {
		if (use.removed || owner.state !== 'running' || owner.scope.signal.aborted) return;
		const services: ServiceRegistration[] = [];
		for (const [id, name] of Object.values(use.selection)) {
			const registration = this.#owners.get(id)?.services.get(name);
			const range = providerRange(owner, id);
			if (!registration || range === undefined || !this.#availableFor(id, range) || !registration.isCurrent())
				return;
			services.push(registration);
		}
		return services;
	}

	#availableFor(id: string, range: string): boolean {
		const version = this.#available.get(id);
		return version !== undefined && satisfies(version, range);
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
