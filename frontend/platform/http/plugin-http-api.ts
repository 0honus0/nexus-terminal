import PQueue from 'p-queue';
import type { z } from 'zod';
import { HttpProblemSchema } from './http-problem-http-types.js';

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

async function send(url: string, signal: AbortSignal, options?: RequestInit): Promise<Response> {
	signal.throwIfAborted();
	let response: Response;
	try {
		const duplex = options?.body instanceof ReadableStream ? { duplex: 'half' } : {};
		response = await fetch(url, { ...options, ...duplex, credentials: 'same-origin', redirect: 'error', signal });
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

export function requestPlugin(url: string, owner: AbortSignal, options?: RequestInit): Promise<Response> {
	return send(url, requestSignal(owner, options), options);
}

async function checked(url: string, signal: AbortSignal, options?: RequestInit): Promise<Response> {
	const response = await send(url, signal, options);
	if (response.ok) return response;
	const problem = HttpProblemSchema.safeParse(await response.json().catch(() => undefined));
	signal.throwIfAborted();
	throw new PluginHttpError(response.status, problem.data?.code ?? 'PLUGIN_HTTP_REQUEST_FAILED');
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
	try {
		const empty = response.status === 204 || response.status === 205 || options?.method?.toUpperCase() === 'HEAD';
		const body: unknown = empty || response.body === null ? undefined : await response.json();
		signal.throwIfAborted();
		const parsed = schema.parse(body);
		signal.throwIfAborted();
		return parsed;
	} catch (cause) {
		signal.throwIfAborted();
		throw cause;
	}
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

	readonly stream = (path: string, options?: RequestInit): Promise<Response> => {
		const signal = requestSignal(this.#owner, options);
		return new Promise<Response>((resolve, reject) => {
			void this.#queue
				.add(
					async () => {
						const response = await checked(this.#url(path), signal, options);
						if (!response.body) {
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
