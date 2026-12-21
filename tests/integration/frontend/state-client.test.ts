import { register as registerMarketplace } from '../../../frontend/app/marketplace/module-api.js';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { nextTick, shallowRef } from 'vue';
import { z } from 'zod';
import { PluginFrontendSource } from '../../../frontend/plugin/registry/plugin-source-api.js';
import { PluginFrontendsTopic } from '../../../frontend/plugin/registry/registry-types.js';
import { AppLifecycle } from '../../../frontend/infra/lifecycle/page-lifecycle-api.js';
import { LogApi } from '../../../frontend/system/log/log-api.js';
import { WindowLauncher } from '../../../frontend/desktop/window/window-launcher-api.js';
import { PluginRuntime, type BrowserPluginTarget } from '../../../frontend/plugin/runtime/plugin-browser-api.js';
import { PluginRuntimeStateTopic } from '../../../frontend/plugin/services/plugin-state-types.js';
import { PluginScope } from '../../../frontend/plugin/services/plugin-api.js';
import { StateClient } from '../../../frontend/system/state/state-api.js';
import { PluginStateClient } from '../../../frontend/plugin/services/plugin-state-client-api.js';

class TestSocket {
	readonly send = vi.fn<(data: string) => void>();
	readonly close = vi.fn();
	onopen!: () => void;
	onerror!: (event: Event) => void;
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

it('重同步响应结构损坏后延迟重新订阅，恢复增量并在撤销时取消后续重试', () => {
	vi.useFakeTimers();
	const client = new StateClient({ log: { report: vi.fn() }, onSessionExpired: vi.fn() });
	const updated = vi.fn();
	try {
		const release = client.subscribe(topic, z.number(), { updated, unconfirmed: vi.fn() });
		const socket = open(client);
		snapshot(1);
		frame({ type: 'patch', baseRevision: 1, revision: 2, changes: [] });
		frame({ type: 'snapshot', revision: 2 });
		vi.advanceTimersByTime(900);
		frame({ type: 'snapshot', revision: 2 });
		expect(socket.send).toHaveBeenCalledTimes(2);
		vi.advanceTimersByTime(100);
		expect(socket.send.mock.calls.map(([data]) => JSON.parse(data).type)).toEqual([
			'subscribe',
			'resync',
			'subscribe',
		]);
		snapshot(2, 2);
		frame({ type: 'patch', baseRevision: 2, revision: 3, changes: [{ op: 'replace', path: '', value: 3 }] });
		expect(updated.mock.calls).toEqual([[1], [2], [3]]);
		frame({ type: 'patch', baseRevision: 4, revision: 5, changes: [] });
		frame({ type: 'snapshot', revision: 5 });
		release();
		vi.advanceTimersByTime(1000);
		expect(socket.send).toHaveBeenCalledTimes(5);
	} finally {
		client.close();
	}
});

it('结构损坏后若在途重同步仍返回有效快照，取消额外订阅', () => {
	vi.useFakeTimers();
	const client = new StateClient({ log: { report: vi.fn() }, onSessionExpired: vi.fn() });
	try {
		client.subscribe(topic, z.number(), { updated: vi.fn(), unconfirmed: vi.fn() });
		const socket = open(client);
		snapshot(1);
		frame({ type: 'patch', baseRevision: 1, revision: 2, changes: [] });
		socket.onmessage(new MessageEvent('message', { data: '{invalid' }));
		snapshot(2, 2);
		vi.advanceTimersByTime(1000);
		expect(socket.send).toHaveBeenCalledTimes(2);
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
		const plugin = new PluginStateClient(pluginId, scope.signal, () => client, { report });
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

it('重新确认清单只重试加载超时的入口，迟到模块和激活超时的插件不会重复激活', async () => {
	vi.useFakeTimers();
	const page = new AbortController();
	const log = new LogApi({ write: vi.fn() });
	const client = new StateClient({ log, onSessionExpired: vi.fn() });
	const runtime = new PluginRuntime({
		services: {
			log,
			lifecycle: new AppLifecycle(window, page.signal),

			state: () => client,

			windows: new WindowLauncher(),
		},
	});
	const lateLoad = Promise.withResolvers<unknown>();
	const lateActivation = Promise.withResolvers<void>();
	const activate = vi.fn();
	const slowActivate = vi.fn(() => lateActivation.promise);
	let retryStarted = false;
	const loadEntry = vi.fn(async (href: string) => {
		if (href.endsWith('/slow.js')) return { activate: slowActivate };
		if (retryStarted) return { activate };
		retryStarted = true;
		return lateLoad.promise;
	});
	const source = new PluginFrontendSource({
		log,
		loadEntry,

		sync: (targets, live) => runtime.sync(targets, live),
	});
	const installed = ['retry', 'slow'].map((name) => ({
		pluginId: name,
		version: '1.0.0',
		dependsOn: {},
		entryURL: '/api/registry/frontends/' + name + '/' + name + '.js',
		hasBackend: false,
	}));

	const publish = (revision: number) =>
		frame({ topic: PluginFrontendsTopic, type: 'snapshot', state: installed, revision });

	try {
		source.connect(client, vi.fn());
		open(client);
		publish(0);
		await vi.advanceTimersByTimeAsync(16_000);
		expect(loadEntry).toHaveBeenCalledTimes(2);
		expect(slowActivate).toHaveBeenCalledOnce();
		frame({ topic: PluginRuntimeStateTopic, type: 'snapshot', state: [], revision: 0 });
		await vi.advanceTimersByTimeAsync(0);
		expect(loadEntry).toHaveBeenCalledTimes(2);
		publish(1);
		await vi.advanceTimersByTimeAsync(0);
		expect(activate).toHaveBeenCalledOnce();
		lateLoad.resolve({ activate });
		lateActivation.resolve();
		publish(2);
		await vi.advanceTimersByTimeAsync(0);
		expect(loadEntry).toHaveBeenCalledTimes(3);
		expect(activate).toHaveBeenCalledOnce();
		expect(slowActivate).toHaveBeenCalledOnce();
	} finally {
		page.abort();
		client.close();
		await runtime.close();
	}
});

it('keeps plugin dependencies ready during state recovery and applies a confirmed backend stop', async () => {
	vi.useFakeTimers();
	const client = new StateClient({ log: { report: vi.fn() }, onSessionExpired: vi.fn() });
	const replacement = new StateClient({ log: { report: vi.fn() }, onSessionExpired: vi.fn() });
	const sync = vi.fn<(targets: readonly BrowserPluginTarget[]) => Promise<void>>().mockResolvedValue(undefined);
	const source = new PluginFrontendSource({ log: { report: vi.fn() }, sync, loadEntry: vi.fn() });
	const pluginId = '@test/provider';
	const version = '1.0.0';
	const installed = [{ pluginId, version, dependsOn: {}, entryURL: null, hasBackend: true }];
	const ready = { pluginId, version, runtime: 'running', readiness: { state: 'ready' }, issues: [] };
	const stopped = { ...ready, runtime: 'stopped', readiness: { state: 'pending' } };

	function publishFrontends(revision = 0): void {
		frame({ topic: PluginFrontendsTopic, type: 'snapshot', state: installed, revision });
	}

	try {
		source.connect(client, vi.fn());
		const first = open(client);
		publishFrontends();
		frame({ topic: PluginRuntimeStateTopic, type: 'snapshot', state: [ready], revision: 0 });
		expect(sync.mock.lastCall?.[0][0]?.backend).toEqual(ready);

		frame({ topic: PluginFrontendsTopic, type: 'patch', baseRevision: 1, revision: 2, changes: [] });
		expect(first.send).toHaveBeenLastCalledWith(JSON.stringify({ type: 'resync', topic: PluginFrontendsTopic }));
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
		expect(sync).toHaveBeenLastCalledWith(expect.any(Array), new Map([[pluginId, stopped]]));

		replacement.close();
		await source.reset();
		expect(sync).toHaveBeenLastCalledWith([], undefined);
	} finally {
		client.close();
		replacement.close();
	}
});

it('stops forwarding and replaying a snapshot immediately when the session changes mid-delivery', async () => {
	const report = vi.fn();
	const first = new StateClient({ log: { report }, onSessionExpired: vi.fn() });
	const next = new StateClient({ log: { report }, onSessionExpired: vi.fn() });
	const current = shallowRef(first);
	const scope = new PluginScope(() => {});
	const pluginId = '@test/fixture';
	const plugin = new PluginStateClient(pluginId, scope.signal, () => current.value, { report });
	const existing = vi.fn();
	const joined = vi.fn();
	try {
		plugin.subscribe('fixture', z.number(), {
			updated(value) {
				if (value === 1) current.value = next;
			},
		});
		plugin.subscribe('fixture', z.number(), { updated: existing });
		open(first);
		frame({ topic: { ...topic, pluginId }, type: 'snapshot', state: 1, revision: 0 });
		plugin.subscribe('fixture', z.number(), { updated: joined });
		await nextTick();
		open(next);
		frame({ topic: { ...topic, pluginId }, type: 'snapshot', state: 2, revision: 0 });
		expect([existing.mock.calls, joined.mock.calls]).toEqual([[[2]], [[2]]]);
		expect(report).not.toHaveBeenCalled();
	} finally {
		await scope.close();
		first.close();
		next.close();
	}
});

it('skips a superseded state client when a disconnect observer switches the session again', async () => {
	const report = vi.fn();
	const first = new StateClient({ log: { report }, onSessionExpired: vi.fn() });
	const skipped = new StateClient({ log: { report }, onSessionExpired: vi.fn() });
	const next = new StateClient({ log: { report }, onSessionExpired: vi.fn() });
	const subscribe = vi.spyOn(skipped, 'subscribe');
	const source = shallowRef(first);
	const scope = new PluginScope(() => {});
	const pluginId = '@test/fixture';
	const plugin = new PluginStateClient(pluginId, scope.signal, () => source.value, { report });
	const updated = vi.fn();
	try {
		plugin.subscribe('fixture', z.number(), {
			updated,

			unconfirmed() {
				if (source.value === skipped) source.value = next;
			},
		});
		source.value = skipped;
		await nextTick();
		expect(subscribe).not.toHaveBeenCalled();
		open(next);
		frame({ topic: { ...topic, pluginId }, type: 'snapshot', state: 3, revision: 0 });
		expect(updated).toHaveBeenCalledExactlyOnceWith(3);
	} finally {
		await scope.close();
		first.close();
		skipped.close();
		next.close();
	}
});

it('discards an update when the plugin releases the subscription during schema validation', async () => {
	const report = vi.fn();
	const client = new StateClient({ log: { report }, onSessionExpired: vi.fn() });
	const scope = new PluginScope(() => {});
	const pluginId = '@test/fixture';
	const plugin = new PluginStateClient(pluginId, scope.signal, () => client, { report });
	const updated = vi.fn();
	try {
		const schema = z.number().transform((value) => {
			release();
			return value;
		});
		const release = plugin.subscribe('fixture', schema, { updated });
		open(client);
		frame({ topic: { ...topic, pluginId }, type: 'snapshot', state: 1, revision: 0 });
		expect(updated).not.toHaveBeenCalled();
		expect(report).not.toHaveBeenCalled();
	} finally {
		await scope.close();
		client.close();
	}
});

it('状态连接要求复核会话时同步撤销旧客户端，成功后才暴露新客户端', async () => {
	const { Application } = await import('../../../frontend/bootstrap/application.js');
	const app = new Application();
	const phases: AbortSignal[] = [];
	registerMarketplace(app);
	app.use({
		id: 'fixture',

		onSession(_, signal) {
			phases.push(signal);
		},
	});
	const signedIn = { initialized: true, account: { id: 'owner', username: 'fixture' }, methods: [] };
	vi.stubGlobal(
		'fetch',
		vi.fn(async (path: string) => {
			if (path.endsWith('/manager/plugins')) return Response.json({ revision: 'empty', items: [] });
			return Response.json(path.includes('/auth/') ? signedIn : { items: [] });
		}),
	);
	const gate = Promise.withResolvers<void>();
	try {
		await app.start();
		const original = app.context.session.state;
		expect(original).toBeDefined();
		vi.spyOn(app.context.auth, 'reconcileSession').mockReturnValueOnce(gate.promise);
		sockets.at(-1)!.onclose(new CloseEvent('close', { code: 4001 }));
		expect(app.context.session.state).toBeUndefined();
		gate.resolve();
		await vi.waitFor(() => expect(app.context.session.state).toBeDefined());
		expect(app.context.session.state).not.toBe(original);
		expect(sockets).toHaveLength(2);
		expect(phases).toHaveLength(1);
		expect(phases[0].aborted).toBe(false);
		const previous = app.context.plugins.inventory;
		vi.mocked(fetch).mockResolvedValueOnce(Response.json({ ...signedIn, account: null }));
		await app.context.auth.refresh();
		expect(phases[0].aborted).toBe(true);
		expect(app.context.plugins.inventory).toBeUndefined();
		await app.context.auth.refresh();
		expect(phases).toHaveLength(2);
		expect(app.context.plugins.inventory).not.toBe(previous);
		expect(phases[1].aborted).toBe(false);
	} finally {
		gate.resolve();
		await app.close();
	}
});

it('登录回跳清单持续不可用时仍允许本地登录', async () => {
	const { Application } = await import('../../../frontend/bootstrap/application.js');
	history.replaceState(history.state, '', '/login/test/callback?code=fixture');
	const app = new Application();
	registerMarketplace(app);
	const timeout = new AbortController();
	const expired = AbortSignal.timeout.bind(AbortSignal);
	vi.spyOn(AbortSignal, 'timeout').mockImplementation((ms) => (ms === 15000 ? timeout.signal : expired(ms)));
	const started = Promise.withResolvers<void>();
	vi.stubGlobal(
		'fetch',
		vi.fn(async (path: string, init: RequestInit) => {
			if (path.includes('/auth/')) return Response.json({ initialized: true, account: null, methods: [] });
			started.resolve();
			return new Promise<Response>((_, reject) =>
				init.signal?.addEventListener('abort', () => reject(init.signal?.reason), { once: true }),
			);
		}),
	);
	try {
		await app.start();
		await started.promise;
		expect(app.context.session.resumingLogin).toBe(true);
		timeout.abort();
		await vi.waitFor(() => expect(app.context.session.resumingLogin).toBe(false));
		expect(location.pathname).toBe('/login');
		expect(location.search).toBe('');
	} finally {
		await app.close();
		history.replaceState(history.state, '', '/');
	}
});

it('重连后旧连接迟到的关闭和错误事件不撤销新快照或触发注销', () => {
	vi.useFakeTimers();
	const report = vi.fn();
	const expired = vi.fn();
	const client = new StateClient({ log: { report }, onSessionExpired: expired });
	const updated = vi.fn(),
		unconfirmed = vi.fn();
	try {
		client.subscribe(topic, z.number(), { updated, unconfirmed });
		const first = open(client);
		first.onclose(new CloseEvent('close', { code: 1006 }));
		vi.advanceTimersByTime(1000);
		const current = sockets.at(-1)!;
		expect(current).not.toBe(first);
		current.onopen();
		snapshot(3);
		first.onerror(new Event('error'));
		first.onclose(new CloseEvent('close', { code: 4001 }));
		frame({ type: 'patch', baseRevision: 0, revision: 1, changes: [{ op: 'replace', path: '', value: 4 }] });
		expect(expired).not.toHaveBeenCalled();
		expect(report).not.toHaveBeenCalled();
		expect(unconfirmed).toHaveBeenCalledExactlyOnceWith('disconnected');
		expect(updated.mock.calls).toEqual([[3], [4]]);
	} finally {
		client.close();
	}
});

it('发送初始订阅失败时同一主题立即可重试', () => {
	const client = new StateClient({ log: { report: vi.fn() }, onSessionExpired: vi.fn() });
	const updated = vi.fn(),
		unconfirmed = vi.fn();
	try {
		open(client).send.mockImplementationOnce(() => {
			throw new Error('subscription failed');
		});
		expect(() => client.subscribe(topic, z.number(), { updated, unconfirmed })).toThrow('subscription failed');
		const unsubscribe = client.subscribe(topic, z.number(), { updated, unconfirmed });
		snapshot(7);
		unsubscribe();
		expect(updated).toHaveBeenCalledExactlyOnceWith(7);
	} finally {
		client.close();
	}
});
