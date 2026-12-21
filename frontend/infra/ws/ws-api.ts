import { useWebSocket, type UseWebSocketOptions, type UseWebSocketReturn } from '@vueuse/core';

/** 由持有者决定何时连接与关闭，组件卸载不会中断会话连接。 */
export function createWsTransport<T = string>(url: string, options: UseWebSocketOptions) {
	return useWebSocket<T>(url, { ...options, autoClose: false, autoConnect: false, immediate: false });
}

export type WsOptions = Pick<
	UseWebSocketOptions,
	'protocols' | 'autoReconnect' | 'onConnected' | 'onDisconnected' | 'onError' | 'onMessage'
> & {
	readonly signal?: AbortSignal;
	readonly binaryType?: BinaryType;
};

type Message = string | ArrayBuffer | Blob;

export type WsConnectionApi = Pick<UseWebSocketReturn<Message>, 'data' | 'status' | 'send' | 'close'>;

export type WsCallback = 'connect' | 'disconnect' | 'message' | 'error';

/** 持有一条连接的取消和回调；已经关闭的连接不会接受迟到事件。 */
export class WsConnection implements WsConnectionApi {
	readonly #active: AbortSignal;
	readonly #socket: UseWebSocketReturn<Message>;
	#closed = false;
	readonly data: WsConnectionApi['data'];
	readonly status: WsConnectionApi['status'];

	constructor(
		url: string,
		owner: AbortSignal,
		report: (callback: WsCallback) => void,
		{ signal, binaryType = 'arraybuffer', autoReconnect, ...options }: WsOptions = {},
	) {
		this.#active = signal ? AbortSignal.any([signal, owner]) : owner;
		this.#active.throwIfAborted();

		const reportFailure = (ws: WebSocket, code: WsCallback): void => {
			// 自然断线后，已派发回调仍可能异步失败。
			if (!this.#active.aborted && this.#socket.ws.value === ws) report(code);
		};

		const notify = (ws: WebSocket, code: WsCallback, callback: () => unknown, terminal = false): void => {
			if (!this.#current(ws)) return;
			if (terminal) this.#finish();
			try {
				const result = callback();
				if (result !== undefined) void Promise.resolve(result).catch(() => reportFailure(ws, code));
			} catch {
				reportFailure(ws, code);
			}
		};

		const reconnect = typeof autoReconnect === 'object' ? { ...autoReconnect } : autoReconnect;
		if (typeof reconnect === 'object') {
			const { retries, delay, onFailed } = reconnect;
			const code = 'disconnect';

			const failed = (): void => {
				const ws = this.#socket.ws.value;
				if (ws) notify(ws, code, () => onFailed?.(), true);
			};

			reconnect.onFailed = failed;
			if (typeof retries === 'function')
				reconnect.retries = (attempt) => {
					const ws = this.#socket.ws.value;
					if (!ws || !this.#current(ws)) return false;
					try {
						return retries(attempt) && this.#current(ws);
					} catch {
						reportFailure(ws, code);
						return false;
					}
				};
			if (typeof delay === 'function')
				reconnect.delay = (attempt) => {
					const ws = this.#socket.ws.value;
					if (!ws || !this.#current(ws)) return 0;
					try {
						const wait = delay(attempt);
						return this.#current(ws) ? wait : 0;
					} catch {
						reportFailure(ws, code);
						// VueUse 已决定重连，延迟回调无法否决本轮。显式关闭阻止下一次打开。
						failed();
						this.#socket.close();
						return 0;
					}
				};
		}

		this.#socket = createWsTransport<Message>(url, {
			protocols: options.protocols,
			autoReconnect: reconnect,

			onConnected: (ws) =>
				notify(ws, 'connect', () => {
					ws.binaryType = binaryType;
					return options.onConnected?.(ws);
				}),

			onDisconnected: (ws, event) =>
				notify(ws, 'disconnect', () => options.onDisconnected?.(ws, event), !autoReconnect),

			onMessage: (ws, event) => notify(ws, 'message', () => options.onMessage?.(ws, event)),

			onError: (ws, event) => notify(ws, 'error', () => options.onError?.(ws, event)),
		});
		this.data = this.#socket.data;
		this.status = this.#socket.status;
		this.#active.addEventListener('abort', this.#abort, { once: true });
		try {
			this.#active.throwIfAborted();
			this.#socket.open();
			if (this.#socket.ws.value) this.#socket.ws.value.binaryType = binaryType;
		} catch (cause) {
			this.close();
			throw cause;
		}
		Object.freeze(this);
	}

	readonly close: WsConnectionApi['close'] = (code, reason) => {
		if (this.#closed) return;
		this.#socket.close(code, reason);
		this.#finish();
	};

	#finish(): void {
		this.#closed = true;
		this.#active.removeEventListener('abort', this.#abort);
	}

	readonly send: WsConnectionApi['send'] = (data) =>
		!this.#closed && !this.#active.aborted && this.#socket.send(data, false);

	readonly #abort = (): void => this.close();

	#current(socket: WebSocket): boolean {
		return !this.#closed && !this.#active.aborted && this.#socket.ws.value === socket;
	}
}
