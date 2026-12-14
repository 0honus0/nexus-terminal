import type { z } from 'zod';
import { CodedError } from '../../platform/errors/error-api.js';
import { HttpProblemSchema } from '../../platform/http/http-problem-http-types.js';

/** 解析相对于插件路由根的地址，保留请求查询参数。 */
export function pluginEndpoint(ownerId: string, path: string): URL {
	const prefix = '/api/plugins/' + encodeURIComponent(ownerId);
	const url = new URL(prefix + '/' + path.replace(/^\//u, ''), location.origin);
	if (url.origin !== location.origin || !url.pathname.startsWith(prefix + '/') || url.hash)
		throw new CodedError('PLUGIN_ENDPOINT_INVALID');
	if (url.pathname === prefix + '/') url.pathname = prefix;
	return url;
}

/** 服务器返回的 HTTP 失败。请求取消和网络失败保留 Fetch 的异常语义。 */
export class PluginHttpError extends Error {
	override readonly name = 'PluginHttpError';

	constructor(
		readonly status: number,
		readonly code: string,
	) {
		super(code);
	}
}

export interface PluginHttpClientApi {
	url(path: string): string;
	request(path: string, options?: RequestInit): Promise<Response>;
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

	readonly request = (path: string, options?: RequestInit): Promise<Response> => this.#fetch(path, options);

	#requestSignal(options?: RequestInit): AbortSignal {
		return options?.signal ? AbortSignal.any([this.#signal, options.signal]) : this.#signal;
	}

	async #fetch(
		path: string,
		options: RequestInit | undefined,
		signal = this.#requestSignal(options),
	): Promise<Response> {
		signal.throwIfAborted();
		let response: Response;
		try {
			response = await fetch(this.url(path), {
				...options,
				credentials: 'same-origin',
				redirect: 'error',
				signal,
			});
		} catch (cause) {
			signal.throwIfAborted();
			throw cause;
		}
		if (signal.aborted) {
			// A response that arrives after cancellation must not retain an unread body.
			void response.body?.cancel().catch(() => undefined);
			signal.throwIfAborted();
		}
		return response;
	}

	readonly json = async <Schema extends z.ZodType>(
		path: string,
		schema: Schema,
		options?: RequestInit,
	): Promise<z.output<Schema>> => {
		const signal = this.#requestSignal(options);
		const response = await this.#fetch(path, options, signal);
		try {
			if (!response.ok) {
				const problem = HttpProblemSchema.safeParse(await response.json().catch(() => undefined));
				throw new PluginHttpError(response.status, problem.data?.code ?? 'PLUGIN_HTTP_REQUEST_FAILED');
			}
			const empty =
				response.status === 204 || response.status === 205 || options?.method?.toUpperCase() === 'HEAD';
			const body: unknown = empty || response.body === null ? undefined : await response.json();
			signal.throwIfAborted();
			const parsed = schema.parse(body);
			signal.throwIfAborted();
			return parsed;
		} catch (cause) {
			signal.throwIfAborted();
			throw cause;
		}
	};
}
