import { afterEach, expect, it, vi } from 'vitest';
import { z } from 'zod';
import { PluginScope } from '../../../frontend/plugin/services/plugin-api.js';
import { PluginWsClient } from '../../../frontend/plugin/services/plugin-ws-client-api.js';
import { PluginHttpClient } from '../../../frontend/plugin/services/plugin-http-client-api.js';
import { Tasks, type TaskEvent } from '../../../frontend/system/task/task-api.js';
import type { UseWebSocketOptions } from '@vueuse/core';

const mock = vi.hoisted(() => ({
	options: undefined as UseWebSocketOptions | undefined,
	ws: { value: undefined as WebSocket | undefined },
	close: vi.fn(),
	send: vi.fn(() => true),
}));
vi.mock('@vueuse/core', () => ({
	useWebSocket(_url: string, options: UseWebSocketOptions) {
		mock.options = options;
		return {
			ws: mock.ws,
			close: mock.close,
			send: mock.send,
			data: { value: null },
			status: { value: 'OPEN' },

			open() {},
		};
	},
}));
afterEach(() => vi.unstubAllGlobals());

it('ignores socket events after explicit close and from a replaced socket', async () => {
	const scope = new PluginScope(() => {});
	const onError = vi.fn(),
		onDisconnected = vi.fn(),
		onMessage = vi.fn();
	try {
		const first = {} as WebSocket;
		const next = {} as WebSocket;
		mock.ws.value = first;
		const { connect } = new PluginWsClient('@test/fixture', scope.signal, { report: vi.fn() });
		const stream = connect('echo', { onError, onDisconnected, onMessage });
		const { close, send } = stream;
		expect(Object.isFrozen(stream)).toBe(true);
		mock.ws.value = next;
		mock.options!.onError!(first, new Event('error'));
		mock.options!.onDisconnected!(first, new CloseEvent('close'));
		mock.options!.onMessage!(next, new MessageEvent('message', { data: 'current' }));
		expect(onMessage).toHaveBeenCalledOnce();
		expect(onError).not.toHaveBeenCalled();
		expect(onDisconnected).not.toHaveBeenCalled();
		close();
		mock.options!.onError!(next, new Event('error'));
		mock.options!.onDisconnected!(next, new CloseEvent('close'));
		mock.options!.onMessage!(next, new MessageEvent('message', { data: 'late' }));
		expect(onMessage).toHaveBeenCalledOnce();
		expect(onError).not.toHaveBeenCalled();
		expect(onDisconnected).not.toHaveBeenCalled();
		expect(send('late')).toBe(false);
	} finally {
		await scope.close();
	}
});

it('contains a plugin disconnect callback failure before the transport schedules a retry', async () => {
	const scope = new PluginScope(() => {});
	const report = vi.fn();
	const socket = {} as WebSocket;
	mock.ws.value = socket;
	try {
		const { connect } = new PluginWsClient('@test/fixture', scope.signal, { report });
		connect('echo', {
			autoReconnect: true,

			onDisconnected() {
				throw new Error('fixture disconnect failure');
			},
		});
		expect(() => mock.options!.onDisconnected!(socket, new CloseEvent('close'))).not.toThrow();
		expect(report).toHaveBeenCalledExactlyOnceWith(
			expect.objectContaining({ pluginId: '@test/fixture', code: 'PLUGIN_WS_DISCONNECT_CALLBACK_FAILED' }),
		);
	} finally {
		await scope.close();
	}
});

it('contains a rejection from an asynchronous WebSocket disconnect callback', async () => {
	const scope = new PluginScope(() => {});
	const report = vi.fn();
	const socket = {} as WebSocket;
	mock.ws.value = socket;
	const result = Promise.withResolvers<void>();
	void result.promise.catch(() => undefined);
	try {
		new PluginWsClient('@test/fixture', scope.signal, { report }).connect('echo', {
			autoReconnect: true,

			onDisconnected: () => result.promise,
		});
		const disconnected = mock.options!.onDisconnected!(socket, new CloseEvent('close'));
		result.reject(new Error('disconnect cleanup failed'));
		await disconnected;
		expect(report).toHaveBeenCalledExactlyOnceWith(
			expect.objectContaining({ pluginId: '@test/fixture', code: 'PLUGIN_WS_DISCONNECT_CALLBACK_FAILED' }),
		);
	} finally {
		await scope.close();
	}
});

it('isolates failures from connection, message and error callbacks without closing the socket', async () => {
	const scope = new PluginScope(() => {});
	const report = vi.fn();
	const socket = {} as WebSocket;
	mock.ws.value = socket;
	const rejected = Promise.withResolvers<void>();
	void rejected.promise.catch(() => undefined);
	const onMessage = vi.fn().mockReturnValueOnce(rejected.promise);
	try {
		const stream = new PluginWsClient('@test/fixture', scope.signal, { report }).connect('echo', {
			onConnected() {
				throw new Error('fixture connected failure');
			},

			onMessage,

			onError() {
				throw new Error('fixture transport callback failure');
			},
		});
		const transport = mock.options!;
		expect(() => transport.onConnected!(socket)).not.toThrow();
		expect(socket.binaryType).toBe('arraybuffer');
		transport.onMessage!(socket, new MessageEvent('message', { data: 'first' }));
		rejected.reject(new Error('fixture asynchronous callback failure'));
		await Promise.resolve();
		expect(() => transport.onError!(socket, new Event('error'))).not.toThrow();
		transport.onMessage!(socket, new MessageEvent('message', { data: 'next' }));
		expect(onMessage).toHaveBeenCalledTimes(2);
		expect(stream.send('still connected')).toBe(true);
		expect(report.mock.calls.map(([entry]) => entry.code)).toEqual([
			'PLUGIN_WS_CONNECT_CALLBACK_FAILED',
			'PLUGIN_WS_MESSAGE_CALLBACK_FAILED',
			'PLUGIN_WS_ERROR_CALLBACK_FAILED',
		]);
	} finally {
		await scope.close();
	}
});

it('cancels a late response body after the owning scope is disposed', async () => {
	const scope = new PluginScope(() => {});
	const entered = Promise.withResolvers<void>();
	const pending = Promise.withResolvers<Response>();
	const cancel = vi.fn();
	vi.stubGlobal(
		'fetch',
		vi.fn(() => {
			entered.resolve();
			return pending.promise;
		}),
	);
	const client = new PluginHttpClient('@test/fixture', scope.signal);
	const { request } = client;
	expect(Object.isFrozen(client)).toBe(true);
	const read = request('fixture');
	const rejected = expect(read).rejects.toMatchObject({ code: 'PLUGIN_CONTEXT_EXPIRED' });
	await entered.promise;
	await scope.close();
	pending.resolve(new Response(new ReadableStream({ cancel })));
	await rejected;
	expect(cancel).toHaveBeenCalledOnce();
});

it('returns the caller cancellation reason if JSON decoding fails after cancellation', async () => {
	const scope = new PluginScope(() => {});
	const request = new AbortController();
	const body = Promise.withResolvers<unknown>();
	const parsing = Promise.withResolvers<void>();
	const response = Response.json({});
	vi.spyOn(response, 'json').mockImplementation(() => {
		parsing.resolve();
		return body.promise;
	});
	vi.stubGlobal('fetch', vi.fn().mockResolvedValue(response));
	const { json } = new PluginHttpClient('@test/fixture', scope.signal);
	const read = json('fixture', z.unknown(), { signal: request.signal });
	const result = read.catch((cause: unknown) => cause);
	try {
		await Promise.race([parsing.promise, read]);
		const reason = new Error('fixture request cancelled');
		request.abort(reason);
		body.reject(new DOMException('The operation was aborted.', 'AbortError'));
		expect(await result).toBe(reason);
	} finally {
		await scope.close();
	}
});

it('插件在校验响应过程中取消请求时不再交付结果', async () => {
	const controller = new AbortController();
	const reason = new Error('cancelled during validation');
	vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json(1)));
	const client = new PluginHttpClient('@test/fixture', new AbortController().signal);
	const schema = z.number().transform((value) => {
		controller.abort(reason);
		return value;
	});
	await expect(client.json('fixture', schema, { signal: controller.signal })).rejects.toBe(reason);
});

it.each([
	{ status: 204, method: 'DELETE' },
	{ status: 205, method: 'POST' },
	{ status: 200, method: 'HEAD' },
])('passes an empty HTTP $status $method response to the SDK schema', async ({ status, method }) => {
	const response = new Response(null, { status });
	// Chromium exposes a readable stream even for responses that cannot have a body.
	Object.defineProperty(response, 'body', {
		value: new ReadableStream({ start: (controller) => controller.close() }),
	});
	const parse = vi.spyOn(response, 'json');
	vi.stubGlobal(
		'fetch',
		vi.fn(async () => response),
	);
	const client = new PluginHttpClient('@test/fixture', new AbortController().signal);
	await expect(client.json('reset', z.undefined(), { method })).resolves.toBeUndefined();
	expect(parse).not.toHaveBeenCalled();
});

it('does not start a task when its view close guard cannot be registered', async () => {
	const scope = new PluginScope(() => {});
	const view = {
		signal: new AbortController().signal,

		onBeforeClose() {
			throw new Error('fixture close guard failure');
		},
	};
	const work = vi.fn(() => 42);
	try {
		const { run } = new Tasks(scope.signal, vi.fn());
		await expect(run(work, { view })).rejects.toThrow('fixture close guard failure');
		expect(work).not.toHaveBeenCalled();
	} finally {
		await scope.close();
	}
});

it('returns the cancellation reason when in-flight task cleanup fails later', async () => {
	const scope = new PluginScope(() => {});
	const tasks = new Tasks(scope.signal, vi.fn());
	const entered = Promise.withResolvers<void>();
	const io = Promise.withResolvers<void>();
	const settled = Promise.withResolvers<TaskEvent>();
	const external = new AbortController();
	const reason = new DOMException('View cancelled the read', 'AbortError');
	try {
		tasks.on('settled', settled.resolve);
		const task = tasks.run(
			() => {
				entered.resolve();
				return io.promise;
			},
			{ signal: external.signal },
		);
		const cancelled = expect(task).rejects.toBe(reason);
		await entered.promise;
		external.abort(reason);
		io.reject(new Error('late I/O failure'));
		await cancelled;
		expect(await settled.promise).toMatchObject({ mode: 'run', outcome: 'cancelled' });
	} finally {
		await scope.close();
	}
});

it('reports cancellation separately from a failed background task and isolates listener errors', async () => {
	const scope = new PluginScope(() => {});
	const report = vi.fn();
	const tasks = new Tasks(scope.signal, report);
	const entered = Promise.withResolvers<AbortSignal>();
	const release = Promise.withResolvers<void>();
	const cancelled = Promise.withResolvers<TaskEvent>();
	const failed = Promise.withResolvers<TaskEvent>();
	const controller = new AbortController();
	const started = vi.fn();
	try {
		tasks.on('started', () => {
			throw new Error('fixture listener failed');
		});
		tasks.on('started', started);
		tasks.on('settled', (event) => {
			if (event.name === 'copy') cancelled.resolve(event);
			if (event.name === 'refresh') failed.resolve(event);
		});
		tasks.background(
			'copy',
			async (signal) => {
				entered.resolve(signal);
				await release.promise;
				throw new Error('late I/O failure');
			},
			{ signal: controller.signal },
		);
		const signal = await entered.promise;
		controller.abort();
		expect(signal.aborted).toBe(true);
		release.resolve();
		expect(await cancelled.promise).toMatchObject({ name: 'copy', outcome: 'cancelled', mode: 'background' });
		expect(report).not.toHaveBeenCalledWith('background');
		tasks.background('refresh', () => {
			throw new Error('read failed');
		});
		expect(await failed.promise).toMatchObject({ name: 'refresh', outcome: 'failed' });
		expect(started).toHaveBeenCalledTimes(2);
		expect(report).toHaveBeenCalledWith('listener');
		expect(report.mock.calls.filter(([failure]) => failure === 'background')).toHaveLength(1);
	} finally {
		release.resolve();
		await scope.close();
	}
});

it.each([false, true])('releases a finished socket after remote close (retry enabled: %s)', async (retry) => {
	const controller = new AbortController();
	const release = vi.spyOn(controller.signal, 'removeEventListener');
	const report = vi.fn();
	const onFailed = vi.fn();
	const onMessage = vi.fn();
	const socket = {} as WebSocket;
	mock.ws.value = socket;
	try {
		const stream = new PluginWsClient('@test/fixture', controller.signal, { report }).connect('echo', {
			autoReconnect: retry && { retries: 0, onFailed },
			onMessage,

			onDisconnected: async () => {
				throw new Error('fixture disconnect failure');
			},
		});
		mock.options!.onDisconnected!(socket, new CloseEvent('close'));
		const reconnect = mock.options!.autoReconnect;
		if (reconnect && typeof reconnect === 'object') {
			expect(release).not.toHaveBeenCalled();
			reconnect.onFailed!();
		}
		expect(release).toHaveBeenCalledOnce();
		expect(release).toHaveBeenCalledWith('abort', expect.any(Function));
		await Promise.resolve();
		expect(report).toHaveBeenCalledExactlyOnceWith(
			expect.objectContaining({ code: 'PLUGIN_WS_DISCONNECT_CALLBACK_FAILED' }),
		);
		expect(onFailed).toHaveBeenCalledTimes(retry ? 1 : 0);
		mock.options!.onMessage!(socket, new MessageEvent('message'));
		expect(onMessage).not.toHaveBeenCalled();
		expect(stream.send('late')).toBe(false);
	} finally {
		controller.abort();
	}
	expect(mock.close).not.toHaveBeenCalled();
});

it('retains socket cleanup when a native close rejects invalid arguments', async () => {
	const scope = new PluginScope(() => {});
	mock.ws.value = {} as WebSocket;
	mock.close.mockImplementationOnce(() => {
		throw new DOMException('Invalid code', 'InvalidAccessError');
	});
	try {
		const stream = new PluginWsClient('@test/fixture', scope.signal, { report: vi.fn() }).connect('echo');
		expect(() => stream.close(1006)).toThrow('Invalid code');
	} finally {
		await scope.close();
	}
	expect(mock.close).toHaveBeenCalledTimes(2);
	expect(mock.close).toHaveBeenLastCalledWith(undefined, undefined);
});

it('rejects a task cancelled between completion and delivery consistently with its settled event', async () => {
	const scope = new PluginScope(() => {});
	const tasks = new Tasks(scope.signal, vi.fn());
	const settled = Promise.withResolvers<TaskEvent>();
	const external = new AbortController();
	const reason = new Error('cancel delivery');
	try {
		tasks.on('settled', settled.resolve);
		tasks.on('started', () => queueMicrotask(() => external.abort(reason)));
		const task = tasks.run(() => 42, { signal: external.signal });
		await expect(task).rejects.toBe(reason);
		expect(await settled.promise).toMatchObject({ outcome: 'cancelled' });
	} finally {
		await scope.close();
	}
});

it('原始请求和 JSON 请求均以调用方的取消原因为准', async () => {
	const owner = new AbortController();
	const request = new AbortController();
	const http = new PluginHttpClient('@test/fixture', owner.signal);
	const response = Promise.withResolvers<Response>();
	vi.stubGlobal(
		'fetch',
		vi.fn(() => response.promise),
	);
	const reason = new Error('view closed');
	const read = http.request('preview', { signal: request.signal });
	request.abort(reason);
	response.reject(new TypeError('network disconnected'));
	await expect(read).rejects.toBe(reason);
});

it('插件 HTTP 和 WebSocket 共用归属路径，SDK 暴露同一 HTTP 错误类型', async () => {
	const { PluginHttpError } = await import('../../../sdk/browser/index.js');
	const owner = new AbortController();
	const http = new PluginHttpClient('@test/fixture', owner.signal);
	const ws = new PluginWsClient('@test/fixture', owner.signal, { report: vi.fn() });
	const endpoint = '/api/plugins/%40test%2Ffixture/preview?id=2';
	expect(http.url('/preview?id=2')).toBe(new URL(endpoint, location.origin).href);
	expect(ws.url('preview?id=2')).toBe(http.url('preview?id=2').replace(/^http/u, 'ws'));
	vi.stubGlobal(
		'fetch',
		vi.fn(async () => Response.json({ type: 'about:blank', status: 409, code: 'CONFLICT' }, { status: 409 })),
	);
	const failure = await http.json('preview', z.unknown()).catch((cause: unknown) => cause);
	expect(failure).toBeInstanceOf(PluginHttpError);
	expect(failure).toMatchObject({ code: 'CONFLICT', status: 409 });
});

it('HTTP 流直接返回未消费的正文，多个请求的取消相互隔离', async () => {
	const owner = new AbortController();
	const { stream } = new PluginHttpClient('@test/fixture', owner.signal);
	const one = new AbortController();
	const calls: RequestInit[] = [];
	const body = new ReadableStream<Uint8Array>();
	vi.stubGlobal(
		'fetch',
		vi.fn(async (_: string, options: RequestInit) => {
			calls.push(options);
			return new Response(new ReadableStream<Uint8Array>());
		}),
	);
	const [first, second] = await Promise.all([stream('a', { method: 'PUT', body, signal: one.signal }), stream('b')]);
	expect(calls[0]).toMatchObject({ duplex: 'half', credentials: 'same-origin', redirect: 'error' });
	expect(calls[0].body).toBe(body);
	expect(first.bodyUsed).toBe(false);
	expect(second.body?.locked).toBe(false);
	one.abort();
	expect(calls[0].signal?.aborted).toBe(true);
	expect(calls[1].signal?.aborted).toBe(false);
	owner.abort();
	expect(calls[1].signal?.aborted).toBe(true);
	await Promise.all([first.body?.cancel(), second.body?.cancel()]);
});

it('HTTP 流和 JSON 返回相同的插件错误', async () => {
	const http = new PluginHttpClient('@test/fixture', new AbortController().signal);
	vi.stubGlobal(
		'fetch',
		vi.fn(async () => Response.json({ type: 'about:blank', status: 409, code: 'CONFLICT' }, { status: 409 })),
	);
	await expect(http.stream('file')).rejects.toMatchObject({ status: 409, code: 'CONFLICT' });
});

function mockUploads() {
	const requests: Upload[] = [];
	class Upload {
		upload: { onprogress?: (event: ProgressEvent) => void } = {};
		responseURL = '';
		status = 0;
		response?: unknown;
		onloadstart?: () => void;
		onload?: () => void;
		onloadend?: () => void;
		onabort?: () => void;
		setRequestHeader = vi.fn();
		abort = vi.fn(() => {
			this.onabort?.();
			this.onloadend?.();
		});

		open(_method: string, path: string) {
			this.responseURL = path;
		}

		send() {
			requests.push(this);
			this.onloadstart?.();
		}

		finish(status: number, response?: unknown) {
			this.status = status;
			this.response = response;
			this.onload?.();
			this.onloadend?.();
		}
	}
	vi.stubGlobal('XMLHttpRequest', Upload);
	return requests;
}

it('上传只在队列调度后报告浏览器进度，收到响应前不释放名额', async () => {
	const requests = mockUploads();
	const queue = new PluginHttpClient('@test/fixture', new AbortController().signal).queue({ concurrency: 1 });
	const onProgress = vi.fn();
	const first = queue.upload('one', { method: 'PUT', body: new Blob(['abc']), onProgress });
	const second = queue.upload('two', { method: 'POST' });
	expect(onProgress).toHaveBeenCalledWith(0, 3);
	const xhr = requests[0];
	expect(xhr.responseURL).toBe(location.origin + '/api/plugins/%40test%2Ffixture/one');
	xhr.upload.onprogress?.(new ProgressEvent('progress', { loaded: 3, total: 3, lengthComputable: true }));
	expect(onProgress).toHaveBeenLastCalledWith(3, 3);
	expect(requests).toHaveLength(1);
	xhr.finish(204);
	expect(await first).toBe(204);
	requests[1].finish(409, { type: 'about:blank', status: 409, code: 'CONFLICT' });
	await expect(second).rejects.toMatchObject({ status: 409, code: 'CONFLICT' });
});

it('上传队列保留代理状态码，取消排队请求和运行中请求', async () => {
	const requests = mockUploads();
	const owner = new AbortController();
	const queue = new PluginHttpClient('@test/fixture', owner.signal).queue({ concurrency: 1 });
	const first = queue.upload('one', { method: 'POST' });
	const canceled = new AbortController();
	const pending = queue.upload('two', { method: 'PUT', signal: canceled.signal });
	canceled.abort();
	requests[0].finish(413);
	await expect(first).rejects.toMatchObject({ status: 413, code: 'PLUGIN_HTTP_REQUEST_FAILED' });
	await expect(pending).rejects.toMatchObject({ name: 'AbortError' });
	const last = queue.upload('three', { method: 'PUT' });
	owner.abort();
	await expect(last).rejects.toMatchObject({ name: 'AbortError' });
	expect(requests).toHaveLength(2);
	expect(requests[0].abort).not.toHaveBeenCalled();
	expect(requests[1].abort).toHaveBeenCalledOnce();
});

it.each([
	['POST', 204],
	['PUT', 205],
	['HEAD', 200],
] as const)('HTTP 队列直接交付无正文响应并释放名额 %s %i', async (method, status) => {
	const http = new PluginHttpClient('@test/fixture', new AbortController().signal);
	const queue = http.queue({ concurrency: 1 });
	const empty = new Response(null, { status });
	// Chromium exposes a stream for an empty network response, unlike new Response(null).
	Object.defineProperty(empty, 'body', { value: new ReadableStream() });
	vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(empty).mockResolvedValueOnce(new Response('next')));
	const first = queue.stream('upload', { method });
	const next = queue.stream('next');
	expect(await first).toBe(empty);
	expect(await (await next).text()).toBe('next');
});

it('HTTP 队列在响应消费或取消后释放名额，等待中的请求可单独取消', async () => {
	const owner = new AbortController();
	const http = new PluginHttpClient('@test/fixture', owner.signal);
	expect(() => http.queue({ concurrency: 0 })).toThrow();
	const queue = http.queue({ concurrency: 1 });
	const fetcher = vi.fn(async () => new Response('bytes', { status: 206, headers: { 'x-test': 'yes' } }));
	vi.stubGlobal('fetch', fetcher);
	const first = await queue.stream('one');
	expect(first.status).toBe(206);
	expect(first.headers.get('x-test')).toBe('yes');
	const stop = new AbortController();
	const pending = queue.stream('skip', { signal: stop.signal });
	const next = queue.stream('two');
	stop.abort();
	await expect(pending).rejects.toMatchObject({ name: 'AbortError' });
	expect(fetcher).toHaveBeenCalledTimes(1);
	await first.body?.cancel();
	expect(await (await next).text()).toBe('bytes');
	const last = await queue.stream('three');
	owner.abort();
	await expect(last.text()).rejects.toMatchObject({ name: 'AbortError' });
	await expect(queue.stream('four')).rejects.toMatchObject({ name: 'AbortError' });
	expect(fetcher).toHaveBeenCalledTimes(3);
});
