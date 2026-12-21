import type { PluginUploadOptions } from '../../infra/http/upload-http-types.js';
import type { z } from 'zod';
import { CodedError } from '../../infra/errors/error-api.js';
import {
	PluginStreamQueue,
	requestPlugin,
	requestPluginJson,
	requestPluginStream,
} from '../../infra/http/plugin-http-api.js';

/** 解析相对于插件路由根的地址，保留请求查询参数。 */
export function pluginEndpoint(ownerId: string, path: string): URL {
	const prefix = '/api/plugins/' + encodeURIComponent(ownerId);
	const url = new URL(prefix + '/' + path.replace(/^\//u, ''), location.origin);
	if (url.origin !== location.origin || !url.pathname.startsWith(prefix + '/') || url.hash)
		throw new CodedError('PLUGIN_ENDPOINT_INVALID');
	if (url.pathname === prefix + '/') url.pathname = prefix;
	return url;
}

export interface PluginHttpQueueApi {
	/** Upload and return the successful HTTP status. Shares concurrency with stream(). */
	upload(path: string, options: PluginUploadOptions): Promise<number>;
	stream(path: string, options?: RequestInit): Promise<Response>;
}

export interface PluginHttpClientApi {
	queue(options: { concurrency: number }): PluginHttpQueueApi;
	url(path: string): string;
	request(path: string, options?: RequestInit): Promise<Response>;
	/** Check HTTP errors without consuming a successful response body. */
	stream(path: string, options?: RequestInit): Promise<Response>;
	json<Schema extends z.ZodType>(path: string, schema: Schema, options?: RequestInit): Promise<z.output<Schema>>;
}

export class PluginHttpClient implements PluginHttpClientApi {
	readonly #ownerId: string;
	readonly #signal: AbortSignal;

	constructor(ownerId: string, signal: AbortSignal) {
		this.#ownerId = ownerId;
		this.#signal = signal;
		Object.freeze(this);
	}

	readonly url = (path: string): string => {
		this.#signal.throwIfAborted();
		return pluginEndpoint(this.#ownerId, path).href;
	};

	readonly request = async (path: string, options?: RequestInit): Promise<Response> =>
		requestPlugin(this.url(path), this.#signal, options);

	readonly queue = ({ concurrency }: { concurrency: number }): PluginHttpQueueApi =>
		new PluginStreamQueue(this.#signal, concurrency, this.url);

	readonly stream = async (path: string, options?: RequestInit): Promise<Response> =>
		requestPluginStream(this.url(path), this.#signal, options);

	readonly json = async <Schema extends z.ZodType>(
		path: string,
		schema: Schema,
		options?: RequestInit,
	): Promise<z.output<Schema>> => requestPluginJson(this.url(path), this.#signal, schema, options);
}

export { PluginHttpError } from '../../infra/http/plugin-http-api.js';

export { HttpProblemSchema } from '../../infra/http/http-problem-http-types.js';
