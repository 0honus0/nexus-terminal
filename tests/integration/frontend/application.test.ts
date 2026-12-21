import { register as registerMarketplace } from '../../../frontend/app/marketplace/module-api.js';
import { describe, expect, it, vi } from 'vitest';
import { effectScope, h, shallowRef, onScopeDispose } from 'vue';
import type { BindApplication, BuiltinContext } from '../../../frontend/hostapi/app-api.js';
import { DesktopApi } from '../../../frontend/desktop/home/desktop-api.js';
import { PluginInventoryApi } from '../../../frontend/plugin/registry/plugin-inventory-api.js';
import { Application } from '../../../frontend/bootstrap/application.js';
import { registerModules } from '../../../frontend/bootstrap/modules.js';

const emptyInventory = {
	async read() {
		return { revision: 'empty', items: [] };
	},

	subscribe() {
		return () => {};
	},
};

describe('应用登记和生命周期', () => {
	it('安装清单来源只能登记一次，缺失时在会话开始前回滚', async () => {
		const missing = new Application();
		await expect(missing.start()).rejects.toThrow('MISSING_INVENTORY_PROVIDER');
		await missing.close();
		const duplicate = new Application();
		try {
			registerMarketplace(duplicate);
			expect(() =>
				duplicate.use({
					id: 'another-source',

					register({ host }) {
						host.plugins.registerInventory(emptyInventory);
					},
				}),
			).toThrow('DUPLICATE_INVENTORY_PROVIDER');
		} finally {
			await duplicate.close();
		}
	});

	it('内置实例使用各自的 SDK 客户端，关闭时撤销', async () => {
		const app = new Application();
		const contexts: BuiltinContext[] = [];
		try {
			for (const id of ['@first/sample', '@second/sample'])
				app.use({
					id,

					register(ctx) {
						contexts.push(ctx);
					},
				});
			expect(contexts[0].app).not.toBe(contexts[1].app);
			for (const ctx of contexts) {
				const path = '/api/plugins/' + encodeURIComponent(ctx.self.id) + '/data';
				expect(new URL(ctx.app.http.url('/data')).pathname).toBe(path);
				expect(new URL(ctx.app.ws.url('/data')).pathname).toBe(path);
				expect(ctx.host.session).not.toHaveProperty('state');
				expect(ctx).not.toHaveProperty('windows');
			}
		} finally {
			await app.close();
		}
		for (const ctx of contexts) {
			expect(ctx.signal.aborted).toBe(true);
			expect(() => ctx.app.http.url('data')).toThrow();
			expect(() => ctx.app.ws.url('data')).toThrow();
		}
	});

	it('各宿主从入口自动发现应用，重复登记只影响当前宿主', async () => {
		const first = new Application();
		const second = new Application();
		try {
			const firstRegister = vi.spyOn(first, 'use');
			const secondRegister = vi.spyOn(second, 'use');
			registerModules(first);
			registerModules(second);
			const ids = firstRegister.mock.calls.map(([{ id }]) => id).sort();
			expect(ids.length).toBeGreaterThan(0);
			expect(new Set(ids).size).toBe(ids.length);
			expect(secondRegister.mock.calls.map(([{ id }]) => id).sort()).toEqual(ids);
			expect(() => first.use({ id: ids[0] })).toThrow('APP_MODULE_DUPLICATE');
			expect(() => first.use({ id: ' ' })).toThrow('APP_MODULE_ID_REQUIRED');
			expect(first.context.plugins).not.toBe(second.context.plugins);
			await first.close();
			expect(second.context.signal.aborted).toBe(false);
		} finally {
			await Promise.all([first.close(), second.close()]);
		}
	});

	it('启动失败只停止已启动的模块，所有登记作用域都会逆序释放', async () => {
		const app = new Application();
		const events: string[] = [];
		for (const id of ['first', 'second', 'broken', 'late'])
			app.use({
				id,

				register() {
					onScopeDispose(() => events.push('release ' + id));
				},

				start() {
					events.push('start ' + id);
					if (id === 'broken') throw new Error('failure');
				},

				stop() {
					events.push('stop ' + id);
				},
			});
		const starting = app.start();
		expect(app.start()).toBe(starting);
		await expect(starting).rejects.toThrow('failure');
		await app.close();
		expect(events).toEqual([
			'start first',
			'start second',
			'start broken',
			'release late',
			'release broken',
			'stop second',
			'release second',
			'stop first',
			'release first',
		]);
	});

	it('关闭会取消并等待异步启动，完成后只释放一次', async () => {
		const app = new Application();
		const entered = Promise.withResolvers<void>();
		const gate = Promise.withResolvers<void>();
		const stop = vi.fn();
		app.use({
			id: 'pending',

			async start() {
				entered.resolve();
				await gate.promise;
			},

			stop,
		});
		const starting = app.start();
		await entered.promise;
		const closed = app.close();
		expect(app.context.signal.aborted).toBe(true);
		expect(app.close()).toBe(closed);
		expect(stop).not.toHaveBeenCalled();
		gate.resolve();
		await expect(starting).rejects.toMatchObject({ name: 'AbortError' });
		await closed;
		expect(stop).toHaveBeenCalledTimes(1);
	});
});

it('会话内的同步、异步与清理失败只影响本模块，重新登录会创建独立作用域', async () => {
	const app = new Application();
	const events: string[] = [];
	const signals = new Map<string, AbortSignal>();
	registerMarketplace(app);
	let loggedIn = true;
	vi.stubGlobal(
		'WebSocket',
		class {
			close() {}
		},
	);
	vi.stubGlobal('fetch', async (url: string) =>
		Response.json(
			String(url).includes('/auth/')
				? { initialized: true, account: loggedIn ? { id: 'owner', username: 'fixture' } : null, methods: [] }
				: String(url).endsWith('/manager/plugins')
					? { revision: 'empty', items: [] }
					: { items: [] },
		),
	);
	const log = vi.spyOn(app.context.log, 'report').mockImplementation(() => {});
	try {
		for (const id of ['first', 'broken', 'async', 'late'])
			app.use({
				id,

				onSession(_, signal) {
					signals.set(id, signal);
					events.push('enter ' + id);
					onScopeDispose(() => {
						events.push('release ' + id);
						if (id === 'broken') throw Error('cleanup');
					});
					if (id === 'broken') throw Error('sync');
					if (id === 'async') return Promise.reject(Error('async'));
				},
			});
		await app.start();
		expect(events).toEqual([
			'enter first',
			'enter broken',
			'release broken',
			'enter async',
			'enter late',
			'release async',
		]);
		expect(signals.get('first')?.aborted).toBe(false);
		expect(signals.get('async')?.aborted).toBe(true);
		expect(log).toHaveBeenCalledWith(
			expect.objectContaining({ code: 'APP_MODULE_SESSION_FAILED', pluginId: 'broken' }),
		);
		loggedIn = false;
		await app.context.auth.reconcileSession(app.context.signal);
		expect(signals.get('late')?.aborted).toBe(true);
		loggedIn = true;
		await app.context.auth.reconcileSession(app.context.signal);
		expect(signals.get('late')?.aborted).toBe(false);
		await app.close();
		expect(events.filter((event) => event === 'release first')).toHaveLength(2);
	} finally {
		await app.close();
		vi.unstubAllGlobals();
		log.mockRestore();
	}
});

it('桌面逐项重试和隔离绑定，保留顺序、动态尺寸和同一模块身份', async () => {
	vi.useFakeTimers();
	const app = new Application();
	const log = vi.spyOn(app.context.log, 'report').mockImplementation(() => {});
	const released: string[] = [];
	const scope = effectScope();
	let width = 300;

	const bind: BindApplication = ({ key }, register) => {
		onScopeDispose(() => released.push(key));
		register({
			label: () => key,

			description: () => key,

			tile: () => h('div'),

			window: () => h('div'),

			get size() {
				return { width, height: 100 };
			},
		});
		if (key === 'builtin:broken') throw Error('binding');
	};

	const success = vi.fn(async () => ({ default: bind }));
	const fail = vi.fn(async () => {
		throw Error('network');
	});
	const recover = vi.fn(async () => ({ default: bind })).mockRejectedValueOnce(Error('network'));
	try {
		for (const [id, order, load] of [
			['late', 40, success],
			['missing', 20, fail],
			['broken', 30, success],
			['first', 10, recover],
		] as const)
			app.use({ id, desktop: { order, load } });
		const { applications, log: logger, preferences, signal } = app.context;
		const pending = Promise.all([applications.preload(), applications.preload()]);
		await vi.advanceTimersByTimeAsync(310);
		await pending;
		expect(success).toHaveBeenCalledTimes(2);
		expect(recover).toHaveBeenCalledTimes(2);
		expect(fail).toHaveBeenCalledTimes(2);
		const result = scope.run(() =>
			applications.bind({
				desktop: new DesktopApi(logger, preferences, { revision: 0, layout: null }),
				inventory: new PluginInventoryApi(signal, logger, emptyInventory),
				icons: shallowRef(new Map()),
				blocked: shallowRef(new Set<string>()),
				hostVersion: '1',
			}),
		)!;
		expect([...result.entries.keys()]).toEqual(['builtin:first', 'builtin:late']);
		width = 500;
		expect(result.builtins[0].size?.width).toBe(500);
		expect(released).toEqual(['builtin:broken']);
		expect(log).toHaveBeenCalledWith(
			expect.objectContaining({ pluginId: 'missing', code: 'APP_MODULE_LOAD_FAILED' }),
		);
		const retry = applications.preload();
		await vi.advanceTimersByTimeAsync(310);
		await retry;
		expect(success).toHaveBeenCalledTimes(2);
		expect(fail).toHaveBeenCalledTimes(4);
		scope.stop();
		expect(released).toEqual(['builtin:broken', 'builtin:first', 'builtin:late']);
	} finally {
		scope.stop();
		await app.close();
		log.mockRestore();
		vi.useRealTimers();
	}
});

it('慢视图迟到时只绑定到当前桌面，按声明顺序补入且不重复加载', async () => {
	vi.useFakeTimers();
	const app = new Application();
	const first = effectScope();
	const current = effectScope();
	const released: string[] = [];
	const delayed = Promise.withResolvers<{ default: BindApplication }>();
	const load = vi.fn(() => delayed.promise);

	const bind: BindApplication = ({ key }, register) => {
		onScopeDispose(() => released.push(key));
		register({
			label: () => key,

			description: () => key,

			tile: () => h('div'),

			window: () => h('div'),
		});
	};

	try {
		app.use({ id: 'slow', desktop: { order: 10, load } });
		app.use({
			id: 'fast',
			desktop: {
				order: 20,

				load: async () => ({ default: bind }),
			},
		});
		const { applications, log, preferences, signal } = app.context;

		const mount = () =>
			applications.bind({
				desktop: new DesktopApi(log, preferences, { revision: 0, layout: null }),
				inventory: new PluginInventoryApi(signal, log, emptyInventory),
				icons: shallowRef(new Map()),
				blocked: shallowRef(new Set<string>()),
				hostVersion: '1',
			});

		const loading = applications.preload();
		const previous = first.run(mount)!;
		await vi.advanceTimersByTimeAsync(6000);
		expect([...previous.entries.keys()]).toEqual(['builtin:fast']);
		first.stop();
		const active = current.run(mount)!;
		delayed.resolve({ default: bind });
		await loading;
		expect([...previous.entries.keys()]).toEqual(['builtin:fast']);
		expect(active.builtins.map(({ key }) => key)).toEqual(['builtin:slow', 'builtin:fast']);
		expect(active.entries.get('builtin:slow')).toBe(active.builtins[0]);
		expect(load).toHaveBeenCalledTimes(1);
		current.stop();
		expect(released.sort()).toEqual(['builtin:fast', 'builtin:fast', 'builtin:slow']);
	} finally {
		first.stop();
		current.stop();
		await app.close();
		vi.useRealTimers();
	}
});
