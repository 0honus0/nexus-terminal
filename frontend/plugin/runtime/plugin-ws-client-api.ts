import { WsConnection, type WsConnectionApi, type WsOptions, type WsCallback } from '../../platform/ws/ws-api.js';
import type { LogApi } from '../../platform/log/log-api.js';
import { pluginEndpoint } from './plugin-http-client-api.js';

const failures = {
	connect: 'PLUGIN_WS_CONNECT_CALLBACK_FAILED',
	disconnect: 'PLUGIN_WS_DISCONNECT_CALLBACK_FAILED',
	error: 'PLUGIN_WS_ERROR_CALLBACK_FAILED',
	message: 'PLUGIN_WS_MESSAGE_CALLBACK_FAILED',
} satisfies Record<WsCallback, string>;

export type PluginWsClientOptions = WsOptions;

export interface PluginWsClientApi {
	url(path: string): string;
	/** 自动重连可选。断线期间发送直接返回 false。 */
	connect(path: string, options?: PluginWsClientOptions): WsConnectionApi;
}

function socketUrl(ownerId: string, path: string): string {
	const address = pluginEndpoint(ownerId, path);
	address.protocol = address.protocol === 'https:' ? 'wss:' : 'ws:';
	return address.href;
}

export class PluginWsClient implements PluginWsClientApi {
	readonly #ownerId: string;
	readonly #signal: AbortSignal;
	readonly #log: Pick<LogApi, 'report'>;

	constructor(ownerId: string, signal: AbortSignal, log: Pick<LogApi, 'report'>) {
		this.#ownerId = ownerId;
		this.#signal = signal;
		this.#log = log;
		Object.freeze(this);
	}

	readonly url = (path: string): string => {
		this.#signal.throwIfAborted();
		return socketUrl(this.#ownerId, path);
	};

	readonly connect = (path: string, options?: PluginWsClientOptions): WsConnectionApi =>
		new WsConnection(
			this.url(path),
			this.#signal,
			(kind) => {
				this.#log.report({
					source: this.#ownerId,
					pluginId: this.#ownerId,
					level: 'warn',
					code: failures[kind],
				});
			},
			options,
		);
}
