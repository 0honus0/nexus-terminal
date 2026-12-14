import { effectScope, watch, type EffectScope } from 'vue';
import { z } from 'zod';
import type { LogApi } from '../../platform/log/log-api.js';
import type { StateClient, StateUnconfirmed } from '../../platform/state/state-api.js';
import { StateTopicSchema, type StateTopic } from '../../platform/state/state-ws-types.js';

export type PluginStateUnconfirmed = StateUnconfirmed | 'invalid';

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
	readonly #signal: AbortSignal;
	readonly #client: StateClientSource;
	readonly #log: Pick<LogApi, 'report'>;
	readonly #topics = new Map<string, Topic>();

	constructor(pluginId: string, signal: AbortSignal, client: StateClientSource, log: Pick<LogApi, 'report'>) {
		this.#pluginId = pluginId;
		this.#signal = signal;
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
		const active = signal ? AbortSignal.any([signal, this.#signal]) : this.#signal;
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
		const source = this.#client;

		const reportFailure = () => {
			if (!active.aborted) this.#report('PLUGIN_STATE_OBSERVER_FAILED');
		};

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
			if (!entry.listeners.size) {
				topics.delete(name);
				entry.effects.stop();
			}
		}

		entry.listeners.add(listener);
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
		let initial = true;
		try {
			entry.effects.run(() =>
				watch(
					this.#client,
					(client, _, onCleanup) => {
						if (this.#signal.aborted) return;
						entry.client = client;
						publish({ reason: 'disconnected' });
						if (!client || !entry.effects.active || this.#client() !== client) return;
						let live = true;
						let release: (() => void) | undefined;

						const detach = () => {
							live = false;
							try {
								release?.();
							} catch {
								this.#report('PLUGIN_STATE_UNSUBSCRIBE_FAILED');
							}
						};

						onCleanup(detach);

						const publishCurrent = (status: Status) => {
							if (live && !this.#signal.aborted && this.#client() === client) publish(status);
						};

						try {
							release = client.subscribe(identity, z.unknown(), {
								updated: (value) => publishCurrent({ value }),

								unconfirmed: (reason) => publishCurrent({ reason }),
							});
						} catch (cause) {
							// 首次调用可直接反馈给订阅者。切换会话时保留观察，之后的客户端仍可恢复。
							if (initial) throw cause;
							if (live && this.#client() === client) {
								live = false;
								this.#report('PLUGIN_STATE_SUBSCRIBE_FAILED');
								publish({ reason: 'unavailable' });
							}
							return;
						}
						if (!live) detach();
					},
					{ immediate: true },
				),
			);
			initial = false;
		} catch (cause) {
			entry.effects.stop();
			throw cause;
		}
	}

	#report(code: string) {
		if (!this.#signal.aborted)
			this.#log.report({ source: this.#pluginId, pluginId: this.#pluginId, level: 'warn', code });
	}
}
