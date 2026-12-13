import { effectScope, watch, type EffectScope } from 'vue';
import { z } from 'zod';
import type { LogApi } from '../log/log-api.js';
import type { PluginScopeApi } from '../../plugin/runtime/plugin-api.js';
import type { StateClient } from './state-api.js';
import { StateTopicSchema, type StateTopic } from './state-ws-types.js';

export type PluginStateUnconfirmed = 'disconnected' | 'unavailable' | 'resync' | 'invalid';

export interface PluginStateObserver<Value> {
	updated(value: Value): void;
	unconfirmed?(reason: PluginStateUnconfirmed): void;
}

export interface PluginStateClientApi {
	/** 在宿主的会话连接订阅本插件主题。每项订阅可单独撤销。 */
	subscribe<Schema extends z.ZodType>(
		name: string,
		schema: Schema,
		observer: PluginStateObserver<z.output<Schema>>,
		signal?: AbortSignal,
	): () => void;
}

type Status = { value: unknown } | { reason: PluginStateUnconfirmed };

interface Topic {
	client?: ReturnType<StateClientSource>;
	current?: Status;
	readonly listeners: Set<(status: Status) => void>;
	readonly effects: EffectScope;
}

export type StateClientSource = () => Pick<StateClient, 'subscribe'> | undefined;

export class PluginStateClient implements PluginStateClientApi {
	readonly #pluginId: string;
	readonly #scope: PluginScopeApi;
	readonly #client: StateClientSource;
	readonly #log: Pick<LogApi, 'report'>;
	readonly #topics = new Map<string, Topic>();

	constructor(pluginId: string, scope: PluginScopeApi, client: StateClientSource, log: Pick<LogApi, 'report'>) {
		this.#pluginId = pluginId;
		this.#scope = scope;
		this.#client = client;
		this.#log = log;
		Object.freeze(this);
	}

	readonly subscribe = <Schema extends z.ZodType>(
		name: string,
		schema: Schema,
		observer: PluginStateObserver<z.output<Schema>>,
		signal?: AbortSignal,
	): (() => void) => {
		const scope = this.#scope;
		const active = signal ? AbortSignal.any([signal, scope.signal]) : scope.signal;
		active.throwIfAborted();
		const pluginId = this.#pluginId;
		const identity = StateTopicSchema.parse({ pluginId, name });
		const existing = this.#topics.get(name);
		const entry: Topic = existing ?? { listeners: new Set<(status: Status) => void>(), effects: effectScope(true) };
		const topics = this.#topics;
		if (!existing) {
			this.#observe(entry, identity);
			topics.set(name, entry);
		}
		const log = this.#log;
		const source = this.#client;

		function reportFailure(): void {
			if (!active.aborted)
				log.report({ source: pluginId, pluginId, level: 'warn', code: 'PLUGIN_STATE_OBSERVER_FAILED' });
		}

		// 切换会话和 Vue 执行 watch 清理之间，阻止继续分发或重放上一连接的快照。
		function subscribed(): boolean {
			return !active.aborted && entry.listeners.has(listener) && entry.client === source();
		}

		function listener(status: Status): void {
			if (!subscribed()) return;
			try {
				let result: unknown;
				if ('reason' in status) result = observer.unconfirmed?.(status.reason);
				else {
					// Zod 的 unknown/custom 可能按引用返回，观察者不能改写共享补丁基线。
					const parsed = schema.safeParse(structuredClone(status.value));
					// 插件的校验回调可以同步撤销订阅或切换会话。
					if (!subscribed()) return;
					result = parsed.success ? observer.updated(parsed.data) : observer.unconfirmed?.('invalid');
				}
				if (result !== undefined) void Promise.resolve(result).catch(reportFailure);
			} catch {
				reportFailure();
			}
		}

		function release(): void {
			if (!entry.listeners.delete(listener)) return;
			active.removeEventListener('abort', release);
			untrack();
			if (!entry.listeners.size) {
				entry.effects.stop();
				topics.delete(name);
			}
		}

		entry.listeners.add(listener);
		const untrack = scope.onDispose(release);
		active.addEventListener('abort', release, { once: true });
		if (active.aborted) release();
		else if (entry.current) listener(entry.current);
		return release;
	};

	#observe(entry: Topic, identity: StateTopic): void {
		function publish(status: Status): void {
			entry.current = status;
			for (const listener of [...entry.listeners]) listener(status);
		}

		// 共享主题的生命周期属于所有订阅者，而非首次调用的组件。
		try {
			entry.effects.run(() =>
				watch(
					this.#client,
					(client, _, onCleanup) => {
						if (this.#scope.signal.aborted) return;
						entry.client = client;
						publish({ reason: 'disconnected' });
						if (!client || !entry.effects.active || this.#client() !== client) return;
						let live = true;
						let release: (() => void) | undefined;
						onCleanup(() => {
							live = false;
							release?.();
						});

						const publishCurrent = (status: Status) => {
							if (live && !this.#scope.signal.aborted && this.#client() === client) publish(status);
						};

						release = client.subscribe(identity, z.unknown(), {
							updated: (value) => publishCurrent({ value }),

							unconfirmed: (reason) => publishCurrent({ reason }),
						});
						if (!live) release();
					},
					{ immediate: true },
				),
			);
		} catch (cause) {
			entry.effects.stop();
			throw cause;
		}
	}
}
