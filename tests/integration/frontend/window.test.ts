import { afterEach, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { defineComponent, effectScope, h, nextTick, shallowRef } from 'vue';
import {
	LayoutProfileSchema,
	resolveLayoutProfile,
	useVisibleViewport,
} from '../../../frontend/platform/viewport/viewport-api.js';
import { PluginScope } from '../../../frontend/plugin/runtime/plugin-api.js';
import type { PluginContextApi } from '../../../frontend/plugin/runtime/plugin-browser-api.js';
import { createI18n } from 'vue-i18n';
import { useDismissLayer } from '../../../frontend/ui/interaction/ui-dismiss-layer-api.js';
import { appMessages } from '../../../frontend/bootstrap/app-messages.js';
import { WindowApi, WindowLayer, type WindowApplication } from '../../../frontend/desktop/window/window-api.js';
import { WindowChrome } from '../../../frontend/desktop/window/window-chrome.js';

const settings: WindowApplication = {
	key: 'settings',

	label: () => 'Settings',
};
const logs: WindowApplication = {
	key: 'logs',

	label: () => 'Logs',
};

afterEach(() => localStorage.clear());

it('reaches every minimized window from a single dock entry and skips closing windows', () => {
	const scope = effectScope();
	const windows = scope.run(() => new WindowApi({ report: vi.fn() }, () => false))!;
	const app = { ...logs, multipleWindows: true };
	try {
		const first = windows.open(app)!;
		const second = windows.open(app)!;
		const third = windows.open(app)!;
		for (const item of windows.items.value) item.minimized = true;
		windows.toggle(app);
		expect(windows.active.value).toBe(third);
		windows.toggle(app);
		expect(windows.active.value).toBe(first);
		windows.toggle(app);
		expect(windows.active.value).toBe(second);
		third.closing = true;
		windows.toggle(app);
		expect(windows.active.value).toBe(first);
		second.closing = true;
		windows.toggle(app);
		expect(windows.active.value).toBeUndefined();
		windows.toggle(app);
		expect(windows.active.value).toBe(first);
	} finally {
		scope.stop();
	}
});

it.each([
	[0, 'compact'],
	[639.99, 'compact'],
	[640, 'medium'],
	[1199.99, 'medium'],
	[1200, 'wide'],
])('classifies the layout at %s CSS pixels', (width, expected) => {
	const scope = effectScope();
	try {
		const windows = scope.run(() => new WindowApi({ report: vi.fn() }, () => false))!;
		if (width > 0) windows.resize(width, 900);
		expect(windows.profile.value).toBe(LayoutProfileSchema.parse(expected));
		expect(resolveLayoutProfile(width)).toBe(expected);
	} finally {
		scope.stop();
	}
});

it('keeps an existing window focused and ignores a late exit from its previous instance', () => {
	const scope = effectScope();
	const windows = scope.run(() => new WindowApi({ report: vi.fn() }, () => false))!;
	try {
		windows.resize(1440, 900);
		const first = windows.open(settings)!;
		const other = windows.open(logs)!;
		expect(windows.active.value).toBe(other);
		expect(windows.open(settings)).toBe(first);
		expect(windows.active.value).toBe(first);
		windows.requestClose(first);
		expect(windows.active.value).toBe(other);
		const next = windows.open(settings)!;
		windows.finishExit(first);
		expect(next.id).not.toBe(first.id);
		expect(windows.items.value).toEqual([other, next]);
		expect(windows.active.value).toBe(next);
	} finally {
		windows.close();
		scope.stop();
	}
});

it('waits for the old view to drain before reattaching a window whose dependency recovers', async () => {
	const scope = effectScope();
	const owner = new PluginScope(() => {});
	let blocked = false;
	const windows = scope.run(() => new WindowApi({ report: vi.fn() }, () => blocked))!;
	const released = Promise.withResolvers<void>();
	const application: WindowApplication = {
		key: '@test/window:applications:daily',

		label: () => 'Daily',

		plugin: {
			id: 'daily',
			key: '@test/window:applications:daily',
			kind: 'applications',
			label: 'Daily',
			instance: Symbol(),
			lifetime: owner,
			context: { self: { id: '@test/window' } } as PluginContextApi,

			component: () => null,
		},
	};
	try {
		windows.resize(1440, 900);
		const item = windows.open(application)!;
		const old = item.pluginView!.api;
		old.onDispose(() => released.promise);
		old.maximize();
		blocked = true;
		windows.syncPluginViews();
		expect(old.signal.aborted).toBe(true);
		blocked = false;
		windows.syncPluginViews();
		expect(item.pluginView).toBeUndefined();
		released.resolve();
		await flushPromises();
		const current = item.pluginView?.api;
		expect(current).toBeDefined();
		expect(current).not.toBe(old);
		expect(current?.state.value).toEqual({ compact: false, focused: true, mode: 'maximized' });
		windows.resize(639, 390);
		expect(current?.state.value).toEqual({ compact: true, focused: true, mode: 'maximized' });
		current?.restore();
		expect(current?.state.value).toEqual({ compact: true, focused: true, mode: 'normal' });
		// 安全区缩小内容宽度时分档仍按完整视口计算。
		windows.resize(612, 390, resolveLayoutProfile(640));
		expect(current?.state.value.compact).toBe(false);
		for (const width of [699, 700]) {
			windows.resize(width, 390);
			expect(current?.state.value.compact).toBe(false);
		}
		expect(windows.items.value).toEqual([item]);
		// 依赖重连后由新视图协商关闭，旧视图命令失效。宿主和插件同时请求只检查一次。
		old.minimize();
		expect(windows.active.value).toBe(item);
		const veto = vi.fn();
		const removeVeto = current!.onBeforeClose((event) => {
			veto();
			event.preventDefault();
		});
		windows.requestClose(item);
		expect(await current!.requestClose()).toBe(false);
		expect(veto).toHaveBeenCalledOnce();
		expect(current!.signal.aborted).toBe(false);
		expect(windows.active.value).toBe(item);
		removeVeto();
		expect(await current!.requestClose()).toBe(true);
		expect(current!.signal.aborted).toBe(true);
		windows.finishExit(item);
		expect(windows.items.value).toHaveLength(0);
	} finally {
		released.resolve();
		windows.close();
		await owner.close();
		scope.stop();
	}
});

it('a pending title action does not repeat or block other actions, and withdrawn entries cannot run', async () => {
	const scope = new PluginScope(() => {});
	const report = vi.fn();
	const chrome = new WindowChrome(scope, { report });
	const gate = Promise.withResolvers<void>();
	const items = shallowRef([
		{ id: 'save', label: 'Save' },
		{ id: 'copy', label: 'Copy' },
	]);
	const selected = vi.fn((id: string) => (id === 'save' ? gate.promise : undefined));
	try {
		const release = chrome.registerActions({ items, onSelect: selected });
		const { registration } = chrome.actions.value[0]!;
		chrome.action(registration, 'save');
		chrome.action(registration, 'save');
		chrome.action(registration, 'copy');
		expect(selected.mock.calls).toEqual([
			['save', undefined],
			['copy', undefined],
		]);
		expect(chrome.actions.value[0]?.busy).toBe(true);
		items.value = [{ id: 'save', label: 'Save' }];
		chrome.action(registration, 'copy');
		release();
		chrome.action(registration, 'save');
		expect(selected).toHaveBeenCalledTimes(2);
		await scope.close();
		gate.reject(new Error('late response'));
		await nextTick();
		expect(chrome.actions.value).toEqual([]);
		expect(report).not.toHaveBeenCalled();
	} finally {
		gate.resolve();
		await scope.close();
	}
});

it('窗口开始关闭后不再读取插件动作', async () => {
	const scope = new PluginScope(() => {});
	const chrome = new WindowChrome(scope, { report: vi.fn() });
	const read = vi.fn(() => [{ id: 'save', label: 'Save' }]);
	const onSelect = vi.fn();
	chrome.registerActions({ items: read, onSelect });
	const { registration } = chrome.actions.value[0]!;
	scope.abort();
	chrome.action(registration, 'save');
	expect(chrome.actions.value).toEqual([]);
	expect(read).toHaveBeenCalledTimes(1);
	expect(onSelect).not.toHaveBeenCalled();
	await scope.close();
});

it('读取标签时关闭窗口，不再执行原标签的动作', async () => {
	const scope = new PluginScope(() => {});
	const chrome = new WindowChrome(scope, { report: vi.fn() });
	const onSelect = vi.fn();
	let closing = false;
	chrome.registerTabs({
		activeId: 'one',

		items() {
			if (closing) scope.abort();
			return [{ id: 'one', label: 'One' }];
		},

		onSelect,
	});
	const registration = chrome.tabs.value!.id;
	closing = true;
	chrome.tab(registration, 'select', 'one');
	expect(chrome.tabs.value).toBeUndefined();
	expect(onSelect).not.toHaveBeenCalled();
	await scope.close();
});

it('读取动作列表时撤销登记，不再执行本次选择', async () => {
	const scope = new PluginScope(() => {});
	const chrome = new WindowChrome(scope, { report: vi.fn() });
	const onSelect = vi.fn();
	let withdrawn = false;
	const release = chrome.registerActions({
		items() {
			if (withdrawn) release();
			return [{ id: 'save', label: 'Save' }];
		},

		onSelect,
	});
	const { registration } = chrome.actions.value[0]!;
	withdrawn = true;
	chrome.action(registration, 'save');
	expect(chrome.actions.value).toEqual([]);
	expect(onSelect).not.toHaveBeenCalled();
	await scope.close();
});

it('手机桌面按窗口标识恢复最小化的实例', () => {
	const scope = effectScope();
	const windows = scope.run(() => new WindowApi({ report: vi.fn() }, () => false))!;
	windows.resize(320, 640);
	try {
		const app = { ...logs, multipleWindows: true };
		const first = windows.open(app)!;
		const next = windows.open(app)!;
		for (const item of windows.items.value) item.minimized = true;
		windows.focus(first);
		expect(windows.active.value).toBe(first);
		expect(next.minimized).toBe(true);
		windows.focus(next);
		expect(windows.active.value).toBe(next);
	} finally {
		windows.close();
		scope.stop();
	}
});

it('紧凑窗口保留最小化和关闭，返回先退出前台详情和已有最大化状态', async () => {
	const scope = effectScope();
	const log = { report: vi.fn() };
	const windows = scope.run(() => new WindowApi(log, () => false))!;
	windows.resize(320, 640);
	const background = windows.open(settings)!;
	const front = windows.open(logs)!;
	const dismissed = vi.fn();
	const overlay = shallowRef(true);
	const closeOverlay = vi.fn(() => true);
	const Detail = defineComponent({
		setup() {
			const open = shallowRef(true);
			useDismissLayer(() => overlay.value, closeOverlay, 'overlay');
			useDismissLayer(
				() => open.value,
				() => {
					open.value = false;
					dismissed();
					return true;
				},
			);
			return () => h('input');
		},
	});
	const layer = mount(WindowLayer, {
		attachTo: document.body,
		props: { windows, log, profile: 'compact', escapeAction: 'minimize' },
		slots: { default: Detail },
		global: { plugins: [createI18n({ legacy: false, locale: 'en', messages: appMessages })] },
	});
	try {
		const first = layer.get('[data-window-id="1"]');
		const second = layer.get('[data-window-id="2"]');
		expect(first.attributes()).toHaveProperty('inert');
		expect(second.findAll('.application-window__controls button')).toHaveLength(2);
		front.maximized = true;
		expect(front.maximized).toBe(true);
		await second.trigger('keydown', { key: 'Escape' });
		expect(closeOverlay).not.toHaveBeenCalled();
		expect(dismissed).not.toHaveBeenCalled();
		overlay.value = false;
		await second.trigger('keydown', { key: 'Escape' });
		expect(dismissed).toHaveBeenCalledTimes(1);
		expect(front.maximized).toBe(true);
		expect(background.dismissLayers?.value).toHaveLength(1);
		await second.trigger('keydown', { key: 'Escape' });
		expect(front.maximized).toBe(false);
		expect(front.minimized).toBe(false);
		await second.trigger('keydown', { key: 'Escape' });
		expect(front.minimized).toBe(true);
		expect(windows.active.value).toBe(background);
	} finally {
		layer.unmount();
		windows.close();
		scope.stop();
	}
});

it('只补偿实际键盘遮挡，不重复缩小布局视口，缩放时和卸载后忽略位移', async () => {
	const scope = effectScope();
	const viewport = Object.assign(new EventTarget(), { height: 480, scale: 1, offsetTop: 20 });
	vi.stubGlobal('visualViewport', viewport);
	vi.stubGlobal('innerHeight', 800);
	try {
		const { viewportTop, viewportBottom } = scope.run(useVisibleViewport)!;
		await nextTick();
		expect([viewportTop.value, viewportBottom.value]).toEqual([20, 300]);
		viewport.scale = 1.5;
		viewport.dispatchEvent(new Event('resize'));
		expect([viewportTop.value, viewportBottom.value]).toEqual([0, 0]);
		viewport.scale = 1;
		viewport.height = 800;
		viewport.offsetTop = 0;
		viewport.dispatchEvent(new Event('resize'));
		expect([viewportTop.value, viewportBottom.value]).toEqual([0, 0]);
		viewport.height = 500;
		viewport.offsetTop = 30;
		viewport.dispatchEvent(new Event('scroll'));
		expect([viewportTop.value, viewportBottom.value]).toEqual([30, 270]);
		scope.stop();
		viewport.offsetTop = 0;
		viewport.dispatchEvent(new Event('scroll'));
		expect([viewportTop.value, viewportBottom.value]).toEqual([30, 270]);
	} finally {
		scope.stop();
		vi.unstubAllGlobals();
	}
});

it('重新分档时未保存的同尺寸窗口保持错开，显式保存的位置不被覆盖', () => {
	const scope = effectScope();
	const windows = scope.run(() => new WindowApi({ report: vi.fn() }, () => false))!;
	try {
		windows.resize(1440, 900);
		const first = windows.open(settings)!;
		const second = windows.open(logs)!;
		const original = [first.bounds, second.bounds];
		windows.resize(1199, 900);
		expect(windows.visibleBounds(first)).not.toEqual(windows.visibleBounds(second));
		windows.updateBounds(first, { x: 10, y: 60, width: 500, height: 400 });
		windows.saveBounds(first);
		const saved = first.bounds;
		windows.resize(639, 900);
		expect(windows.visibleBounds(first)).toEqual(windows.visibleBounds(second));
		windows.resize(1440, 900);
		expect([first.bounds, second.bounds]).toEqual(original);
		windows.resize(1199, 900);
		expect(first.bounds).toEqual(saved);
		expect(windows.active.value).toBe(second);
	} finally {
		windows.close();
		scope.stop();
	}
});

it('分档切换提交原分档的拖动，迟到的结束和普通关闭不覆盖其他页面的记录', () => {
	const key = 'nexus.windows.bounds';
	const scope = effectScope();
	const windows = scope.run(() => new WindowApi({ report: vi.fn() }, () => false))!;
	try {
		windows.resize(1440, 900);
		const item = windows.open(settings)!;
		const resized = { x: 100, y: 50, width: 720, height: 480 };
		windows.updateBounds(item, resized);
		expect(localStorage.getItem(key)).toBeNull();
		windows.resize(1000, 800);
		expect(JSON.parse(localStorage.getItem(key)!)).toEqual({ wide: { settings: resized } });
		const other = { wide: { settings: resized }, medium: { settings: { ...resized, width: 640 } } };
		localStorage.setItem(key, JSON.stringify(other));
		windows.saveBounds(item);
		windows.requestClose(item);
		windows.finishExit(item);
		expect(JSON.parse(localStorage.getItem(key)!)).toEqual(other);
	} finally {
		windows.close();
		scope.stop();
	}
});

it('顺序保存窗口边界只替换本次的分档和应用，不覆盖另一会话已经提交的位置', async () => {
	const key = 'nexus.windows.bounds';
	const medium = { x: 24, y: 30, width: 550, height: 400 };
	localStorage.setItem(key, JSON.stringify({ medium: { logs: medium } }));
	const scopeA = effectScope();
	const scopeB = effectScope();
	const a = scopeA.run(() => new WindowApi({ report: vi.fn() }, () => false))!;
	const b = scopeB.run(() => new WindowApi({ report: vi.fn() }, () => false))!;
	try {
		a.resize(1440, 900);
		b.resize(1440, 900);
		const settingsA = a.open(settings)!;
		const logsB = b.open(logs)!;
		const settingsB = b.open(settings)!;
		const originalSettingsB = settingsB.bounds;
		// Both views finished initial storage hydration before the user edits them.
		await nextTick();
		a.resizeFromCorner(settingsA, 16, 0);
		await nextTick();
		expect(JSON.parse(localStorage.getItem(key)!).wide.settings).toEqual(settingsA.bounds);
		b.resizeFromCorner(logsB, 0, 32);
		await nextTick();
		expect(JSON.parse(localStorage.getItem(key) ?? 'null')).toEqual({
			medium: { logs: medium },
			wide: { settings: settingsA.bounds, logs: logsB.bounds },
		});
		expect(settingsB.bounds).toEqual(originalSettingsB);

		// The latest explicit edit of the same window kind wins without losing another kind.
		b.resizeFromCorner(settingsB, 48, 0);
		await nextTick();
		expect(JSON.parse(localStorage.getItem(key) ?? 'null')).toEqual({
			medium: { logs: medium },
			wide: { settings: settingsB.bounds, logs: logsB.bounds },
		});
		expect(settingsA.bounds).not.toEqual(settingsB.bounds);

		const reopened = scopeA.run(() => new WindowApi({ report: vi.fn() }, () => false))!;
		try {
			reopened.resize(1440, 900);
			expect(reopened.open(settings)?.bounds).toEqual(settingsB.bounds);
			reopened.resize(1000, 900);
			expect(reopened.open(logs)?.bounds).toEqual(medium);
		} finally {
			reopened.close();
		}
	} finally {
		a.close();
		b.close();
		scopeA.stop();
		scopeB.stop();
	}
});

it('无效或暂不可读的窗口快照不阻止当前窗口调整，并保留已知分档', async () => {
	const key = 'nexus.windows.bounds';
	const medium = { x: 24, y: 30, width: 550, height: 400 };
	localStorage.setItem(key, JSON.stringify({ medium: { logs: medium } }));
	const scope = effectScope();
	const windows = scope.run(() => new WindowApi({ report: vi.fn() }, () => false))!;
	try {
		windows.resize(1440, 900);
		const item = windows.open(settings)!;
		localStorage.setItem(key, 'invalid');
		const initial = windows.visibleBounds(item);
		windows.resizeFromCorner(item, 16, 0);
		await nextTick();
		expect(item.bounds.width).toBe(initial.width + 16);
		expect(JSON.parse(localStorage.getItem(key) ?? 'null')).toEqual({
			medium: { logs: medium },
			wide: { settings: item.bounds },
		});

		const read = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
			throw new DOMException('Unavailable', 'SecurityError');
		});
		try {
			windows.resizeFromCorner(item, 16, 0);
			await nextTick();
			expect(item.bounds.width).toBe(initial.width + 32);
		} finally {
			read.mockRestore();
		}
	} finally {
		windows.close();
		scope.stop();
	}
});
