import { useWebSocket, type UseWebSocketOptions, type UseWebSocketReturn } from '@vueuse/core';
import { pluginEndpoint } from '../../http/browser/http-plugin-client-api.js';
import type { LogApi } from '../../log/browser/log-api.js';
import type { PluginScopeApi } from '../../plugin/plugin-api.js';

export type PluginWsClientOptions = Pick<
	UseWebSocketOptions,
	'protocols' | 'autoReconnect' | 'onConnected' | 'onDisconnected' | 'onError' | 'onMessage'
> & {
	readonly signal?: AbortSignal;
	readonly binaryType?: BinaryType;
};

type Message = string | ArrayBuffer | Blob;

type WsConnection = Pick<UseWebSocketReturn<Message>, 'data' | 'status' | 'send' | 'close'>;

export interface PluginWsClientApi {
	url(path: string): string;
	/** 自动重连可选。断线期间发送直接返回 false。 */
	connect(path: string, options?: PluginWsClientOptions): WsConnection;
}

function socketUrl(ownerId: string, path: string): string {
	const address = pluginEndpoint(ownerId, path);
	address.protocol = address.protocol === 'https:' ? 'wss:' : 'ws:';
	return address.href;
}

export class PluginWsClient implements PluginWsClientApi {
	readonly #ownerId: string;
	readonly #scope: PluginScopeApi;
	readonly #log: Pick<LogApi, 'report'>;

	constructor(ownerId: string, scope: PluginScopeApi, log: Pick<LogApi, 'report'>) {
		this.#ownerId = ownerId;
		this.#scope = scope;
		this.#log = log;
		Object.freeze(this);
	}

	readonly url = (path: string): string => socketUrl(this.#ownerId, path);

	readonly connect = (path: string, options?: PluginWsClientOptions): WsConnection =>
		new PluginWsConnection(this.#ownerId, path, this.#scope, this.#log, options);
}

/** 持有一条连接的取消和回调；已经关闭的连接不会接受迟到事件。 */
class PluginWsConnection implements WsConnection {
	readonly #active: AbortSignal;
	readonly #socket: UseWebSocketReturn<Message>;
	#release: (() => void) | undefined;
	#closed = false;
	readonly data: WsConnection['data'];
	readonly status: WsConnection['status'];

	constructor(
		ownerId: string,
		path: string,
		scope: PluginScopeApi,
		log: Pick<LogApi, 'report'>,
		{ signal, binaryType = 'arraybuffer', ...options }: PluginWsClientOptions = {},
	) {
		this.#active = signal ? AbortSignal.any([signal, scope.signal]) : scope.signal;
		this.#active.throwIfAborted();

		const reportFailure = (ws: WebSocket, code: string): void => {
			if (this.#current(ws)) log.report({ source: ownerId, pluginId: ownerId, level: 'warn', code });
		};

		const notify = (ws: WebSocket, code: string, callback: () => unknown): void => {
			if (!this.#current(ws)) return;
			try {
				const result = callback();
				if (result !== undefined) void Promise.resolve(result).catch(() => reportFailure(ws, code));
			} catch {
				reportFailure(ws, code);
			}
		};

		this.#socket = useWebSocket<Message>(socketUrl(ownerId, path), {
			...options,
			autoClose: false,
			autoConnect: false,
			immediate: false,

			onConnected: (ws) =>
				notify(ws, 'PLUGIN_WS_CONNECT_CALLBACK_FAILED', () => {
					ws.binaryType = binaryType;
					return options.onConnected?.(ws);
				}),

			onDisconnected: (ws, event) =>
				notify(ws, 'PLUGIN_WS_DISCONNECT_CALLBACK_FAILED', () => options.onDisconnected?.(ws, event)),

			onMessage: (ws, event) =>
				notify(ws, 'PLUGIN_WS_MESSAGE_CALLBACK_FAILED', () => options.onMessage?.(ws, event)),

			onError: (ws, event) => notify(ws, 'PLUGIN_WS_ERROR_CALLBACK_FAILED', () => options.onError?.(ws, event)),
		});
		this.data = this.#socket.data;
		this.status = this.#socket.status;
		this.#release = scope.onDispose(this.#abort);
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

	readonly close: WsConnection['close'] = (code, reason) => {
		if (this.#closed) return;
		this.#closed = true;
		this.#active.removeEventListener('abort', this.#abort);
		this.#release?.();
		this.#release = undefined;
		this.#socket.close(code, reason);
	};

	readonly send: WsConnection['send'] = (data) =>
		!this.#closed && !this.#active.aborted && this.#socket.send(data, false);

	readonly #abort = (): void => this.close();

	#current(socket: WebSocket): boolean {
		return !this.#closed && !this.#active.aborted && this.#socket.ws.value === socket;
	}
}
