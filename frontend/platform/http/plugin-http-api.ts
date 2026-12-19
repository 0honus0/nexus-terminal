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
		response = await fetch(url, { ...options, credentials: 'same-origin', redirect: 'error', signal });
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

export async function requestPluginJson<Schema extends z.ZodType>(
	url: string,
	owner: AbortSignal,
	schema: Schema,
	options?: RequestInit,
): Promise<z.output<Schema>> {
	const signal = requestSignal(owner, options);
	const response = await send(url, signal, options);
	try {
		if (!response.ok) {
			const problem = HttpProblemSchema.safeParse(await response.json().catch(() => undefined));
			throw new PluginHttpError(response.status, problem.data?.code ?? 'PLUGIN_HTTP_REQUEST_FAILED');
		}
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
