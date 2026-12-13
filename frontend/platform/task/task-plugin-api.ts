import { v4 as uuid } from 'uuid';
import type { LogApi } from '../log/log-api.js';
import type { PluginViewApi } from '../../plugin/runtime/plugin-view-api.js';
import type { PluginScopeApi } from '../../plugin/runtime/plugin-api.js';

export interface PluginTaskOptions {
	readonly name?: string;
	readonly signal?: AbortSignal;
	/** 普通关闭等待任务，强制关闭通过视图信号取消。 */
	readonly view?: PluginViewApi;
}

export interface PluginTaskEvent {
	readonly id: string;
	readonly name?: string;
	readonly startedAt: number;
	readonly durationMs?: number;
	readonly mode: 'run' | 'background';
	readonly outcome?: 'succeeded' | 'failed' | 'cancelled';
}

export interface PluginTasksApi {
	run<Result>(work: (signal: AbortSignal) => Result | Promise<Result>, options?: PluginTaskOptions): Promise<Result>;
	background(name: string, work: (signal: AbortSignal) => unknown, options?: Pick<PluginTaskOptions, 'signal'>): void;
	on(event: 'started' | 'settled', listener: (event: PluginTaskEvent) => void): () => void;
}

export class PluginTasks implements PluginTasksApi {
	readonly #pluginId: string;
	readonly #signal: AbortSignal;
	readonly #log: Pick<LogApi, 'report'>;
	readonly #listeners = {
		started: new Set<(event: PluginTaskEvent) => void>(),
		settled: new Set<(event: PluginTaskEvent) => void>(),
	};

	constructor(pluginId: string, scope: PluginScopeApi, log: Pick<LogApi, 'report'>) {
		this.#pluginId = pluginId;
		this.#signal = scope.signal;
		this.#log = log;
		scope.onDispose(() => {
			this.#listeners.started.clear();
			this.#listeners.settled.clear();
		});
		Object.freeze(this);
	}

	readonly run = <Result>(
		work: (signal: AbortSignal) => Result | Promise<Result>,
		options?: PluginTaskOptions,
	): Promise<Result> => this.#execute('run', work, options);

	readonly background: PluginTasksApi['background'] = (name, work, options) => {
		void this.#execute(
			'background',
			async (active) => {
				try {
					await work(active);
				} catch (cause) {
					if (!active.aborted) this.#report('PLUGIN_BACKGROUND_TASK_FAILED', true);
					throw cause;
				}
			},
			{ name, signal: options?.signal },
		).catch(() => undefined);
	};

	readonly on: PluginTasksApi['on'] = (event, listener) => {
		this.#signal.throwIfAborted();
		const listeners = this.#listeners[event];
		listeners.add(listener);
		return () => {
			listeners.delete(listener);
		};
	};

	#report(code: string, userVisible = false): void {
		const pluginId = this.#pluginId;
		if (!this.#signal.aborted) this.#log.report({ source: pluginId, pluginId, level: 'error', code, userVisible });
	}

	#publish(name: 'started' | 'settled', event: PluginTaskEvent): void {
		const listeners = this.#listeners[name];
		for (const listener of listeners)
			void Promise.resolve()
				.then(async () => {
					if (!this.#signal.aborted && listeners.has(listener)) await listener(event);
				})
				.catch(() => this.#report('PLUGIN_TASK_LISTENER_FAILED'));
	}

	async #execute<Result>(
		mode: PluginTaskEvent['mode'],
		work: (signal: AbortSignal) => Result | Promise<Result>,
		{ name, signal: external, view }: PluginTaskOptions = {},
	): Promise<Result> {
		const active = AbortSignal.any([this.#signal, ...(external ? [external] : []), ...(view ? [view.signal] : [])]);
		active.throwIfAborted();
		const start = performance.now();
		const task = Object.freeze({ id: uuid(), name, mode, startedAt: Date.now() });
		let outcome: PluginTaskEvent['outcome'] = 'failed';
		const release = view?.onBeforeClose(async (event) => {
			try {
				await pending;
			} catch {
				if (!active.aborted && !event.signal.aborted) event.preventDefault();
			}
		});
		const pending = Promise.resolve().then(async () => {
			active.throwIfAborted();
			const result = await work(active);
			active.throwIfAborted();
			return result;
		});
		this.#publish('started', task);
		try {
			const result = await pending;
			active.throwIfAborted();
			outcome = 'succeeded';
			return result;
		} catch (cause) {
			active.throwIfAborted();
			throw cause;
		} finally {
			release?.();
			this.#publish(
				'settled',
				Object.freeze({
					...task,
					durationMs: performance.now() - start,
					outcome: active.aborted ? 'cancelled' : outcome,
				}),
			);
		}
	}
}
