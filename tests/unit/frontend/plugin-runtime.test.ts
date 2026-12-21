import type { PluginInstallation } from '../../../frontend/plugin/runtime/plugin-status-api.js';
import { PluginStatus } from '../../../frontend/plugin/services/plugin-state-types.js';
import { WindowLauncher } from '../../../frontend/desktop/window/window-launcher-api.js';
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { effectScope, nextTick, ref, shallowRef, watch } from 'vue';
import { z } from 'zod';
import { AppLifecycle, type PluginLifecycleApi } from '../../../frontend/infra/lifecycle/page-lifecycle-api.js';
import { PluginScope } from '../../../frontend/plugin/services/plugin-api.js';
import { PluginDependencies } from '../../../frontend/plugin/runtime/plugin-dependencies.js';
import type { StateClient } from '../../../frontend/system/state/state-api.js';
import { PluginStateClient } from '../../../frontend/plugin/services/plugin-state-client-api.js';
import type { LogInput } from '../../../frontend/system/log/log-api.js';
import {
	PluginRuntime,
	PluginViewScope,
	type BrowserPluginTarget,
	type PluginModuleApi,
	type PluginSelfApi,
} from '../../../frontend/plugin/runtime/plugin-browser-api.js';

declare module 'nexus-terminal/browser' {
	interface PluginServicesApi {
		'@test/peer': { service: { read(): string } };
		'@test/provider': { service: { read(): string }; catalog: { readonly entries: readonly string[] } };
	}
}

const component = () => null;

function fixture(id: string, module: PluginModuleApi, dependsOn: Record<string, string> = {}): BrowserPluginTarget {
	return {
		id,
		version: '1.0.0',
		enabled: true,
		dependsOn,

		load: async () => module,
	};
}

function setup(
	lifecycle: PluginLifecycleApi = {
		state: ref({ foreground: true, online: true }),

		onResume: () => () => {},
	},
	inventory?: ConstructorParameters<typeof PluginRuntime>[0]['inventory'],
) {
	const events: LogInput[] = [];
	const log = {
		registerOwnedMessages: () => () => {},

		releaseOwner() {},

		reportOwned(_owner: AbortSignal, event: LogInput) {
			events.push(event);
		},

		report: (event: LogInput) => {
			events.push(event);
		},
	};
	const windows = new WindowLauncher();
	const runtime = new PluginRuntime({
		inventory,
		services: {
			lifecycle,
			log,

			state: () => undefined,

			windows,
		},
	});
	return { runtime, events, windows };
}

test('恢复通知等待前台和网络状态，并随窗口和插件释放', async (t) => {
	const page = Object.assign(new EventTarget(), { visibilityState: 'visible' });
	const browser = Object.assign(new EventTarget(), { document: page, navigator: { onLine: true } });
	const app = new AbortController();
	const view = new AbortController();
	const lifecycle = new AppLifecycle(browser as unknown as Window, app.signal);
	const { runtime } = setup(lifecycle);
	t.after(() => runtime.close());
	t.after(() => app.abort());
	const calls: string[] = [];
	await runtime.sync([
		fixture('@test/resume', {
			activate(context) {
				assert.equal(context.app.lifecycle.state, lifecycle.state);
				context.app.lifecycle.onResume(() => {
					calls.push('window');
				}, view.signal);
				context.app.lifecycle.onResume(() => {
					calls.push('plugin');
				});
			},
		}),
	]);
	assert.deepEqual(calls, []);
	page.visibilityState = 'hidden';
	page.dispatchEvent(new Event('visibilitychange'));
	browser.dispatchEvent(new Event('pagehide'));
	browser.navigator.onLine = false;
	browser.dispatchEvent(new Event('offline'));
	await nextTick();
	assert.deepEqual(lifecycle.state.value, { foreground: false, online: false });
	page.visibilityState = 'visible';
	page.dispatchEvent(new Event('visibilitychange'));
	browser.dispatchEvent(new Event('pageshow'));
	await nextTick();
	assert.deepEqual(lifecycle.state.value, { foreground: true, online: false });
	assert.deepEqual(calls, []);
	browser.navigator.onLine = true;
	browser.dispatchEvent(new Event('online'));
	browser.dispatchEvent(new Event('pageshow'));
	await nextTick();
	assert.deepEqual(calls, ['window', 'plugin']);
	view.abort();
	browser.dispatchEvent(new Event('pagehide'));
	await nextTick();
	browser.dispatchEvent(new Event('pageshow'));
	await nextTick();
	assert.deepEqual(calls, ['window', 'plugin', 'plugin']);
	await runtime.sync([]);
	browser.dispatchEvent(new Event('pagehide'));
	await nextTick();
	browser.dispatchEvent(new Event('pageshow'));
	await nextTick();
	assert.deepEqual(calls, ['window', 'plugin', 'plugin']);
});

test('页面离开和返回的事件挤在同一轮时，仍交付一次恢复通知', async (t) => {
	const page = Object.assign(new EventTarget(), { visibilityState: 'visible' });
	const browser = Object.assign(new EventTarget(), { document: page, navigator: { onLine: true } });
	const app = new AbortController();
	t.after(() => app.abort());
	const lifecycle = new AppLifecycle(browser as unknown as Window, app.signal);
	let resumes = 0;
	const release = lifecycle.onResume(() => {
		resumes++;
	});
	browser.dispatchEvent(new Event('pagehide'));
	browser.dispatchEvent(new Event('pageshow'));
	browser.dispatchEvent(new Event('pageshow'));
	await nextTick();
	assert.equal(resumes, 1);
	browser.dispatchEvent(new Event('pagehide'));
	browser.dispatchEvent(new Event('pageshow'));
	release();
	await nextTick();
	assert.equal(resumes, 1);
});

function gate<Value = void>() {
	let resolve!: (value: Value) => void;
	const promise = new Promise<Value>((done) => {
		resolve = done;
	});
	return { resolve, promise };
}

test('插件停用取消等待中的视图关闭检查，迟到后不调用下一个检查', async (t) => {
	const { runtime } = setup();
	t.after(() => runtime.close());
	await runtime.sync([
		fixture('@test/view', {
			activate(context) {
				context.contribute({ applications: [{ id: 'main', label: 'View', component }] });
			},
		}),
	]);
	const entry = runtime.contributions.value.find((item) => 'component' in item && item.kind === 'applications');
	assert.ok(entry && 'component' in entry);
	const released = gate();
	const checking = gate();
	const disposed: string[] = [];
	const view = new PluginViewScope(entry, { report() {} }, (forced) => disposed.push(forced ? 'forced' : 'closed'));
	view.onDispose(() => {
		disposed.push('disposed');
	});
	view.onBeforeClose(async () => {
		checking.resolve();
		await released.promise;
	});
	view.onBeforeClose(() => {
		disposed.push('late');
	});
	const closing = view.requestClose();
	await checking.promise;
	try {
		await runtime.sync([]);
		assert.equal(await closing, true);
		assert.deepEqual(disposed, ['forced', 'disposed']);
	} finally {
		released.resolve();
	}
	await new Promise<void>((resolve) => setImmediate(resolve));
	assert.deepEqual(disposed, ['forced', 'disposed']);
});

test('跨插件数组保留数组读操作、响应式更新与作用域撤销', { timeout: 5000 }, async (t) => {
	const { runtime } = setup();
	t.after(() => runtime.close());
	const entries = ref(['one']);
	const ready = gate<readonly string[]>();
	const provider = fixture('@test/provider', {
		activate(context) {
			context.provide('catalog', { entries: entries.value });
			context.self.readiness.set({ state: 'ready' });
		},
	});
	const consumer = fixture(
		'@test/reader',
		{
			activate(context) {
				context.use({ catalog: ['@test/provider', 'catalog'] }, ({ plugin }) => {
					ready.resolve(plugin.catalog.entries);
				});
			},
		},
		{ '@test/provider': '^1.0.0' },
	);
	await runtime.sync([consumer, provider]);
	const exposed = await ready.promise;
	assert.ok(Array.isArray(exposed));
	assert.equal(JSON.stringify(exposed), '["one"]');
	assert.deepEqual(Object.keys(exposed), ['0']);
	entries.value.push('two');
	assert.deepEqual([...exposed], ['one', 'two']);
	assert.equal(Object.getOwnPropertyDescriptor(exposed, 'length')?.value, 2);
	await runtime.sync([consumer]);
	assert.throws(() => exposed.length, { code: 'PLUGIN_SERVICE_EXPIRED' });
});

test('后端待就绪仍可显示组件，依赖可用后交付服务并回收 Vue 副作用', { timeout: 5000 }, async (t) => {
	const { runtime } = setup();
	t.after(() => runtime.close());
	const count = ref(0);
	const saw: number[] = [];
	const binding = gate<{ service: { read(): string }; signal: AbortSignal }>();
	const disposed = gate();
	let consumerActivations = 0;
	const provider = fixture('@test/provider', {
		activate(context) {
			context.contribute({ applications: [{ id: 'main', label: 'Provider', component }] });
			context.provide('service', { read: () => 'service' });
			context.self.readiness.set({ state: 'ready' });
		},
	});
	const consumer = fixture(
		'@test/consumer',
		{
			activate(context) {
				consumerActivations++;
				context.use({ provider: ['@test/provider', 'service'] }, (scope) => {
					watch(count, (value) => saw.push(value), { flush: 'sync' });
					binding.resolve({ service: scope.plugin.provider, signal: scope.signal });
					return scope.onDispose(() => disposed.resolve());
				});
			},
		},
		{ '@test/provider': '^1.0.0' },
	);

	const pending: BrowserPluginTarget = {
		...provider,
		backend: { runtime: 'running', readiness: { state: 'pending' } },
	};
	await runtime.sync([consumer, pending]);
	assert.equal(runtime.contributions.value[0]?.context.self.id, '@test/provider');
	assert.equal(runtime.contributions.value[0]?.context.self.backend?.readiness.state, 'pending');
	assert.deepEqual(saw, []);
	assert.equal(runtime.contributions.value.length, 1);

	const ready: BrowserPluginTarget = {
		...provider,
		backend: { runtime: 'running', readiness: { state: 'ready' } },
	};
	await runtime.sync([consumer, ready]);
	const { service, signal } = await binding.promise;
	assert.equal(service.read(), 'service');
	count.value = 1;
	assert.deepEqual(saw, [1]);

	let revokedBeforeNotification = false;
	const stop = watch(
		() => runtime.contributions.value[0]?.context.self.backend?.readiness.state,
		() => {
			revokedBeforeNotification = signal.aborted;
		},
		{ flush: 'sync' },
	);
	const revoked = runtime.sync([consumer, pending]);
	stop();
	assert.equal(revokedBeforeNotification, true);
	assert.equal(signal.aborted, true);
	assert.throws(() => service.read(), { code: 'PLUGIN_SERVICE_EXPIRED' });
	await revoked;
	await disposed.promise;
	count.value = 2;
	assert.deepEqual(saw, [1]);
	assert.equal(consumerActivations, 1);
	assert.equal(runtime.contributions.value.length, 1);
});

test('批量停用时首个取消回调已无法调用同批撤销的其他服务', { timeout: 5000 }, async (t) => {
	const { runtime } = setup();
	t.after(() => runtime.close());
	const bound = gate();
	const services: { read(): string }[] = [];
	const observed: unknown[] = [];
	const provider: PluginModuleApi = {
		activate(context) {
			context.provide('service', { read: () => 'active' });
			context.self.readiness.set({ state: 'ready' });
		},
	};
	const consumer = fixture(
		'@test/consumer',
		{
			activate(context) {
				for (const id of ['@test/provider', '@test/peer'] as const) {
					context.use({ service: [id, 'service'] }, ({ plugin, signal }) => {
						services.push(plugin.service);
						if (services.length === 2) bound.resolve();
						signal.addEventListener('abort', () => {
							const peer = services.find((service) => service !== plugin.service)!;
							try {
								observed.push(peer.read());
							} catch (cause) {
								observed.push((cause as Error).message);
							}
						});
					});
				}
			},
		},
		{ '@test/provider': '*', '@test/peer': '*' },
	);
	await runtime.sync([consumer, fixture('@test/provider', provider), fixture('@test/peer', provider)]);
	await bound.promise;
	await runtime.sync([consumer]);
	assert.deepEqual(observed, ['PLUGIN_SERVICE_EXPIRED', 'PLUGIN_SERVICE_EXPIRED']);
});

test('停用不等待迟到的激活结果，晚到的资源仍会释放', { timeout: 5000 }, async (t) => {
	const { runtime } = setup();
	t.after(() => runtime.close());
	const entered = gate<AbortSignal>();
	const release = gate();
	const cleaned = gate();
	const target = fixture('@test/late', {
		async activate(context) {
			context.contribute({ widgets: [{ id: 'staged', label: 'Late', component }] });
			entered.resolve(context.signal);
			await release.promise;
			context.onDispose(() => cleaned.resolve());
			assert.throws(() => context.contribute({}), { code: 'PLUGIN_CONTEXT_EXPIRED' });
		},

		deactivate() {
			assert.fail('未完成激活的实例不能调用 deactivate');
		},
	});
	const starting = runtime.sync([target]);
	try {
		const signal = await entered.promise;
		assert.deepEqual(runtime.contributions.value, []);
		await runtime.sync([]);
		assert.equal(signal.aborted, true);
		await starting;
	} finally {
		release.resolve();
	}
	await cleaned.promise;
	assert.deepEqual(runtime.contributions.value, []);
});

test('受阻的停用允许后续清单启动独立插件，同一实例和依赖仍等到清理完成', { timeout: 5000 }, async (t) => {
	const { runtime } = setup();
	const cleaning = gate();
	const release = gate();
	const events: string[] = [];
	t.after(() => runtime.close());
	const old = fixture('@test/slow', {
		activate(context) {
			context.onDispose(async () => {
				cleaning.resolve();
				await release.promise;
				events.push('old cleaned');
			});
		},
	});
	const replacement = fixture('@test/slow', {
		activate: () => {
			events.push('replacement');
		},
	});
	const dependent = fixture(
		'@test/dependent',
		{
			activate: () => {
				events.push('dependent');
			},
		},
		{ '@test/slow': '^1.0.0' },
	);
	const independent = fixture('@test/independent', {
		activate: () => {
			events.push('independent');
		},
	});
	await runtime.sync([old]);
	const replacing = runtime.sync([replacement, dependent]);
	try {
		await cleaning.promise;
		const updated = runtime.sync([replacement, dependent, independent]);
		try {
			await new Promise<void>((resolve) => setImmediate(resolve));
			assert.deepEqual(events, ['independent']);
		} finally {
			release.resolve();
			await updated;
		}
	} finally {
		release.resolve();
		await replacing;
	}
	assert.deepEqual(events, ['independent', 'old cleaned', 'replacement', 'dependent']);
});

test('共享依赖每轮只检查一次，读取服务不重复遍历上游，版本不符时拒绝绑定', async () => {
	const dependencies = new PluginDependencies(assert.fail);
	const checks: string[] = [];

	function register(id: string, dependsOn: Record<string, string> = {}) {
		const owner = dependencies.register(
			{ id, version: '1.0.0', dependsOn },
			new PluginScope(() => assert.fail()),
			() => {
				checks.push(id);
				return true;
			},
		);
		dependencies.activate(owner);
		dependencies.setReadiness(owner, { state: 'ready' });
		return owner;
	}

	const root = register('root');
	register('left', { root: '*' });
	register('right', { root: '*' });
	const provider = register('provider', { left: '^1', right: '^1' });
	const consumer = register('consumer', { provider: '^1' });
	const mismatched = register('mismatched', { provider: '^2' });
	dependencies.provide(provider, provider.scope, 'service', { read: () => 'ok' });
	const bound = gate<{ read(): string }>();
	let rejectedCalls = 0;
	const selection = { api: ['provider', 'service'] } as const;
	dependencies.use(consumer, selection, ({ plugin }) => bound.resolve(plugin.api as { read(): string }));
	dependencies.use(mismatched, selection, () => {
		rejectedCalls++;
	});
	const api = await bound.promise;
	assert.equal(rejectedCalls, 0);
	checks.length = 0;
	dependencies.refresh();
	assert.equal(checks.filter((id) => id === root.id).length, 1);
	checks.length = 0;
	assert.equal(api.read(), 'ok');
	assert.equal(api.read(), 'ok');
	assert.deepEqual(checks, []);
	dependencies.refresh([root]);
	assert.throws(() => api.read(), { code: 'PLUGIN_SERVICE_EXPIRED' });
	await dependencies.drain(root);
});

test('依赖快速恢复仍等待上次异步初始化交还资源，禁止迟到绑定再次提供服务', { timeout: 5000 }, async (t) => {
	const { runtime, events } = setup();
	t.after(() => runtime.close());
	const entered = gate<AbortSignal>();
	const release = gate();
	const rebound = gate();
	const order: string[] = [];
	const provider = fixture('@test/provider', {
		activate(context) {
			context.provide('service', { read: () => 'ok' });
			context.self.readiness.set({ state: 'ready' });
		},
	});
	const consumer = fixture(
		'@test/consumer',
		{
			activate(context) {
				context.use({ upstream: ['@test/provider', 'service'] }, async (scope) => {
					if (order.length) {
						order.push('rebound');
						rebound.resolve();
						return;
					}
					order.push('started');
					entered.resolve(scope.signal);
					await release.promise;
					assert.throws(() => scope.provide('service', scope.plugin.upstream), {
						code: 'PLUGIN_CONTEXT_EXPIRED',
					});
					return () => {
						order.push('disposed');
					};
				});
			},
		},
		{ '@test/provider': '*' },
	);
	await runtime.sync([consumer, provider]);
	const first = await entered.promise;
	try {
		await runtime.sync([
			consumer,
			{ ...provider, backend: { runtime: 'running', readiness: { state: 'pending' } } },
		]);
		await runtime.sync([consumer, provider]);
		assert.ok(first.aborted);
		assert.deepEqual(order, ['started']);
	} finally {
		release.resolve();
	}
	await rebound.promise;
	assert.deepEqual(order, ['started', 'disposed', 'rebound']);
	assert.deepEqual(events, []);
});

test('依赖清理按下游顺序执行，另外的服务交付可以先完成', { timeout: 5000 }, async () => {
	const dependencies = new PluginDependencies(() => {});
	const events: string[] = [];
	const release = gate();
	const entered = gate();
	const connected = gate();
	const middleSetup = gate();

	const register = (id: string, dependsOn: Record<string, string> = {}) => {
		const owner = dependencies.register({ id, version: '1.0.0', dependsOn }, new PluginScope(() => {}));
		dependencies.activate(owner);
		return owner;
	};

	const root = register('@test/root');
	const middle = register('@test/middle', { [root.id]: '^1.0.0' });
	const leaf = register('@test/leaf', { [middle.id]: '^1.0.0' });
	const other = register('@test/other');
	const consumer = register('@test/next', { [other.id]: '^1.0.0' });
	dependencies.provide(root, root.scope, 'service', {});
	dependencies.provide(other, other.scope, 'service', {});
	dependencies.use(middle, { upstream: [root.id, 'service'] }, async (scope) => {
		scope.provide('service', {});
		scope.onDispose(() => {
			events.push('middle');
		});
		await middleSetup.promise;
		return () => {
			events.push('middle setup cleanup');
		};
	});
	dependencies.use(leaf, { upstream: [middle.id, 'service'] }, (scope) => {
		scope.onDispose(async () => {
			entered.resolve();
			await release.promise;
			events.push('leaf');
		});
		connected.resolve();
	});
	dependencies.use(consumer, { upstream: [other.id, 'service'] }, () => {
		events.push('independent');
	});
	dependencies.setReadiness(root, { state: 'ready' });
	dependencies.setReadiness(middle, { state: 'ready' });
	await connected.promise;
	dependencies.refresh([root]);
	const stopping = dependencies.drain(root);
	try {
		await entered.promise;
		middleSetup.resolve();
		dependencies.setReadiness(other, { state: 'ready' });
		await new Promise<void>((resolve) => setImmediate(resolve));
		assert.deepEqual(events, ['independent']);
	} finally {
		release.resolve();
		await stopping;
	}
	assert.deepEqual(events, ['independent', 'leaf', 'middle setup cleanup', 'middle']);
});

test('拒绝自身和重复依赖，未声明的服务不能越过现有实例的权限', async (t) => {
	const { runtime, events } = setup();
	t.after(() => runtime.close());
	const consumer = fixture('@test/consumer', {
		activate(context) {
			context.contribute({ widgets: [{ id: 'view', label: 'View', component }] });
		},
	});
	const optionalServices = { '@test/provider': '^1' };
	await runtime.sync([{ ...consumer, optionalServices }]);
	const entry = runtime.contributions.value[0]!;
	for (const change of [
		{ optionalServices: { [consumer.id]: '*' } },
		{ optionalServices, dependsOn: { '@test/provider': '*' } },
	]) {
		await assert.rejects(runtime.sync([{ ...consumer, ...change }]), { code: 'PLUGIN_OPTIONAL_SERVICES_INVALID' });
	}
	assert.equal(runtime.contributions.value[0], entry);
	assert.throws(() => entry.context.use({ peer: ['@test/peer', 'service'] }, () => assert.fail()), {
		code: 'PLUGIN_DEPENDENCY_UNDECLARED',
	});
	await runtime.sync([consumer]);
	assert.ok(entry.context.signal.aborted);
	assert.throws(
		() => runtime.contributions.value[0]!.context.use({ api: ['@test/provider', 'service'] }, () => assert.fail()),
		{
			code: 'PLUGIN_DEPENDENCY_UNDECLARED',
		},
	);
	assert.deepEqual(events, []);
});

test('双向可选服务仅按实际绑定交付，后端状态反复变化不重启消费者', { timeout: 5000 }, async (t) => {
	const { runtime, events } = setup();
	t.after(() => runtime.close());
	const calls: string[] = [];
	const release = gate();
	const cleaning = gate();
	const rebound = gate();
	let read!: () => string;
	const peer = {
		...fixture('@test/peer', {
			activate(ctx) {
				calls.push('peer');
				ctx.provide('service', { read: () => 'peer service' });
				ctx.use({ api: ['@test/provider', 'service'] }, ({ plugin }) => {
					read = plugin.api.read;
					calls.push(read());
					if (calls.includes('released')) rebound.resolve();
					return async () => {
						cleaning.resolve();
						await release.promise;
						calls.push('released');
					};
				});
				ctx.self.readiness.set({ state: 'ready' });
			},
		}),
		optionalServices: { '@test/provider': '^1' },
	};
	const provider = {
		...fixture('@test/provider', {
			activate(ctx) {
				ctx.provide('service', { read: () => 'provider service' });
				ctx.use({ api: ['@test/peer', 'service'] }, ({ plugin }) => {
					calls.push(plugin.api.read());
				});
				ctx.self.readiness.set({ state: 'ready' });
			},
		}),
		optionalServices: { '@test/peer': '^1' },
	};
	const pending: BrowserPluginTarget = {
		...provider,
		backend: { runtime: 'running', readiness: { state: 'pending' } },
	};
	try {
		await runtime.sync([peer, pending]);
		assert.deepEqual(calls, ['peer', 'peer service']);
		await runtime.sync([peer, provider]);
		const old = read;
		assert.equal(old(), 'provider service');
		await runtime.sync([provider, peer]);
		assert.equal(read, old);
		const stopping = runtime.sync([peer, pending]);
		assert.throws(old, { code: 'PLUGIN_SERVICE_EXPIRED' });
		await stopping;
		await cleaning.promise;
		await runtime.sync([peer, provider]);
		assert.deepEqual(calls, ['peer', 'peer service', 'provider service']);
	} finally {
		release.resolve();
	}
	await rebound.promise;
	assert.deepEqual(calls, ['peer', 'peer service', 'provider service', 'released', 'provider service']);
	await runtime.close();
	assert.deepEqual(events, []);
});

test('可选绑定清理期间，消费者仍向新下游提供独立服务，亦可绑定必需服务', { timeout: 5000 }, async () => {
	const dependencies = new PluginDependencies(assert.fail);
	const provider = dependencies.register(
		{ id: 'panel', version: '1.0.0', dependsOn: {} },
		new PluginScope(() => assert.fail()),
	);
	const workspace = dependencies.register(
		{ id: 'workspace', version: '1.0.0', dependsOn: { ssh: '*' }, optionalServices: { panel: '*' } },
		new PluginScope(() => assert.fail()),
	);
	const ssh = dependencies.register(
		{ id: 'ssh', version: '1.0.0', dependsOn: {} },
		new PluginScope(() => assert.fail()),
	);
	const downstream = dependencies.register(
		{ id: 'downstream', version: '1.0.0', dependsOn: { workspace: '*' } },
		new PluginScope(() => assert.fail()),
	);
	for (const owner of [provider, workspace, ssh, downstream]) {
		dependencies.activate(owner);
		dependencies.setReadiness(owner, { state: 'ready' });
	}
	dependencies.provide(ssh, ssh.scope, 'connect', {});
	dependencies.provide(workspace, workspace.scope, 'open', {});
	const revoke = dependencies.provide(provider, provider.scope, 'panel', {});
	const bound = gate();
	const cleaning = gate();
	const release = gate();
	dependencies.use(workspace, { panel: ['panel', 'panel'] }, () => {
		bound.resolve();
		return async () => {
			cleaning.resolve();
			await release.promise;
		};
	});
	await bound.promise;
	revoke();
	try {
		await cleaning.promise;
		const calls: string[] = [];
		dependencies.use(workspace, { connect: ['ssh', 'connect'] }, () => {
			calls.push('connect');
		});
		dependencies.use(downstream, { open: ['workspace', 'open'] }, () => {
			calls.push('open');
		});
		await new Promise<void>((resolve) => setImmediate(resolve));
		assert.deepEqual(calls, ['connect', 'open']);
	} finally {
		release.resolve();
	}
});

test('必需关系的反向可选绑定转交服务时，下游先清理且不会与提供方互等', { timeout: 5000 }, async () => {
	const dependencies = new PluginDependencies(assert.fail);
	const middle = dependencies.register(
		{ id: 'middle', version: '1.0.0', dependsOn: { root: '*' }, optionalServices: { leaf: '*' } },
		new PluginScope(() => assert.fail()),
	);
	const leaf = dependencies.register(
		{ id: 'leaf', version: '1.0.0', dependsOn: {} },
		new PluginScope(() => assert.fail()),
	);
	const root = dependencies.register(
		{ id: 'root', version: '1.0.0', dependsOn: {}, optionalServices: { middle: '*' } },
		new PluginScope(() => assert.fail()),
	);
	for (const owner of [root, middle, leaf]) {
		dependencies.activate(owner);
		dependencies.setReadiness(owner, { state: 'ready' });
	}
	const calls: string[] = [];
	const bound = gate<AbortSignal>();
	const entered = gate();
	const release = gate();
	dependencies.provide(leaf, leaf.scope, 'service', {});
	dependencies.use(middle, { api: ['leaf', 'service'] }, (scope) => {
		scope.provide('forward', scope.plugin.api);
		scope.signal.addEventListener('abort', () => calls.push('middle abort'));
		return () => {
			calls.push('middle cleanup');
		};
	});
	dependencies.use(root, { api: ['middle', 'forward'] }, (scope) => {
		scope.signal.addEventListener('abort', () => calls.push('root abort'));
		bound.resolve(scope.signal);
		return async () => {
			entered.resolve();
			await release.promise;
			calls.push('root cleanup');
		};
	});
	const signal = await bound.promise;
	dependencies.refresh([leaf]);
	const drained = dependencies.drain(leaf);
	try {
		assert.ok(signal.aborted);
		await entered.promise;
		assert.deepEqual(calls, ['root abort', 'middle abort']);
	} finally {
		release.resolve();
		await drained;
	}
	assert.deepEqual(calls, ['root abort', 'middle abort', 'root cleanup', 'middle cleanup']);
});

test('同一插件贡献重复时回滚整批，并继续加载无关插件', async (t) => {
	const { runtime, events } = setup();
	t.after(() => runtime.close());
	let released = false;
	const contribution = { id: 'main', label: 'Main', component };
	const faulty = fixture('@test/faulty', {
		activate(context) {
			context.onDispose(() => {
				released = true;
			});
			context.contribute({ widgets: [contribution, contribution] });
		},
	});
	const independent = fixture('@test/other', {
		activate(context) {
			context.contribute({ widgets: [contribution] });
		},
	});
	await runtime.sync([faulty, independent]);
	assert.equal(released, true);
	assert.deepEqual(
		runtime.contributions.value.map(({ context }) => context.self.id),
		[independent.id],
	);
	assert.ok(events.some(({ code, pluginId }) => code === 'PLUGIN_START_FAILED' && pluginId === faulty.id));
});

test('清单引入环时撤销受影响实例，解除后恢复，独立实例继续使用原贡献', async (t) => {
	const { runtime, events } = setup();
	t.after(() => runtime.close());
	const source = ref(0);
	const saw: number[] = [];
	const module: PluginModuleApi = {
		activate(context) {
			if (context.self.id === '@test/first') watch(source, (value) => saw.push(value), { flush: 'sync' });
			context.contribute({ widgets: [{ id: 'main', label: 'Widget', component }] });
		},
	};
	const first = fixture('@test/first', module);
	const second = fixture('@test/second', module, { [first.id]: '*' });
	const independent = fixture('@test/independent', module);
	await runtime.sync([independent, second, first]);
	const retained = runtime.contributions.value.find(({ context }) => context.self.id === independent.id);
	assert.ok(retained);
	source.value = 1;

	await runtime.sync([independent, second, { ...first, dependsOn: { [second.id]: '*' } }]);
	source.value = 2;
	assert.deepEqual(saw, [1]);
	assert.deepEqual(runtime.contributions.value, [retained]);
	for (const id of [first.id, second.id]) {
		assert.ok(events.some(({ code, pluginId }) => code === 'PLUGIN_DEPENDENCY_CYCLE' && pluginId === id));
	}

	await runtime.sync([independent, second, first]);
	source.value = 3;
	assert.deepEqual(saw, [1, 3]);
	assert.equal(runtime.contributions.value.length, 3);
	assert.equal(
		runtime.contributions.value.find(({ context }) => context.self.id === independent.id),
		retained,
	);
});

test('宿主状态主题在同一插件内复用订阅，并随视图和连接变更撤销', async () => {
	const scopes = new PluginScope(() => {});
	let publish: ((value: unknown) => void) | undefined;
	let subscriptions = 0;
	let releases = 0;
	const client = {
		subscribe(topic, schema, observer) {
			assert.deepEqual(topic, { pluginId: '@test/consumer', name: 'items' });
			subscriptions++;
			publish = (value) => observer.updated(schema.parse(value));
			return () => {
				releases++;
			};
		},
	} satisfies Pick<StateClient, 'subscribe'>;
	const current = shallowRef<Pick<StateClient, 'subscribe'> | undefined>(client);
	const state = new PluginStateClient('@test/consumer', scopes.signal, () => current.value, { report() {} });
	const observed: number[] = [];
	const view = new AbortController();
	state.subscribe('items', z.number(), { updated: (value) => observed.push(value) }, view.signal);
	publish?.(1);
	state.subscribe('items', z.number(), { updated: (value) => observed.push(value * 10) });
	assert.deepEqual(observed, [1, 10]);
	assert.equal(subscriptions, 1);

	view.abort();
	publish?.(2);
	assert.deepEqual(observed, [1, 10, 20]);
	current.value = undefined;
	await nextTick();
	assert.equal(releases, 1);
	current.value = client;
	await nextTick();
	assert.equal(subscriptions, 2);

	const payload = { count: 3 };
	state.subscribe('items', z.unknown(), {
		updated(value) {
			(value as typeof payload).count = 99;
		},
	});
	const cloned: number[] = [];
	state.subscribe('items', z.object({ count: z.number() }), { updated: ({ count }) => cloned.push(count) });
	publish?.(payload);
	assert.deepEqual(cloned, [3]);
	assert.deepEqual(payload, { count: 3 });
	await scopes.close();
	assert.equal(releases, 2);
});

test('首个状态订阅视图卸载后，其他视图继续接收共享主题', async (t) => {
	const plugin = new PluginScope(() => {});
	const tile = effectScope();
	const window = effectScope();
	t.after(async () => {
		tile.stop();
		window.stop();
		await plugin.close();
	});
	const tileLifetime = new AbortController();
	const windowLifetime = new AbortController();
	let publish: ((value: unknown) => void) | undefined;
	let subscriptions = 0;
	let releases = 0;
	const client = {
		subscribe(_topic, schema, observer) {
			subscriptions++;
			publish = (value) => observer.updated(schema.parse(value));
			return () => {
				publish = undefined;
				releases++;
			};
		},
	} satisfies Pick<StateClient, 'subscribe'>;
	const current = shallowRef<Pick<StateClient, 'subscribe'> | undefined>(client);
	const state = new PluginStateClient('@test/consumer', plugin.signal, () => current.value, { report() {} });
	const observed: number[] = [];
	tile.run(() => state.subscribe('items', z.number(), { updated() {} }, tileLifetime.signal));
	window.run(() =>
		state.subscribe('items', z.number(), { updated: (value) => observed.push(value) }, windowLifetime.signal),
	);
	publish?.(1);
	tileLifetime.abort();
	tile.stop();
	assert.equal(subscriptions, 1);
	assert.equal(releases, 0);
	publish?.(2);
	assert.deepEqual(observed, [1, 2]);
	current.value = undefined;
	await nextTick();
	assert.equal(releases, 1);
	current.value = client;
	await nextTick();
	assert.equal(subscriptions, 2);
	publish?.(3);
	assert.deepEqual(observed, [1, 2, 3]);
	windowLifetime.abort();
	window.stop();
	assert.equal(releases, 2);
});

test('与视图关联的重要任务等待完成，失败保留窗口，强制关闭取消任务', async () => {
	const { runtime } = setup();
	const id = '@test/tasks';
	await runtime.sync([
		fixture(id, {
			activate(context) {
				context.contribute({ applications: [{ id: 'view', label: 'View', component }] });
			},
		}),
	]);
	const entry = runtime.contributions.value.find((item) => item.kind === 'applications');
	assert.ok(entry && entry.kind === 'applications');
	const view = new PluginViewScope(entry, { report() {} }, () => {});
	const waiting = gate();
	const work = entry.context.app.tasks.run(
		async () => {
			await waiting.promise;
			throw new Error('test failure');
		},
		{ view: view.api },
	);
	let repeated: Promise<boolean> | undefined;
	const stop = watch(
		view.closePending,
		(pending) => {
			if (pending) repeated = view.requestClose();
		},
		{ flush: 'sync' },
	);
	const closing = view.requestClose();
	assert.equal(repeated, closing);
	assert.equal(view.closePending.value, true);
	stop();
	await nextTick();
	waiting.resolve();
	await assert.rejects(work, /test failure/u);
	assert.equal(await closing, false);
	assert.equal(view.closePending.value, false);
	assert.equal(view.signal.aborted, false);

	const entered = gate();
	const pending = entry.context.app.tasks.run(
		async (signal) => {
			entered.resolve();
			await new Promise<void>((resolve) => signal.addEventListener('abort', () => resolve(), { once: true }));
		},
		{ view: view.api },
	);
	const rejected = assert.rejects(pending, { code: 'PLUGIN_CONTEXT_EXPIRED' });
	await entered.promise;
	await view.close();
	await rejected;
	await runtime.close();
});

test('SDK 窗口入口绑定当前插件，桌面拆除和插件停用后拒绝打开', async (t) => {
	const { runtime, windows } = setup();
	t.after(() => runtime.close());
	let open!: (id: string) => void;
	await runtime.sync([
		fixture('@test/owner', {
			activate(context) {
				open = context.app.windows.open;
				context.contribute({ applications: [{ id: 'main', label: 'Owner', component }] });
			},
		}),
	]);
	let target: string | undefined;
	const detach = windows.attach((key) => {
		target = key;
		return key === '@test/owner:applications:main';
	});
	open('main');
	assert.equal(target, '@test/owner:applications:main');
	assert.throws(() => open('@test/another:applications:main'), { code: 'PLUGIN_APPLICATION_UNAVAILABLE' });
	detach();
	assert.throws(() => open('main'), { code: 'PLUGIN_APPLICATION_UNAVAILABLE' });
	await runtime.sync([]);
	assert.throws(() => open('main'));
});

test('状态共享订阅切换后拒绝旧客户端的迟到通知', async (t) => {
	const plugin = new PluginScope(() => {});
	t.after(() => plugin.close());
	const callbacks: ((value: unknown) => void)[] = [];

	const fixtureClient = () =>
		({
			subscribe(_topic, schema, observer) {
				callbacks.push((value) => observer.updated(schema.parse(value)));
				return () => {};
			},
		}) satisfies Pick<StateClient, 'subscribe'>;

	const current = shallowRef<Pick<StateClient, 'subscribe'>>(fixtureClient());
	const state = new PluginStateClient('@test/consumer', plugin.signal, () => current.value, { report() {} });
	const observed: number[] = [];
	state.subscribe('items', z.number(), { updated: (value) => observed.push(value) });
	callbacks[0]!(1);
	current.value = fixtureClient();
	callbacks[0]!(2);
	await nextTick();
	callbacks[1]!(3);
	callbacks[0]!(4);
	assert.deepEqual(observed, [1, 3]);
});

test('切换状态客户端时最后一个订阅者取消，只登记后续仍有效的订阅', async (t) => {
	const plugin = new PluginScope(() => {});
	t.after(() => plugin.close());
	let oldReleases = 0;
	const previous = {
		subscribe: () => () => {
			oldReleases++;
		},
	} satisfies Pick<StateClient, 'subscribe'>;
	let registrations = 0;
	let publish: ((value: unknown) => void) | undefined;
	const replacement = {
		subscribe(_topic, schema, observer) {
			registrations++;
			assert.equal(publish, undefined);
			publish = (value) => observer.updated(schema.parse(value));
			return () => {
				publish = undefined;
			};
		},
	} satisfies Pick<StateClient, 'subscribe'>;
	const current = shallowRef<Pick<StateClient, 'subscribe'>>(previous);
	const state = new PluginStateClient('@test/consumer', plugin.signal, () => current.value, { report() {} });
	const view = new AbortController();
	state.subscribe(
		'items',
		z.number(),
		{
			updated() {},

			unconfirmed() {
				if (current.value === replacement) view.abort();
			},
		},
		view.signal,
	);
	current.value = replacement;
	await nextTick();
	assert.equal(view.signal.aborted, true);
	assert.equal(oldReleases, 1);
	assert.equal(registrations, 0);

	const observed: number[] = [];
	const release = state.subscribe('items', z.number(), { updated: (value) => observed.push(value) });
	publish?.(2);
	assert.deepEqual(observed, [2]);
	assert.equal(registrations, 1);
	release();
	assert.equal(publish, undefined);
});

test('一个观察者撤销同主题的其他订阅时，不再投递本次更新', async (t) => {
	const scope = new PluginScope(() => {});
	t.after(() => scope.close());
	let publish!: (value: number) => void;
	const client = {
		subscribe(_topic, schema, observer) {
			publish = (value) => observer.updated(schema.parse(value));
			return () => {};
		},
	} satisfies Pick<StateClient, 'subscribe'>;
	const state = new PluginStateClient('@test/shared', scope.signal, () => client, { report() {} });
	const observed: number[] = [];
	const stale: number[] = [];
	state.subscribe('items', z.number(), {
		updated(value) {
			release();
			observed.push(value);
		},
	});
	const release = state.subscribe('items', z.number(), { updated: (value) => stale.push(value) });
	publish(1);
	publish(2);
	assert.deepEqual(observed, [1, 2]);
	assert.deepEqual(stale, []);
});

test('首次共享状态订阅失败后不遗留监听作用域', async (t) => {
	const plugin = new PluginScope(() => {});
	t.after(() => plugin.close());
	let calls = 0;
	let releases = 0;

	const makeClient = () =>
		({
			subscribe() {
				if (++calls === 1) throw new Error('fixture subscribe failure');
				return () => {
					releases++;
				};
			},
		}) satisfies Pick<StateClient, 'subscribe'>;

	const current = shallowRef<Pick<StateClient, 'subscribe'>>(makeClient());
	const state = new PluginStateClient('@test/consumer', plugin.signal, () => current.value, { report() {} });
	assert.throws(() => state.subscribe('items', z.number(), { updated() {} }), /fixture subscribe failure/u);
	const release = state.subscribe('items', z.number(), { updated() {} });
	current.value = makeClient();
	await nextTick();
	assert.equal(calls, 3);
	release();
	assert.equal(releases, 2);
});

test('后台任务独立于视图，失败按原插件来源通知，停用后不再调用旧监听器', async (t) => {
	const { runtime, events } = setup();
	t.after(() => runtime.close());
	const id = '@test/jobs';
	await runtime.sync([
		fixture(id, {
			activate(context) {
				context.contribute({ applications: [{ id: 'view', label: 'View', component }] });
			},
		}),
	]);
	const entry = runtime.contributions.value.find((item) => item.kind === 'applications');
	assert.ok(entry && entry.kind === 'applications');
	const { tasks, http, ws } = entry.context.app;
	const view = new PluginViewScope(entry, { report() {} }, () => {});
	const started = gate<AbortSignal>();
	const done = gate();
	const settled = gate();
	let deliveries = 0;
	tasks.on('started', () => {
		throw new Error('listener failed');
	});
	tasks.on('settled', () => {
		deliveries++;
		settled.resolve();
	});
	tasks.background('job', async (signal) => {
		started.resolve(signal);
		await done.promise;
		throw new Error('failed');
	});
	const active = await started.promise;
	await view.requestClose();
	assert.equal(active.aborted, false);
	done.resolve();
	await settled.promise;
	assert.ok(events.some((event) => event.code === 'PLUGIN_TASK_LISTENER_FAILED' && !event.userVisible));
	assert.deepEqual(
		events.filter((event) => event.userVisible),
		[{ source: id, pluginId: id, level: 'error', code: 'PLUGIN_BACKGROUND_TASK_FAILED', userVisible: true }],
	);
	const again = gate<AbortSignal>();
	tasks.background('waiting', async (signal) => {
		again.resolve(signal);
		await new Promise<void>((resolve) => signal.addEventListener('abort', () => resolve(), { once: true }));
	});
	const running = await again.promise;
	await runtime.sync([]);
	assert.equal(running.aborted, true);
	assert.equal(deliveries, 1);
	assert.throws(() => tasks.on('started', () => {}), { code: 'PLUGIN_CONTEXT_EXPIRED' });
	assert.throws(() => http.url('path'), { code: 'PLUGIN_CONTEXT_EXPIRED' });
	assert.throws(() => ws.url('path'), { code: 'PLUGIN_CONTEXT_EXPIRED' });
});

test('运行时的恢复回调在视图取消和插件停用后不再派发', async (t) => {
	const calls: string[] = [];
	const queued: (() => void | Promise<void>)[] = [];
	const { runtime } = setup({
		state: ref({ foreground: true, online: true }),

		onResume(listener) {
			queued.push(listener);
			return () => {};
		},
	});
	t.after(() => runtime.close());
	const view = new AbortController();
	await runtime.sync([
		fixture('@test/resume', {
			activate(context) {
				context.app.lifecycle.onResume(() => {
					calls.push('view');
				}, view.signal);
				context.app.lifecycle.onResume(() => {
					calls.push('plugin');
				});
			},
		}),
	]);
	view.abort();
	await Promise.all(queued.map((callback) => callback()));
	await runtime.sync([]);
	await Promise.all(queued.map((callback) => callback()));
	assert.deepEqual(calls, ['plugin']);
});

test('切换客户端时单个状态主题登记失败不妨碍后续会话恢复', async (t) => {
	const plugin = new PluginScope(() => {});
	t.after(() => plugin.close());
	const log: string[] = [];
	const current = shallowRef<Pick<StateClient, 'subscribe'> | undefined>();
	const state = new PluginStateClient('@test/replacement', plugin.signal, () => current.value, {
		report(event) {
			log.push(event.code);
		},
	});
	const values: (string | number)[] = [];
	state.subscribe('items', z.number(), {
		updated(value) {
			values.push(value);
		},

		unconfirmed(reason) {
			values.push(reason);
		},
	});
	current.value = {
		subscribe() {
			throw new Error('replacement failed');
		},
	};
	await nextTick();
	assert.equal(values.at(-1), 'unavailable');
	assert.deepEqual(log, ['PLUGIN_STATE_SUBSCRIBE_FAILED']);
	current.value = {
		subscribe(_topic, schema, observer) {
			observer.updated(schema.parse(8));
			return () => {};
		},
	};
	await nextTick();
	assert.equal(values.at(-1), 8);
});

test('插件自身与宿主共用状态枚举，激活失败和无入口扩展的状态变化均可观察', async (t) => {
	const { runtime } = setup();
	t.after(() => runtime.close());
	const id = '@test/status';

	const status = () => runtime.statuses.get(id)?.status;

	const states: (PluginStatus | undefined)[] = [];
	const stop = watch(status, (value) => states.push(value), { flush: 'sync' });
	t.after(stop);
	let duringActivation: PluginStatus | undefined;
	await runtime.sync([
		fixture(id, {
			activate(ctx) {
				ctx.self.readiness.set({ state: 'ready' });
				duringActivation = ctx.self.status;
				throw new Error('failed during activation');
			},
		}),
	]);
	assert.equal(duringActivation, PluginStatus.Starting);
	assert.equal(status(), PluginStatus.Failed);
	assert.equal(runtime.statuses.get(id)?.failure, 'PLUGIN_START_FAILED');
	assert.deepEqual(states, [PluginStatus.Starting, PluginStatus.Failed]);
	const ready = Promise.withResolvers<void>();
	let self!: PluginSelfApi;
	const retry = runtime.sync([
		fixture(id, {
			async activate(ctx) {
				self = ctx.self;
				self.readiness.set({ state: 'pending', reason: { code: 'PLUGIN_CONFIGURATION_REQUIRED' } });
				await ready.promise;
			},
		}),
	]);
	assert.equal(status(), PluginStatus.Starting);
	ready.resolve();
	await retry;
	assert.equal(runtime.contributions.value.length, 0);
	assert.equal(status(), PluginStatus.Configuration);
	assert.equal(self.status, status());
	self.readiness.set({ state: 'ready' });
	assert.equal(status(), PluginStatus.Available);
	assert.equal(self.status, status());
	await runtime.sync([]);
	assert.equal(runtime.statuses.has(id), false);
	assert.throws(() => self.status, { code: 'PLUGIN_CONTEXT_EXPIRED' });
	assert.deepEqual(states, [
		PluginStatus.Starting,
		PluginStatus.Failed,
		PluginStatus.Starting,
		PluginStatus.Configuration,
		PluginStatus.Available,
		undefined,
	]);
});

test('浏览器激活后独立等待就绪，纯后端目标自动就绪，后端切换不重启实例', async (t) => {
	const { runtime } = setup();
	t.after(() => runtime.close());
	const id = '@test/entry';
	const target = fixture(id, {
		activate(ctx) {
			ctx.contribute({ applications: [{ id: 'view', label: 'View', component }] });
		},
	});
	await runtime.sync([target]);
	assert.equal(runtime.statuses.get(id)?.status, PluginStatus.Starting);
	assert.equal(runtime.statuses.get(id)?.activated, true);
	const backendOnly = { ...target, load: undefined };
	await runtime.sync([backendOnly]);
	assert.equal(runtime.statuses.get(id)?.status, PluginStatus.Available);
	assert.equal(runtime.contributions.value.length, 0);
	await runtime.sync([{ ...backendOnly, backend: { runtime: 'starting', readiness: { state: 'pending' } } }]);
	assert.equal(runtime.statuses.get(id)?.status, PluginStatus.Starting);
	await runtime.sync([{ ...backendOnly, backend: { runtime: 'running', readiness: { state: 'ready' } } }]);
	assert.equal(runtime.statuses.get(id)?.status, PluginStatus.Available);
	await runtime.close();
	assert.equal(runtime.statuses.size, 0);
});

test('安装清单、后端快照和浏览器实例交错到达时，宿主和插件读取同一份状态', async (t) => {
	const id = '@test/application';
	const version = '1.0.0';
	const installed = {
		version,
		enabled: true,
		kind: 'application',
		hasBackend: true,
		runtime: null,
		issue: null,
	} as const;
	const inventory = shallowRef(new Map<string, PluginInstallation>([[id, installed]]));
	const blocks = shallowRef(new Map<string, unknown>());
	const { runtime } = setup(undefined, () => ({ installed: inventory.value, blocks: blocks.value }));
	t.after(() => runtime.close());
	let self!: PluginSelfApi;
	const live = { pluginId: id, version, runtime: 'running', readiness: { state: 'ready' }, issues: [] } as const;
	const target = {
		...fixture(id, {
			activate(ctx) {
				self = ctx.self;
				ctx.contribute({ applications: [{ id: 'main', label: 'Main', component }] });
				self.readiness.set({ state: 'ready' });
			},
		}),
		backend: live,
	};
	await runtime.sync([target], new Map([[id, live]]));

	const current = () => runtime.statuses.get(id)!;

	const check = (expected: PluginStatus) => {
		assert.equal(current().status, expected);
		assert.equal(self.status, expected);
	};

	check(PluginStatus.Available);
	assert.equal(current().entryKey, id + ':applications:main');
	blocks.value = new Map([[id, true]]);
	check(PluginStatus.Blocked);
	assert.equal(current().entryKey, undefined);
	blocks.value = new Map();
	check(PluginStatus.Available);
	const failed = { ...live, runtime: 'failed', issues: [{ code: 'PLUGIN_START_FAILED', pluginId: id }] } as const;
	await runtime.sync([{ ...target, backend: failed }], new Map([[id, failed]]));
	check(PluginStatus.Failed);
	assert.equal(current().entryKey, undefined);
	inventory.value = new Map([[id, { ...installed, version: '2.0.0' }]]);
	assert.equal(current().status, PluginStatus.Unavailable);
	// 旧实例不能读取新版的状态。
	assert.equal(self.status, PluginStatus.Starting);
	assert.equal(current().activated, false);
	const next = { ...live, version: '2.0.0' };
	await runtime.sync([{ ...target, version: next.version, backend: next }], new Map([[id, next]]));
	check(PluginStatus.Available);
	assert.equal(current().version, next.version);
	await runtime.close();
	assert.equal(runtime.statuses.size, 0);
});

test('内置应用直接取得已就绪的服务，提供方撤销时收回绑定', { timeout: 5000 }, async (t) => {
	const { runtime } = setup();
	t.after(() => runtime.close());
	const linked = runtime.link({ id: '@test/linked', version: '1.0.0' });
	const ready = gate<AbortSignal>();
	linked.use({ service: ['@test/provider', 'service'] }, ({ plugin, signal }) => {
		assert.equal(plugin.service.read(), 'ready');
		ready.resolve(signal);
	});
	runtime.activateLinked(linked.self.id);
	await runtime.sync([
		fixture('@test/linked', {
			activate() {
				assert.fail('linked identity was replaced');
			},
		}),
		fixture('@test/provider', {
			activate(ctx) {
				ctx.provide('service', { read: () => 'ready' });
				ctx.self.readiness.set({ state: 'ready' });
			},
		}),
	]);
	const signal = await ready.promise;
	assert.equal(signal.aborted, false);
	await runtime.sync([]);
	assert.equal(signal.aborted, true);
	assert.equal(linked.signal.aborted, false);
	await runtime.close();
	assert.equal(linked.signal.aborted, true);
});
