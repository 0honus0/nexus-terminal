import { effectScope, nextTick, shallowRef, type EffectScope } from 'vue';
import { afterEach, expect, it, vi } from 'vitest';
import {
	computeDesktopGridMetrics,
	DesktopApi,
	paginateDesktopPages,
} from '../../../src/desktop/browser/desktop-api.js';
import { useDesktopPreload } from '../../../src/desktop/browser/desktop-preload.js';
import type { PluginComponentEntry, PluginContextApi } from '../../../src/plugin/plugin-api.browser.js';
import { PluginScope } from '../../../src/plugin/plugin-api.js';
import type { WindowApplication } from '../../../src/window/browser/window-api.js';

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
	const settings = { key: 'settings', label: 'Settings', w: 2, h: 1 };
	desktop.ensure('compact', [settings]);
	await nextTick();
	expect(desktop.page('compact').tiles).toEqual([{ ...settings, x: 0, y: 0 }]);
	expect(localStorage.getItem(layoutKey)).toBe(invalid);
	expect(log.report).toHaveBeenCalledWith(expect.objectContaining({ code: 'DESKTOP_STORAGE_UNAVAILABLE' }));

	desktop.addPage('compact');
	desktop.togglePin(settings.key);
	await nextTick();
	const reloaded = openDesktop().desktop;
	expect(reloaded.get('compact').pages).toEqual(desktop.get('compact').pages);
	expect(reloaded.page('compact').id).toBe(desktop.page('compact').id);
	expect(reloaded.pins.value).toEqual([settings.key]);
});

it('目标页满时保留全部格位，隐藏卡片和视口分档各自持久化', async () => {
	const { desktop, log } = openDesktop();
	const settings = { key: 'settings', label: 'Settings', w: 2, h: 1 };
	const fullPage = desktop.page('compact').id;
	desktop.add('compact', { key: 'full', label: 'Full', w: 4, h: 6 });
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
	desktop.add('compact', { key: 'widget', label: 'Widget', w: 4, h: 5 });
	desktop.addPage('compact');
	const tile = { key: 'settings', label: 'Settings', w: 1, h: 1 };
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
	const occupied = { key: 'widget', label: 'Widget', x: 2, y: 2, w: 1, h: 1 };
	desktop.setTiles('compact', destination, [occupied]);
	desktop.addPage('compact');
	const tile = { key: 'settings', label: 'Settings', w: 2, h: 1 };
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
		{ key: 'a', label: 'A', x: 0, y: 0, w: 1, h: 1 },
		{ key: 'tall', label: 'Tall', x: 1, y: 0, w: 1, h: 4 },
		{ key: 'b', label: 'B', x: 0, y: 2, w: 2, h: 1 },
		{ key: 'c', label: 'C', x: 0, y: 5, w: 1, h: 1 },
	];
	const pages = [{ id: 'home', tiles }];
	const sliced = paginateDesktopPages(pages, 4, short.visibleRows);
	expect(sliced).toHaveLength(2);
	expect(sliced[0]!.page.tiles).toEqual([
		{ key: 'a', label: 'A', x: 0, y: 0, w: 1, h: 1 },
		{ key: 'tall', label: 'Tall', x: 1, y: 0, w: 1, h: 2 },
	]);
	expect(sliced[1]!.page.tiles).toEqual([
		{ key: 'b', label: 'B', x: 0, y: 0, w: 2, h: 1 },
		{ key: 'c', label: 'C', x: 2, y: 0, w: 1, h: 1 },
	]);
	expect(tiles[1]!.h).toBe(4);
	expect(tiles[3]!.y).toBe(5);

	const restored = paginateDesktopPages(pages, 4, 6);
	expect(restored).toHaveLength(1);
	expect(restored[0]!.page.tiles).toBe(tiles);
});

it('显示应用时使用 1×1 磁贴，手动加入较宽磁贴时受列数约束', () => {
	const { desktop } = openDesktop();
	desktop.setTileVisible('plugin:a', 'A', true);
	for (const profile of ['compact', 'medium', 'wide'] as const)
		desktop.add(profile, { key: 'plugin:b', label: 'B', w: 6, h: 2 });
	expect(desktop.page('compact').tiles).toEqual([
		{ key: 'plugin:a', label: 'A', x: 0, y: 0, w: 1, h: 1 },
		{ key: 'plugin:b', label: 'B', x: 0, y: 1, w: 4, h: 2 },
	]);
	expect(desktop.page('medium').tiles).toEqual([
		{ key: 'plugin:a', label: 'A', x: 0, y: 0, w: 1, h: 1 },
		{ key: 'plugin:b', label: 'B', x: 0, y: 1, w: 6, h: 2 },
	]);
	expect(desktop.page('wide').tiles).toEqual([
		{ key: 'plugin:a', label: 'A', x: 0, y: 0, w: 1, h: 1 },
		{ key: 'plugin:b', label: 'B', x: 1, y: 0, w: 6, h: 2 },
	]);
});

it('删除一页时若只放得下部分磁贴，保留原页及已有磁贴的位置', async () => {
	const { desktop, log } = openDesktop();
	const original = desktop.page('compact').id;
	desktop.add('compact', { key: 'original', label: 'Original', w: 4, h: 5 });
	desktop.addPage('compact');
	const extra = desktop.page('compact').id;
	desktop.add('compact', { key: 'wide', label: 'Wide', w: 4, h: 1 });
	desktop.add('compact', { key: 'small', label: 'Small', w: 1, h: 1 });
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
