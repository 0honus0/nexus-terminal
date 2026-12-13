import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { PluginWsClient } from '../../../frontend/platform/ws/ws-plugin-client-api.js';

// Exercise VueUse's reconnect scheduler, replacing only the browser transport.
class Socket {
	readonly close = vi.fn();
	onclose!: (event: CloseEvent) => void;

	constructor() {
		sockets.push(this);
	}
}

const sockets: Socket[] = [];

beforeEach(() => {
	sockets.length = 0;
	vi.useFakeTimers();
	vi.stubGlobal('WebSocket', Socket);
});

afterEach(() => {
	vi.useRealTimers();
	vi.unstubAllGlobals();
});

it.each(['retries', 'delay'] as const)('releases a disconnected socket if the plugin throws in %s', (key) => {
	const release = vi.fn();
	const controller = new AbortController();
	const report = vi.fn();
	const onFailed = vi.fn();
	const scope = {
		signal: controller.signal,

		onDispose: () => release,
	};
	const client = new PluginWsClient('@test/fixture', scope, { report });
	const stream = client.connect('echo', {
		autoReconnect: {
			[key]() {
				throw new Error('fixture reconnect callback failed');
			},

			onFailed,
		},
	});
	expect(() => sockets[0]!.onclose(new CloseEvent('close'))).not.toThrow();
	vi.runAllTimers();
	expect(report).toHaveBeenCalledExactlyOnceWith(
		expect.objectContaining({ code: 'PLUGIN_WS_DISCONNECT_CALLBACK_FAILED' }),
	);
	expect(onFailed).toHaveBeenCalledOnce();
	expect(release).toHaveBeenCalledOnce();
	expect(sockets).toHaveLength(1);
	expect(stream.send('late')).toBe(false);
	controller.abort();
	expect(release).toHaveBeenCalledOnce();
});

it('preserves VueUse retry counts, delay and exhaustion with callback policies', () => {
	const release = vi.fn();
	const scope = {
		signal: new AbortController().signal,

		onDispose: () => release,
	};
	const report = vi.fn();
	const retries = vi.fn((attempt: number) => attempt < 1);
	const delay = vi.fn((attempt: number) => attempt * 200);
	const onFailed = vi.fn();
	new PluginWsClient('@test/fixture', scope, { report }).connect('echo', {
		autoReconnect: { retries, delay, onFailed },
	});
	sockets[0]!.onclose(new CloseEvent('close'));
	vi.advanceTimersByTime(199);
	expect(sockets).toHaveLength(1);
	expect(release).not.toHaveBeenCalled();
	vi.advanceTimersByTime(1);
	expect(sockets).toHaveLength(2);
	sockets[1]!.onclose(new CloseEvent('close'));
	expect(retries.mock.calls).toEqual([[0], [1]]);
	expect(delay.mock.calls).toEqual([[1]]);
	expect(onFailed).toHaveBeenCalledOnce();
	expect(release).toHaveBeenCalledOnce();
	expect(report).not.toHaveBeenCalled();
});

it('does not retain a long retry timer if the delay callback cancels its own connection', () => {
	const release = vi.fn();
	const controller = new AbortController();
	const scope = {
		signal: controller.signal,

		onDispose: () => release,
	};
	const onFailed = vi.fn();
	const report = vi.fn();
	new PluginWsClient('@test/fixture', scope, { report }).connect('echo', {
		autoReconnect: {
			delay() {
				controller.abort();
				return 60_000;
			},

			onFailed,
		},
	});
	sockets[0]!.onclose(new CloseEvent('close'));
	vi.advanceTimersByTime(0);
	expect(vi.getTimerCount()).toBe(0);
	expect(sockets).toHaveLength(1);
	expect(release).toHaveBeenCalledOnce();
	expect(onFailed).not.toHaveBeenCalled();
	expect(report).not.toHaveBeenCalled();
});
