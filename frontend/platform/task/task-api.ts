import { v4 as uuid } from 'uuid';

/** 执行器只参加关闭协商，不拥有视图，也不能主动关闭视图。 */
interface TaskView {
	readonly signal: AbortSignal;
	onBeforeClose(
		check: (event: { readonly signal: AbortSignal; preventDefault(): void }) => Promise<void>,
	): () => void;
}

type Failure = 'background' | 'listener';

export interface TaskOptions<View extends TaskView = TaskView> {
	readonly name?: string;
	readonly signal?: AbortSignal;
	/** 普通关闭等待任务，强制关闭通过视图信号取消。 */
	readonly view?: View;
}

export interface TaskEvent {
	readonly id: string;
	readonly name?: string;
	readonly startedAt: number;
	readonly durationMs?: number;
	readonly mode: 'run' | 'background';
	readonly outcome?: 'succeeded' | 'failed' | 'cancelled';
}

export interface TasksApi<View extends TaskView = TaskView> {
	run<Result>(work: (signal: AbortSignal) => Result | Promise<Result>, options?: TaskOptions<View>): Promise<Result>;
	background(name: string, work: (signal: AbortSignal) => unknown, options?: Pick<TaskOptions, 'signal'>): void;
	on(event: 'started' | 'settled', listener: (event: TaskEvent) => void): () => void;
}

export class Tasks implements TasksApi {
	readonly #signal: AbortSignal;
	readonly #report: (failure: Failure) => void;
	readonly #listeners = {
		started: new Set<(event: TaskEvent) => void>(),
		settled: new Set<(event: TaskEvent) => void>(),
	};

	constructor(signal: AbortSignal, report: (failure: Failure) => void) {
		signal.throwIfAborted();
		this.#signal = signal;
		this.#report = report;
		signal.addEventListener(
			'abort',
			() => {
				this.#listeners.started.clear();
				this.#listeners.settled.clear();
			},
			{ once: true },
		);
		Object.freeze(this);
	}

	readonly run = <Result>(
		work: (signal: AbortSignal) => Result | Promise<Result>,
		options?: TaskOptions,
	): Promise<Result> => this.#execute('run', work, options);

	readonly background: TasksApi['background'] = (name, work, options) => {
		void this.#execute(
			'background',
			async (active) => {
				try {
					await work(active);
				} catch (cause) {
					if (!active.aborted) this.#report('background');
					throw cause;
				}
			},
			{ name, signal: options?.signal },
		).catch(() => undefined);
	};

	readonly on: TasksApi['on'] = (event, listener) => {
		this.#signal.throwIfAborted();
		const listeners = this.#listeners[event];
		listeners.add(listener);
		return () => {
			listeners.delete(listener);
		};
	};

	#publish(name: 'started' | 'settled', event: TaskEvent): void {
		const listeners = this.#listeners[name];
		for (const listener of listeners)
			void Promise.resolve()
				.then(async () => {
					if (!this.#signal.aborted && listeners.has(listener)) await listener(event);
				})
				.catch(() => {
					if (!this.#signal.aborted) this.#report('listener');
				});
	}

	async #execute<Result>(
		mode: TaskEvent['mode'],
		work: (signal: AbortSignal) => Result | Promise<Result>,
		{ name, signal: external, view }: TaskOptions = {},
	): Promise<Result> {
		const active = AbortSignal.any([this.#signal, ...(external ? [external] : []), ...(view ? [view.signal] : [])]);
		active.throwIfAborted();
		const start = performance.now();
		const task = Object.freeze({ id: uuid(), name, mode, startedAt: Date.now() });
		let outcome: TaskEvent['outcome'] = 'failed';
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
