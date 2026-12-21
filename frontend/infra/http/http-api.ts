import type { z } from 'zod';
import { HttpProblemSchema } from './http-problem-http-types.js';

export async function request(url: string, options: RequestInit = {}): Promise<Response> {
	const { signal } = options;
	signal?.throwIfAborted();
	let response: Response;
	try {
		const duplex = options.body instanceof ReadableStream ? { duplex: 'half' } : {};
		response = await fetch(url, { ...options, ...duplex });
	} catch (cause) {
		signal?.throwIfAborted();
		throw cause;
	}
	if (signal?.aborted) {
		// A response that arrives after cancellation must not retain an unread body.
		void response.body?.cancel().catch(() => undefined);
		signal?.throwIfAborted();
	}
	return response;
}

export async function problemCode(response: Response, fallback: string): Promise<string> {
	return HttpProblemSchema.safeParse(await response.json().catch(() => undefined)).data?.code ?? fallback;
}

// Browsers may expose an empty ReadableStream even when HTTP forbids a body.
// Such a stream cannot be passed to the Response constructor.
export function isBodylessResponse(response: Response, method?: string): boolean {
	return response.status === 204 || response.status === 205 || method?.toUpperCase() === 'HEAD';
}

export async function readJson<Schema extends z.ZodType>(
	response: Response,
	signal: AbortSignal,
	schema: Schema,
	method?: string,
): Promise<z.output<Schema>> {
	try {
		const body: unknown =
			isBodylessResponse(response, method) || response.body === null ? undefined : await response.json();
		signal.throwIfAborted();
		const parsed = schema.parse(body);
		signal.throwIfAborted();
		return parsed;
	} catch (cause) {
		signal.throwIfAborted();
		throw cause;
	}
}
