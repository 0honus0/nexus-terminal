import { effectScope, nextTick, shallowRef, type EffectScope } from 'vue';
import { afterEach, expect, it, vi } from 'vitest';
import {
	computeDesktopGridMetrics,
	DesktopApi,
	paginateDesktopPages,
} from '../../../frontend/shell/desktop/desktop-api.js';
import { useDesktopNavigation } from '../../../frontend/shell/desktop/desktop-navigation.js';
import { useDesktopPreload } from '../../../frontend/shell/desktop/desktop-preload.js';
import type { PluginComponentEntry, PluginContextApi } from '../../../frontend/plugin/runtime/plugin-browser-api.js';
import { PluginScope } from '../../../frontend/plugin/runtime/plugin-api.js';
import type { WindowApplication } from '../../../frontend/shell/window/window-api.js';

const layoutKey = 'nexus.desktop.pages';
const scopes: EffectScope[] = [];

function openDesktop() {
	const scope = effectScope();
	scopes.push(scope);
	const log = { report: vi.fn() };
	return { desktop: scope.run(() => new DesktopApi(log))!, log };
}

afterEach(() => {
	for (const scope of scopes.splice(0)) scope.stop();
	localStorage.clear();
});

it('横滑只翻动画布，保留部件和输入框自身的触摸操作', async () => {
	const canvas = document.createElement('div');
	const widget = document.createElement('section');
	widget.className = 'desktop-widget';
	const input = document.createElement('input');
	canvas.append(widget, input);
	const scope = effectScope();
	scopes.push(scope);
	const step = vi.fn();
	let blocked = false;
	scope.run(() => useDesktopNavigation(shallowRef(canvas), () => blocked, step));
	await nextTick();

	function swipe(target: HTMLElement, end = 'touchend', multi = false) {
		function dispatch(type: string, ...xs: number[]) {
			const event = new TouchEvent(type, {
				bubbles: true,
				cancelable: true,
				touches: xs.map((clientX) => ({ clientX, clientY: 30 }) as Touch),
			});
			target.dispatchEvent(event);
			return event;
		}

		dispatch('touchstart', 180);
		if (multi) dispatch('touchstart', 180, 100);
		const move = dispatch('touchmove', 50);
		dispatch(end);
		return move;
	}

	expect(swipe(widget).defaultPrevented).toBe(false);
	expect(swipe(input).defaultPrevented).toBe(false);
	swipe(canvas, 'touchcancel');
	swipe(canvas, 'touchend', true);
	blocked = true;
	swipe(canvas);
	expect(step).not.toHaveBeenCalled();
	blocked = false;
	swipe(canvas);
	expect(step).toHaveBeenCalledExactlyOnceWith(1);
});

it('撤销卡住的预加载后，继续预加载其他桌面应用', async () => {
	vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
	const effects = effectScope();
	const first = new PluginScope(() => {});
	const second = new PluginScope(() => {});
	const stalled = Promise.withResolvers<void>();
	const blocked = vi.fn(() => stalled.promise);
	const next = vi.fn();

	function application(id: string, lifetime: PluginScope, preload: NonNullable<PluginComponentEntry['preload']>) {
		const key = '@test/desktop:applications:' + id;
		return {
			key,

			label: () => id,

			plugin: {
				id,
				key,
				kind: 'applications',
				label: id,
				instance: Symbol(),
				context: {} as PluginContextApi,
				lifetime,
				preload,

				component: () => null,
			},
		} satisfies WindowApplication;
	}

	const initial = application('first', first, blocked);
	const following = application('second', second, next);
	const applications = shallowRef(
		new Map<string, WindowApplication>([
			[initial.key, initial],
			[following.key, following],
		]),
	);
	try {
		effects.run(() =>
			useDesktopPreload(
				() => applications.value,
				() => [...applications.value.keys()],
			),
		);
		await vi.advanceTimersByTimeAsync(1);
		expect(blocked).toHaveBeenCalledOnce();
		expect(next).not.toHaveBeenCalled();
		await first.close();
		applications.value = new Map([[following.key, following]]);
		await nextTick();
		await vi.advanceTimersByTimeAsync(1);
		expect(next).toHaveBeenCalledOnce();
	} finally {
		effects.stop();
		stalled.resolve();
		await Promise.all([first.close(), second.close()]);
		vi.useRealTimers();
	}
});

const emptyProfile = { pages: [{ id: 'home', tiles: [] }], hidden: [], current: 'home' };

it.each([
	['损坏', '{"compact":{}}'],
	['旧分档', JSON.stringify({ compact: emptyProfile, wide: emptyProfile })],
])('%s布局回退到默认桌面，用户编辑后才替换原记录', async (_, invalid) => {
	localStorage.setItem(layoutKey, invalid);
	const { desktop, log } = openDesktop();
	const settings = { key: 'settings', w: 2, h: 1 };
	desktop.ensure('compact', [settings]);
	await nextTick();
	expect(desktop.page('compact').tiles).toEqual([{ ...settings, x: 0, y: 0 }]);
	expect(localStorage.getItem(layoutKey)).toBe(invalid);
	expect(log.report).toHaveBeenCalledWith(expect.objectContaining({ code: 'DESKTOP_STORAGE_UNAVAILABLE' }));

	desktop.addPage('compact');
	desktop.setPinned(settings.key, true);
	await nextTick();
	const reloaded = openDesktop().desktop;
	expect(reloaded.get('compact').pages).toEqual(desktop.get('compact').pages);
	expect(reloaded.page('compact').id).toBe(desktop.page('compact').id);
	expect(reloaded.pins.value).toEqual([settings.key]);
});

it('目标页满时保留全部格位，隐藏卡片和视口分档各自持久化', async () => {
	const { desktop, log } = openDesktop();
	const settings = { key: 'settings', w: 2, h: 1 };
	const fullPage = desktop.page('compact').id;
	desktop.add('compact', { key: 'full', w: 4, h: 6 });
	desktop.addPage('compact');
	const secondPage = desktop.page('compact').id;
	desktop.add('compact', settings);
	expect(desktop.moveTile('compact', settings.key, fullPage)).toBe(false);
	desktop.removePage('compact', secondPage);
	expect(desktop.get('compact').pages).toHaveLength(2);
	expect(desktop.page('compact').tiles[0]?.key).toBe(settings.key);
	expect(log.report).toHaveBeenCalledTimes(2);
	expect(log.report).toHaveBeenLastCalledWith(
		expect.objectContaining({ code: 'DESKTOP_PAGE_FULL', userVisible: true }),
	);

	desktop.remove('compact', settings.key);
	desktop.ensure('wide', [settings]);
	await nextTick();
	const reloaded = openDesktop().desktop;
	reloaded.ensure('compact', [settings]);
	expect(reloaded.page('compact').tiles).toEqual([]);
	expect(reloaded.get('compact').pages.find(({ id }) => id === fullPage)?.tiles[0]?.h).toBe(6);
	expect(reloaded.page('wide').tiles[0]?.key).toBe(settings.key);
});

it('跨页移动能使用第六行，重新打开保留位置', async () => {
	const { desktop } = openDesktop();
	const destination = desktop.page('compact').id;
	desktop.add('compact', { key: 'widget', w: 4, h: 5 });
	desktop.addPage('compact');
	const tile = { key: 'settings', w: 1, h: 1 };
	desktop.add('compact', tile);
	expect(desktop.moveTile('compact', tile.key, destination)).toBe(true);
	await nextTick();
	const page = openDesktop()
		.desktop.get('compact')
		.pages.find(({ id }) => id === destination);
	expect(page?.tiles).toContainEqual({ ...tile, x: 0, y: 5 });
});

it('跨页拖动使用目标格位附近的空位并保留目标页的既有卡片', () => {
	const { desktop } = openDesktop();
	const destination = desktop.page('compact').id;
	const occupied = { key: 'widget', x: 2, y: 2, w: 1, h: 1 };
	desktop.setTiles('compact', destination, [occupied]);
	desktop.addPage('compact');
	const tile = { key: 'settings', w: 2, h: 1 };
	desktop.add('compact', tile);

	expect(desktop.moveTile('compact', tile.key, destination, { x: 2, y: 2 })).toBe(true);
	expect(desktop.page('compact').tiles).toEqual([]);
	expect(desktop.get('compact').pages.find(({ id }) => id === destination)?.tiles).toEqual([
		occupied,
		{ ...tile, x: 2, y: 1 },
	]);
});

it('三档网格行高与列宽联动，短视口做无损溢出分页且保留原始布局', () => {
	const compact = computeDesktopGridMetrics('compact', 350, 760);
	const medium = computeDesktopGridMetrics('medium', 672, 760);
	const wide = computeDesktopGridMetrics('wide', 1336, 760);
	expect(compact).toEqual({ cellHeight: 97, margin: 7, visibleRows: 6 });
	expect(medium).toEqual({ cellHeight: 113, margin: 8, visibleRows: 6 });
	expect(wide).toEqual({ cellHeight: 111, margin: 8, visibleRows: 6 });
	expect(computeDesktopGridMetrics('wide', 1376, 636)).toEqual({ cellHeight: 106, margin: 8, visibleRows: 6 });
	expect(computeDesktopGridMetrics('medium', 792, 330)).toEqual({ cellHeight: 110, margin: 8, visibleRows: 3 });
	expect(computeDesktopGridMetrics('compact', 288, 492)).toEqual({ cellHeight: 82, margin: 7, visibleRows: 6 });

	const short = computeDesktopGridMetrics('compact', 350, 220);
	expect(short).toEqual({ cellHeight: 97, margin: 7, visibleRows: 2 });

	const tiles = [
		{ key: 'a', x: 0, y: 0, w: 1, h: 1 },
		{ key: 'tall', x: 1, y: 0, w: 1, h: 4 },
		{ key: 'b', x: 0, y: 2, w: 2, h: 1 },
		{ key: 'c', x: 0, y: 5, w: 1, h: 1 },
	];
	const pages = [{ id: 'home', tiles }];
	const sliced = paginateDesktopPages(pages, 4, short.visibleRows);
	expect(sliced).toHaveLength(2);
	expect(sliced[0]!.page.tiles).toEqual([
		{ key: 'a', x: 0, y: 0, w: 1, h: 1 },
		{ key: 'tall', x: 1, y: 0, w: 1, h: 2 },
	]);
	expect(sliced[1]!.page.tiles).toEqual([
		{ key: 'b', x: 0, y: 0, w: 2, h: 1 },
		{ key: 'c', x: 2, y: 0, w: 1, h: 1 },
	]);
	expect(tiles[1]!.h).toBe(4);
	expect(tiles[3]!.y).toBe(5);

	const restored = paginateDesktopPages(pages, 4, 6);
	expect(restored).toHaveLength(1);
	expect(restored[0]!.page.tiles).toBe(tiles);
});

it('显示应用时使用 1×1 磁贴，手动加入较宽磁贴时受列数约束', () => {
	const { desktop } = openDesktop();
	desktop.setTileVisible('plugin:a', true);
	for (const profile of ['compact', 'medium', 'wide'] as const) desktop.add(profile, { key: 'plugin:b', w: 6, h: 2 });
	expect(desktop.page('compact').tiles).toEqual([
		{ key: 'plugin:a', x: 0, y: 0, w: 1, h: 1 },
		{ key: 'plugin:b', x: 0, y: 1, w: 4, h: 2 },
	]);
	expect(desktop.page('medium').tiles).toEqual([
		{ key: 'plugin:a', x: 0, y: 0, w: 1, h: 1 },
		{ key: 'plugin:b', x: 0, y: 1, w: 6, h: 2 },
	]);
	expect(desktop.page('wide').tiles).toEqual([
		{ key: 'plugin:a', x: 0, y: 0, w: 1, h: 1 },
		{ key: 'plugin:b', x: 1, y: 0, w: 6, h: 2 },
	]);
});

it('删除一页时若只放得下部分磁贴，保留原页及已有磁贴的位置', async () => {
	const { desktop, log } = openDesktop();
	const original = desktop.page('compact').id;
	desktop.add('compact', { key: 'original', w: 4, h: 5 });
	desktop.addPage('compact');
	const extra = desktop.page('compact').id;
	desktop.add('compact', { key: 'wide', w: 4, h: 1 });
	desktop.add('compact', { key: 'small', w: 1, h: 1 });
	await nextTick();
	const before = localStorage.getItem(layoutKey);
	desktop.removePage('compact', extra);
	await nextTick();
	expect(desktop.get('compact').pages).toEqual(JSON.parse(before!).compact.pages);
	expect(desktop.page('compact').id).toBe(extra);
	expect(localStorage.getItem(layoutKey)).toBe(before);
	expect(log.report).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ code: 'DESKTOP_PAGE_FULL' }));

	desktop.remove('compact', 'original');
	desktop.removePage('compact', extra);
	expect(desktop.page('compact').id).toBe(original);
	expect(desktop.page('compact').tiles.map(({ key }) => key)).toEqual(['wide', 'small']);
});

it('布局只保存稳定键和格位，语言变化不改写布局', async () => {
	const { desktop } = openDesktop();
	const tile = { key: 'builtin:settings', label: 'Settings', w: 1, h: 1 };
	desktop.ensure('compact', [tile]);
	await nextTick();
	const stored = localStorage.getItem(layoutKey)!;
	expect(JSON.parse(stored).compact.pages[0].tiles).toEqual([{ key: tile.key, x: 0, y: 0, w: 1, h: 1 }]);
	const reloaded = openDesktop();
	tile.label = '设置';
	reloaded.desktop.ensure('compact', [tile]);
	await nextTick();
	expect(localStorage.getItem(layoutKey)).toBe(stored);
	expect(reloaded.log.report).not.toHaveBeenCalled();
});

it('固定操作采用菜单的明确意图，并合并另一桌面已写入的工具栏项', async () => {
	const { desktop: first } = openDesktop();
	const { desktop: second } = openDesktop();

	const saved = () => JSON.parse(localStorage.getItem('nexus.desktop.pins') ?? '[]');

	await nextTick();
	first.setPinned('settings', true);
	expect(saved()).toEqual(['settings']);
	second.setPinned('logs', true);
	expect(saved()).toEqual(['settings', 'logs']);
	second.setPinned('settings', true);
	expect(saved()).toEqual(['settings', 'logs']);
	first.setPinned('settings', false);
	second.setPinned('settings', false);
	expect(saved()).toEqual(['logs']);
});

it('自动删去卸载项时保留另一页面新固定的项，以及停用但未卸载的项', async () => {
	const key = 'nexus.desktop.pins';
	localStorage.setItem(key, JSON.stringify(['uninstalled', 'disabled']));
	const { desktop: first } = openDesktop();
	const { desktop: second } = openDesktop();
	await nextTick();
	first.setPinned('new', true);
	second.pruneTiles((value) =>
		value === 'uninstalled' ? 'uninstalled' : value === 'disabled' ? 'disabled' : undefined,
	);
	expect(JSON.parse(localStorage.getItem(key) ?? '[]')).toEqual(['disabled', 'new']);
	expect(second.pins.value).toEqual(['disabled', 'new']);
});

it('损坏或暂不可读的工具栏存储不影响当前页面执行明确固定操作', async () => {
	const key = 'nexus.desktop.pins';
	localStorage.setItem(key, JSON.stringify(['settings']));
	const { desktop } = openDesktop();
	await nextTick();
	localStorage.setItem(key, '{"unexpected":true}');
	desktop.setPinned('logs', true);
	expect(JSON.parse(localStorage.getItem(key) ?? '[]')).toEqual(['settings', 'logs']);
	const get = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
		throw new DOMException('Unavailable', 'SecurityError');
	});
	try {
		desktop.setPinned('settings', false);
		expect(desktop.pins.value).toEqual(['logs']);
	} finally {
		get.mockRestore();
	}
});

it('不同宽度的桌面各自保存时保留已经提交的另一分档，失效操作不会写盘', async () => {
	localStorage.setItem(
		layoutKey,
		JSON.stringify({ wide: emptyProfile, medium: emptyProfile, compact: emptyProfile }),
	);
	const { desktop: wide } = openDesktop();
	const { desktop: medium } = openDesktop();
	await nextTick();
	wide.addPage('wide');
	await nextTick();
	const savedWide = localStorage.getItem(layoutKey);
	medium.setTiles('medium', 'home', [{ key: 'bad', x: 0, y: 6, w: 1, h: 1 }]);
	await nextTick();
	expect(localStorage.getItem(layoutKey)).toBe(savedWide);
	medium.addPage('medium');
	await nextTick();
	const { desktop: reopened } = openDesktop();
	expect(reopened.get('wide').pages).toEqual(wide.get('wide').pages);
	expect(reopened.get('medium').pages).toEqual(medium.get('medium').pages);
	expect(reopened.get('compact')).toEqual(emptyProfile);
	expect(medium.get('wide')).toEqual(emptyProfile);
});

it('编辑期间存储变为无效时，自动排布不抹除原始数据，明确编辑可以恢复已知布局', async () => {
	localStorage.setItem(
		layoutKey,
		JSON.stringify({ wide: emptyProfile, medium: emptyProfile, compact: emptyProfile }),
	);
	const { desktop } = openDesktop();
	await nextTick();
	const invalid = '{"medium":{"pages":"not a grid"}}';
	localStorage.setItem(layoutKey, invalid);
	desktop.ensure('compact', [{ key: 'new', w: 2, h: 1 }]);
	await nextTick();
	expect(localStorage.getItem(layoutKey)).toBe(invalid);
	desktop.addPage('medium');
	await nextTick();
	const { desktop: reopened } = openDesktop();
	expect(reopened.get('medium').pages).toHaveLength(2);
	expect(reopened.get('compact').pages[0]?.tiles[0]?.key).toBe('new');
});
