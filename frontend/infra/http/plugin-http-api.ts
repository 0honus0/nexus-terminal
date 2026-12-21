import { HttpProblemSchema } from './http-problem-http-types.js';
import type { PluginUploadOptions } from './upload-http-types.js';
import PQueue from 'p-queue';
import type { z } from 'zod';
import { isBodylessResponse, request, problemCode, readJson } from './http-api.js';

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

function requestSignal(owner: AbortSignal, options?: RequestInit): AbortSignal {
	return options?.signal ? AbortSignal.any([owner, options.signal]) : owner;
}

function send(url: string, signal: AbortSignal, options?: RequestInit) {
	return request(url, { ...options, credentials: 'same-origin', redirect: 'error', signal });
}

export function requestPlugin(url: string, owner: AbortSignal, options?: RequestInit): Promise<Response> {
	return send(url, requestSignal(owner, options), options);
}

async function checked(url: string, signal: AbortSignal, options?: RequestInit): Promise<Response> {
	const response = await send(url, signal, options);
	if (response.ok) return response;
	const code = await problemCode(response, 'PLUGIN_HTTP_REQUEST_FAILED');
	signal.throwIfAborted();
	throw new PluginHttpError(response.status, code);
}

export function requestPluginStream(url: string, owner: AbortSignal, options?: RequestInit): Promise<Response> {
	return checked(url, requestSignal(owner, options), options);
}

export async function requestPluginJson<Schema extends z.ZodType>(
	url: string,
	owner: AbortSignal,
	schema: Schema,
	options?: RequestInit,
): Promise<z.output<Schema>> {
	const signal = requestSignal(owner, options);
	const response = await checked(url, signal, options);
	return readJson(response, signal, schema, options?.method);
}

// Fetch has no upload progress event. Keep response streaming on Fetch and
// use XHR only for same-origin uploads expecting a status acknowledgement.
function upload(url: string, signal: AbortSignal, options: PluginUploadOptions): Promise<number> {
	return new Promise<number>((resolve, reject) => {
		signal.throwIfAborted();
		const xhr = new XMLHttpRequest();
		xhr.open(options.method, url);
		xhr.responseType = 'json';
		new Headers(options.headers).forEach((value, key) => xhr.setRequestHeader(key, value));

		const abort = () => {
			reject(signal.reason);
			xhr.abort();
		};

		const report = (loaded: number, total?: number) => {
			if (signal.aborted) return;
			try {
				options.onProgress?.(loaded, total);
			} catch (cause) {
				reject(cause);
				xhr.abort();
			}
		};

		xhr.onloadstart = () => report(0, options.body instanceof Blob ? options.body.size : undefined);
		xhr.upload.onprogress = (event) => report(event.loaded, event.lengthComputable ? event.total : undefined);
		xhr.onerror = xhr.ontimeout = () => reject(new TypeError('HTTP_UPLOAD_FAILED'));
		xhr.onabort = () => reject(signal.reason ?? new DOMException('Aborted', 'AbortError'));
		xhr.onload = () => {
			if (xhr.responseURL !== url) {
				reject(new TypeError('HTTP_UPLOAD_REDIRECT'));
			} else if (xhr.status >= 200 && xhr.status < 300) {
				resolve(xhr.status);
			} else {
				const code = HttpProblemSchema.safeParse(xhr.response).data?.code ?? 'PLUGIN_HTTP_REQUEST_FAILED';
				reject(new PluginHttpError(xhr.status, code));
			}
		};
		signal.addEventListener('abort', abort, { once: true });
		xhr.onloadend = () => signal.removeEventListener('abort', abort);
		try {
			xhr.send(options.body);
		} catch (cause) {
			signal.removeEventListener('abort', abort);
			reject(cause);
		}
	});
}

/** A request keeps its slot until the consumer drains or cancels the body. */
export class PluginStreamQueue {
	readonly #queue: PQueue;
	readonly #owner: AbortSignal;
	readonly #url: (path: string) => string;

	constructor(owner: AbortSignal, concurrency: number, url: (path: string) => string) {
		if (!Number.isSafeInteger(concurrency) || concurrency < 1) throw new RangeError('HTTP_QUEUE_CONCURRENCY');
		this.#queue = new PQueue({ concurrency });
		this.#owner = owner;
		this.#url = url;
		Object.freeze(this);
	}

	readonly upload = (path: string, options: PluginUploadOptions): Promise<number> => {
		const signal = requestSignal(this.#owner, options);
		return this.#queue.add(() => upload(this.#url(path), signal, options), { signal });
	};

	readonly stream = (path: string, options?: RequestInit): Promise<Response> => {
		const signal = requestSignal(this.#owner, options);
		return new Promise<Response>((resolve, reject) => {
			void this.#queue
				.add(
					async () => {
						const response = await checked(this.#url(path), signal, options);
						if (!response.body || isBodylessResponse(response, options?.method)) {
							resolve(response);
							return;
						}
						const { readable, writable } = new TransformStream<Uint8Array, Uint8Array>();
						resolve(new Response(readable, response));
						await response.body.pipeTo(writable, { signal });
					},
					{ signal },
				)
				.catch(reject);
		});
	};
}
