import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { z } from 'zod';
import { MarketplaceFrontendSource } from '../../../src/marketplace/browser/marketplace-frontend-api.js';
import { MarketplaceFrontendsTopic } from '../../../src/marketplace/marketplace-types.js';
import type { BrowserPluginTarget } from '../../../src/plugin/plugin-api.browser.js';
import { PluginRuntimeStateTopic } from '../../../src/plugin/plugin-state-types.js';
import { PluginScope } from '../../../src/plugin/plugin-api.js';
import { StateClient } from '../../../src/state/browser/state-api.js';
import { PluginStateClient } from '../../../src/state/browser/state-plugin-client-api.js';

class TestSocket {
	readonly send = vi.fn<(data: string) => void>();
	readonly close = vi.fn();
	onopen!: () => void;
	onclose!: (event: CloseEvent) => void;
	onmessage!: (event: MessageEvent) => void;

	constructor() {
		sockets.push(this);
	}
}

const sockets: TestSocket[] = [];
const topic = { name: 'fixture' };
const instanceId = 'c5f90d25-9415-4ff0-ac54-a8449500dc8b';

function open(client: StateClient): TestSocket {
	client.open();
	const socket = sockets.at(-1)!;
	socket.onopen();
	return socket;
}

function frame(data: object): void {
	sockets.at(-1)!.onmessage(new MessageEvent('message', { data: JSON.stringify({ topic, instanceId, ...data }) }));
}

const snapshot = (state: unknown, revision = 0) => frame({ type: 'snapshot', state, revision });

beforeEach(() => {
	sockets.length = 0;
	vi.stubGlobal('WebSocket', TestSocket);
});

afterEach(() => {
	vi.useRealTimers();
	vi.unstubAllGlobals();
});

it('isolates the patch baseline from observer mutations', () => {
	const client = new StateClient({
		log: { report() {} },

		onSessionExpired() {},
	});
	try {
		const observed: unknown[] = [];
		client.subscribe(topic, z.unknown(), {
			updated(value) {
				observed.push(structuredClone(value));
				(value as { untouched: number }).untouched = 999;
			},

			unconfirmed() {},
		});
		open(client);
		snapshot({ untouched: 1, changed: 0 });
		frame({
			type: 'patch',
			baseRevision: 0,
			revision: 1,
			changes: [{ op: 'replace', path: '/changed', value: 1 }],
		});
		expect(observed).toEqual([
			{ untouched: 1, changed: 0 },
			{ untouched: 1, changed: 1 },
		]);
	} finally {
		client.close();
	}
});

it('does not send a resync or delayed retry after the observer unsubscribes', () => {
	vi.useFakeTimers();
	const client = new StateClient({
		log: { report() {} },

		onSessionExpired() {},
	});
	try {
		let calls = 0;
		const release = client.subscribe(topic, z.number(), {
			updated() {},

			unconfirmed() {
				if (++calls === 2) release();
			},
		});
		const socket = open(client);
		snapshot('invalid');
		snapshot('still invalid');
		const count = socket.send.mock.calls.length;
		vi.advanceTimersByTime(1000);
		expect(socket.send).toHaveBeenCalledTimes(count);
	} finally {
		client.close();
	}
});

it('resubscribes all topics after a disconnect even if one observer throws', () => {
	vi.useFakeTimers();
	const report = vi.fn();
	const client = new StateClient({ log: { report }, onSessionExpired: vi.fn() });
	const other = { name: 'other' };
	const updated = vi.fn();
	const unconfirmed = vi.fn();
	try {
		client.subscribe(topic, z.number(), {
			updated() {},

			unconfirmed() {
				throw new Error('fixture unconfirmed failure');
			},
		});
		client.subscribe(other, z.number(), { updated, unconfirmed });
		const first = open(client);
		frame({ topic: other, type: 'snapshot', state: 1, revision: 0 });

		first.onclose(new CloseEvent('close', { code: 1006 }));
		expect(unconfirmed).toHaveBeenCalledWith('disconnected');
		expect(report).toHaveBeenCalledWith(expect.objectContaining({ code: 'STATE_OBSERVER_FAILED' }));
		vi.advanceTimersByTime(1000);
		expect(sockets).toHaveLength(2);
		const second = sockets[1]!;
		second.onopen();
		expect(second.send.mock.calls.map(([data]) => JSON.parse(data))).toEqual([
			{ type: 'subscribe', topic },
			{ type: 'subscribe', topic: other },
		]);
		frame({ topic: other, type: 'snapshot', state: 2, revision: 0 });
		expect(updated.mock.calls).toEqual([[1], [2]]);
	} finally {
		client.close();
	}
});

it('restores the live subscription when a topic reappears during resync', () => {
	vi.useFakeTimers();
	const client = new StateClient({ log: { report: vi.fn() }, onSessionExpired: vi.fn() });
	const updated = vi.fn();
	const unconfirmed = vi.fn();
	try {
		client.subscribe(topic, z.number(), { updated, unconfirmed });
		const socket = open(client);
		snapshot(1);
		frame({ type: 'unavailable', code: 'STATE_TOPIC_UNAVAILABLE' });
		socket.onmessage(new MessageEvent('message', { data: '{invalid' }));

		// Only subscribe also restores the server-side membership for future patches.
		const command = JSON.parse(socket.send.mock.lastCall![0]);
		frame({ type: 'snapshot', instanceId: 'fe43f60d-8795-4bb7-b8f9-ec67d6d2a19e', state: 2, revision: 0 });
		vi.advanceTimersByTime(1000);
		expect(socket.send).toHaveBeenCalledTimes(2);
		expect(command).toEqual({ type: 'subscribe', topic });
		frame({
			type: 'patch',
			instanceId: 'fe43f60d-8795-4bb7-b8f9-ec67d6d2a19e',
			baseRevision: 0,
			revision: 1,
			changes: [{ op: 'replace', path: '', value: 3 }],
		});
		expect(updated.mock.calls).toEqual([[1], [2], [3]]);
	} finally {
		client.close();
	}
});

it('still subscribes if an in-flight resync returns a snapshot after the topic was revoked', () => {
	vi.useFakeTimers();
	const client = new StateClient({ log: { report: vi.fn() }, onSessionExpired: vi.fn() });
	try {
		client.subscribe(topic, z.number(), { updated: vi.fn(), unconfirmed: vi.fn() });
		const socket = open(client);
		snapshot(1);
		frame({ type: 'patch', baseRevision: 1, revision: 2, changes: [] });
		frame({ type: 'unavailable', code: 'STATE_TOPIC_UNAVAILABLE' });
		frame({ type: 'snapshot', instanceId: 'fe43f60d-8795-4bb7-b8f9-ec67d6d2a19e', state: 2, revision: 0 });
		vi.advanceTimersByTime(1000);
		expect(socket.send.mock.calls.map(([data]) => JSON.parse(data))).toEqual([
			{ type: 'subscribe', topic },
			{ type: 'resync', topic },
			{ type: 'subscribe', topic },
		]);
	} finally {
		client.close();
	}
});

it('does not invalidate a new subscription created by a disconnect observer', () => {
	const client = new StateClient({ log: { report: vi.fn() }, onSessionExpired: vi.fn() });
	const replacement = { updated: vi.fn(), unconfirmed: vi.fn() };
	try {
		const release = client.subscribe(topic, z.number(), {
			updated() {},

			unconfirmed() {
				release();
				client.subscribe(topic, z.number(), replacement);
			},
		});
		open(client).onclose(new CloseEvent('close', { code: 1006 }));
		expect(replacement.unconfirmed).not.toHaveBeenCalled();
	} finally {
		client.close();
	}
});

it('keeps the valid patch baseline when the update observer throws', () => {
	const report = vi.fn();
	const client = new StateClient({ log: { report }, onSessionExpired: vi.fn() });
	const updated = vi.fn().mockImplementationOnce(() => {
		throw new Error('fixture update failure');
	});
	const unconfirmed = vi.fn();
	try {
		client.subscribe(topic, z.number(), { updated, unconfirmed });
		const socket = open(client);
		snapshot(1);
		frame({ type: 'patch', baseRevision: 0, revision: 1, changes: [{ op: 'replace', path: '', value: 2 }] });
		expect(updated.mock.calls).toEqual([[1], [2]]);
		expect(unconfirmed).not.toHaveBeenCalled();
		expect(socket.send).toHaveBeenCalledTimes(1);
		expect(report).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ code: 'STATE_OBSERVER_FAILED' }));
	} finally {
		client.close();
	}
});

it('reports asynchronous host and plugin observers independently while continuing to deliver updates', async () => {
	const report = vi.fn();
	const client = new StateClient({ log: { report }, onSessionExpired: vi.fn() });
	const scope = new PluginScope(() => {});
	const failed = Promise.withResolvers<void>();
	void failed.promise.catch(() => undefined);
	const updated = vi.fn();
	const pluginId = '@test/fixture';
	const pluginTopic = { pluginId, name: 'fixture' };
	try {
		client.subscribe(topic, z.number(), {
			updated: () => failed.promise,

			unconfirmed() {},
		});
		const plugin = new PluginStateClient(pluginId, scope, () => client, { report });
		plugin.subscribe('fixture', z.number(), { updated: () => failed.promise });
		plugin.subscribe('fixture', z.number(), { updated });
		open(client);
		snapshot(1);
		frame({ topic: pluginTopic, type: 'snapshot', state: 2, revision: 0 });
		failed.reject(new Error('fixture async observer failure'));
		await Promise.resolve();
		expect(report.mock.calls.map(([entry]) => entry.code)).toEqual([
			'STATE_OBSERVER_FAILED',
			'PLUGIN_STATE_OBSERVER_FAILED',
		]);
		frame({
			topic: pluginTopic,
			type: 'patch',
			baseRevision: 0,
			revision: 1,
			changes: [{ op: 'replace', path: '', value: 3 }],
		});
		expect(updated.mock.calls).toEqual([[2], [3]]);
		await Promise.resolve();
	} finally {
		await scope.close();
		client.close();
	}
});

it('keeps plugin dependencies ready during state recovery and applies a confirmed backend stop', async () => {
	vi.useFakeTimers();
	const client = new StateClient({ log: { report: vi.fn() }, onSessionExpired: vi.fn() });
	const replacement = new StateClient({ log: { report: vi.fn() }, onSessionExpired: vi.fn() });
	const sync = vi.fn<(targets: readonly BrowserPluginTarget[]) => Promise<void>>().mockResolvedValue(undefined);
	const source = new MarketplaceFrontendSource({ log: { report: vi.fn() }, sync, loadEntry: vi.fn() });
	const pluginId = '@test/provider';
	const version = '1.0.0';
	const installed = [{ pluginId, version, dependsOn: {}, entryURL: null, hasBackend: true }];
	const ready = { pluginId, version, runtime: 'running', readiness: { state: 'ready' }, issues: [] };
	const stopped = { ...ready, runtime: 'stopped', readiness: { state: 'pending' } };

	function publishFrontends(revision = 0): void {
		frame({ topic: MarketplaceFrontendsTopic, type: 'snapshot', state: installed, revision });
	}

	try {
		source.connect(client, vi.fn());
		const first = open(client);
		publishFrontends();
		frame({ topic: PluginRuntimeStateTopic, type: 'snapshot', state: [ready], revision: 0 });
		expect(sync.mock.lastCall?.[0][0]?.backend).toEqual(ready);

		frame({ topic: MarketplaceFrontendsTopic, type: 'patch', baseRevision: 1, revision: 2, changes: [] });
		expect(first.send).toHaveBeenLastCalledWith(
			JSON.stringify({ type: 'resync', topic: MarketplaceFrontendsTopic }),
		);
		expect(sync.mock.lastCall?.[0][0]?.backend).toEqual(ready);
		publishFrontends(2);
		expect(sync.mock.lastCall?.[0][0]?.backend).toEqual(ready);

		first.onclose(new CloseEvent('close', { code: 1006 }));
		expect(sync.mock.lastCall?.[0][0]?.backend).toEqual(ready);
		vi.advanceTimersByTime(1000);
		sockets[1]!.onopen();
		publishFrontends();
		expect(sync.mock.lastCall?.[0][0]?.backend).toEqual(ready);

		client.close();
		source.connect(replacement, vi.fn());
		open(replacement);
		publishFrontends();
		expect(sync.mock.lastCall?.[0][0]?.backend).toEqual(ready);
		frame({ topic: PluginRuntimeStateTopic, type: 'snapshot', state: [stopped], revision: 1 });
		expect(sync.mock.lastCall?.[0][0]?.backend).toEqual(stopped);

		replacement.close();
		await source.reset();
		expect(sync).toHaveBeenLastCalledWith([]);
		expect(source.runtime).toBeUndefined();
	} finally {
		client.close();
		replacement.close();
	}
});
