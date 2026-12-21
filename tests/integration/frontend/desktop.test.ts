import { pruneDesktopPlugins } from '../../../frontend/bootstrap/desktop-plugins.js';
import { PluginStatus } from '../../../frontend/plugin/services/plugin-state-types.js';
import { resolvePluginStatus, type PluginStatusInfo } from '../../../frontend/plugin/runtime/plugin-status-api.js';
import { flushPromises, mount } from '@vue/test-utils';
import {
	provideDismissLayers,
	useOverlayVisibility,
	useDismissLayer,
} from '../../../frontend/ui/interaction/ui-dismiss-layer-api.js';
import { defineComponent, h, effectScope, nextTick, shallowRef, type EffectScope } from 'vue';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import {
	computeDesktopGridMetrics,
	DesktopApi,
	type DesktopPreferencesApi,
	paginateDesktopPages,
} from '../../../frontend/desktop/home/desktop-api.js';
import { useDesktopNavigation } from '../../../frontend/desktop/home/desktop-navigation.js';
import { useDesktopPreload } from '../../../frontend/desktop/home/desktop-preload.js';
import type { PluginComponentEntry, PluginContextApi } from '../../../frontend/plugin/runtime/plugin-browser-api.js';
import { PluginScope } from '../../../frontend/plugin/services/plugin-api.js';
import type { WindowApplication } from '../../../frontend/desktop/window/window-api.js';

import {
	DesktopLayoutSnapshotSchema,
	type DesktopLayoutSnapshot,
} from '../../../frontend/system/layout/desktop-layout-types.js';

const scopes: EffectScope[] = [];
let saved: DesktopLayoutSnapshot;
let server: DesktopPreferencesApi;
const pins = shallowRef<string[]>([]);

function openDesktop(initial: DesktopLayoutSnapshot | null = saved) {
	const scope = effectScope();
	scopes.push(scope);
	const log = { report: vi.fn() };
	return { desktop: scope.run(() => new DesktopApi(log, server, initial))!, log };
}

beforeEach(() => {
	saved = { revision: 0, layout: null };
	pins.value = [];
	server = {
		pins,

		setPins(keys, pinned) {
			const next = new Set(pins.value);
			for (const key of keys) {
				if (pinned) next.add(key);
				else next.delete(key);
			}
			pins.value = [...next];
		},

		async readLayout() {
			return saved;
		},

		async saveLayout({ revision, layout }) {
			if (saved.revision !== revision) return { conflict: true, snapshot: saved };
			saved = DesktopLayoutSnapshotSchema.parse({ revision: revision + 1, layout });
			return { conflict: false, snapshot: saved };
		},
	};
});

afterEach(() => {
	for (const scope of scopes.splice(0)) scope.stop();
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

it('不接受损坏或缺少分档的桌面快照', () => {
	for (const layout of [{ compact: {} }, { compact: emptyProfile, wide: emptyProfile }]) {
		expect(DesktopLayoutSnapshotSchema.safeParse({ revision: 1, layout }).success).toBe(false);
	}
});

it('首读失败不提交自动布局，明确编辑时先回读确认', async () => {
	const { desktop, log } = openDesktop(null);
	const read = vi.spyOn(server, 'readLayout');
	desktop.ensure('compact', [{ key: 'settings', w: 1, h: 1 }]);
	await flushPromises();
	expect(saved.layout).toBeNull();
	expect(log.report).toHaveBeenCalledWith(expect.objectContaining({ code: 'DESKTOP_STORAGE_UNAVAILABLE' }));
	desktop.addPage('compact');
	await flushPromises();
	expect(read).toHaveBeenCalledOnce();
	expect(saved.layout?.compact.pages).toHaveLength(2);
	expect(saved.layout?.compact.pages[0]?.tiles[0]?.key).toBe('settings');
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
	await flushPromises();
	const before = JSON.stringify(saved.layout);
	desktop.removePage('compact', extra);
	await flushPromises();
	expect(desktop.get('compact').pages).toEqual(JSON.parse(before!).compact.pages);
	expect(desktop.page('compact').id).toBe(extra);
	await flushPromises();
	expect(JSON.stringify(saved.layout)).toBe(before);
	expect(log.report).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ code: 'DESKTOP_PAGE_FULL' }));

	desktop.remove('compact', 'original');
	desktop.removePage('compact', extra);
	expect(desktop.page('compact').id).toBe(original);
	expect(desktop.page('compact').tiles.map(({ key }) => key)).toEqual(['wide', 'small']);
});

it('布局只保存稳定键和格位，语言变化不改写布局', async () => {
	const { desktop } = openDesktop();
	const tile = { key: 'builtin:@nexus-terminal/settings', label: 'Settings', w: 1, h: 1 };
	desktop.ensure('compact', [tile]);
	await flushPromises();
	const stored = JSON.stringify(saved.layout)!;
	expect(JSON.parse(stored).compact.pages[0].tiles).toEqual([{ key: tile.key, x: 0, y: 0, w: 1, h: 1 }]);
	const reloaded = openDesktop();
	tile.label = '设置';
	reloaded.desktop.ensure('compact', [tile]);
	await flushPromises();
	expect(JSON.stringify(saved.layout)).toBe(stored);
	expect(reloaded.log.report).not.toHaveBeenCalled();
});

it('固定操作采用菜单的明确意图，并合并另一桌面已写入的工具栏项', async () => {
	const { desktop: first } = openDesktop();
	const { desktop: second } = openDesktop();

	const saved = () => pins.value;

	await flushPromises();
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
	pins.value = ['uninstalled', 'disabled'];
	const { desktop: first } = openDesktop();
	const { desktop: second } = openDesktop();
	await flushPromises();
	first.setPinned('new', true);
	second.pruneTiles((value) =>
		value === 'uninstalled' ? 'uninstalled' : value === 'disabled' ? 'disabled' : undefined,
	);
	expect(pins.value).toEqual(['disabled', 'new']);
	expect(second.pins.value).toEqual(['disabled', 'new']);
});

it('不同宽度的桌面各自保存时保留已经提交的另一分档，失效操作不会写入', async () => {
	const { desktop: wide } = openDesktop();
	const { desktop: medium } = openDesktop();
	await flushPromises();
	wide.addPage('wide');
	await flushPromises();
	const savedWide = JSON.stringify(saved.layout);
	medium.setTiles('medium', 'home', [{ key: 'bad', x: 0, y: 6, w: 1, h: 1 }]);
	await flushPromises();
	expect(JSON.stringify(saved.layout)).toBe(savedWide);
	medium.addPage('medium');
	await flushPromises();
	const { desktop: reopened } = openDesktop();
	expect(reopened.get('wide').pages).toEqual(wide.get('wide').pages);
	expect(reopened.get('medium').pages).toEqual(medium.get('medium').pages);
	expect(reopened.get('compact')).toEqual(emptyProfile);
	expect(medium.get('wide')).toEqual(emptyProfile);
});

it('两页同时新增同档页面，延迟回应保留双方页面', async () => {
	const release = Promise.withResolvers<void>();
	const write = server.saveLayout;
	server.saveLayout = async (input) => {
		await release.promise;
		return write(input);
	};
	const first = openDesktop().desktop;
	const second = openDesktop().desktop;
	first.addPage('wide');
	second.addPage('wide');
	const a = first.page('wide').id,
		b = second.page('wide').id;
	await nextTick();
	expect(saved.layout).toBeNull();
	release.resolve();
	await flushPromises();
	const reloaded = openDesktop().desktop;
	expect(reloaded.get('wide').pages.map((page) => page.id)).toEqual(['home', a, b]);
	expect(reloaded.page('wide').id).toBe(b);
});

it('延迟写入返回时不改写已卸载的视图', async () => {
	const release = Promise.withResolvers<void>();
	const write = server.saveLayout;
	const first = openDesktop().desktop;
	const second = openDesktop().desktop;
	first.addPage('wide');
	await flushPromises();
	server.saveLayout = async (input) => {
		await release.promise;
		return write(input);
	};
	second.addPage('wide');
	const b = second.page('wide').id;
	await flushPromises();
	scopes[1]!.stop();
	release.resolve();
	await flushPromises();
	expect(second.get('wide').pages.map((page) => page.id)).toEqual(['home', b]);
});

it('同页保存只合并变动磁贴，旧页翻页不撤销另一页的移动、隐藏或新增', async () => {
	const first = openDesktop().desktop;
	first.ensure('wide', [
		{ key: 'a', w: 1, h: 1 },
		{ key: 'b', w: 1, h: 1 },
		{ key: 'c', w: 1, h: 1 },
	]);
	first.addPage('wide');
	const target = first.page('wide').id;
	first.selectPage('wide', 'home');
	await flushPromises();
	const second = openDesktop().desktop;
	first.remove('wide', 'c');
	first.addPage('wide');
	const extra = first.page('wide').id;
	expect(first.moveTile('wide', 'a', target)).toBe(true);
	second.setTiles(
		'wide',
		'home',
		second.page('wide').tiles.map((tile) => (tile.key === 'b' ? { ...tile, y: 2 } : tile)),
	);
	await flushPromises();
	expect(second.page('wide').id).toBe('home');
	expect(openDesktop().desktop.page('wide').id).toBe(extra);
	second.selectPage('wide', target);
	await flushPromises();
	const saved = openDesktop().desktop.get('wide');
	expect(saved.pages.map((page) => page.id)).toEqual(['home', target, extra]);
	expect(saved.pages[0]!.tiles).toEqual([{ key: 'b', x: 1, y: 2, w: 1, h: 1 }]);
	expect(saved.pages[1]!.tiles.map((tile) => tile.key)).toEqual(['a']);
	expect(saved.hidden).toEqual(['c']);
	expect(saved.current).toBe(target);
});

it.each(['same tile', 'same cell', 'deleted target', 'new occupant'])(
	'同档冲突 %s 不覆盖已提交布局，恢复最新格位并提示',
	async (scenario) => {
		const first = openDesktop().desktop;
		first.ensure('compact', [
			{ key: 'a', w: 1, h: 1 },
			{ key: 'b', w: 1, h: 1 },
		]);
		first.addPage('compact');
		const target = first.page('compact').id;
		first.selectPage('compact', 'home');
		await flushPromises();
		const { desktop: second, log } = openDesktop();
		if (scenario === 'deleted target') first.removePage('compact', target);
		else if (scenario === 'new occupant') first.moveTile('compact', 'a', target);
		else
			first.setTiles(
				'compact',
				'home',
				first.page('compact').tiles.map((tile) => (tile.key === 'a' ? { ...tile, x: 0, y: 2 } : tile)),
			);
		await flushPromises();
		const before = JSON.stringify(saved.layout);
		if (scenario === 'deleted target') second.moveTile('compact', 'a', target);
		else if (scenario === 'new occupant') second.removePage('compact', target);
		else
			second.setTiles(
				'compact',
				'home',
				second
					.page('compact')
					.tiles.map((tile) =>
						tile.key === (scenario === 'same tile' ? 'a' : 'b')
							? { ...tile, x: 0, y: scenario === 'same tile' ? 3 : 2 }
							: tile,
					),
			);
		await flushPromises();
		expect(JSON.stringify(saved.layout)).toBe(before);
		expect(second.get('compact').pages).toEqual(first.get('compact').pages);
		expect(log.report).toHaveBeenCalledExactlyOnceWith(
			expect.objectContaining({ code: 'DESKTOP_LAYOUT_CONFLICT', userVisible: true }),
		);
	},
);

it('服务端拒绝保存时撤回明确编辑，下一次操作仍可提交', async () => {
	const { desktop, log } = openDesktop();
	vi.spyOn(server, 'saveLayout').mockRejectedValueOnce(new Error('unavailable'));
	desktop.addPage('wide');
	await flushPromises();
	expect(log.report).toHaveBeenCalledWith(
		expect.objectContaining({ code: 'DESKTOP_STORAGE_UNAVAILABLE', userVisible: true }),
	);
	expect(saved.layout).toBeNull();
	expect(desktop.get('wide').pages).toHaveLength(1);
	desktop.addPage('wide');
	await flushPromises();
	expect(openDesktop().desktop.get('wide').pages).toHaveLength(2);
});

it('保存已提交但响应丢失时只回读，不重放也不回滚', async () => {
	const { desktop, log } = openDesktop();
	const write = server.saveLayout;
	const read = vi.spyOn(server, 'readLayout');
	const attempt = vi.spyOn(server, 'saveLayout').mockImplementationOnce(async (input) => {
		await write(input);
		throw new Error('timeout');
	});
	desktop.ensure('wide', [{ key: 'app', w: 1, h: 1 }]);
	desktop.addPage('wide');
	await flushPromises();
	expect(attempt).toHaveBeenCalledOnce();
	expect(read).toHaveBeenCalledOnce();
	expect(desktop.get('wide')).toEqual(saved.layout?.wide);
	expect(log.report).not.toHaveBeenCalled();
});

it('回读时其他设备已修改同档的另一张磁贴，仍能确认刚保存的页面和位置', async () => {
	const { desktop, log } = openDesktop();
	desktop.ensure('wide', [
		{ key: 'a', w: 1, h: 1 },
		{ key: 'b', w: 1, h: 1 },
	]);
	await flushPromises();
	const write = server.saveLayout;
	const attempts = vi.spyOn(server, 'saveLayout').mockImplementationOnce(async (input) => {
		const { snapshot } = await write(input);
		const layout = structuredClone(snapshot.layout!);
		layout.wide.pages[0]!.tiles.find((tile) => tile.key === 'b')!.y = 3;
		await write({ revision: snapshot.revision, layout });
		throw new Error('response lost');
	});
	desktop.addPage('wide');
	const destination = desktop.page('wide').id;
	desktop.moveTile('wide', 'a', destination);
	await flushPromises();
	expect(attempts).toHaveBeenCalledOnce();
	expect(desktop.page('wide').id).toBe(destination);
	expect(desktop.page('wide').tiles[0]?.key).toBe('a');
	expect(log.report).not.toHaveBeenCalled();
	desktop.selectPage('wide', 'home');
	await flushPromises();
	expect(saved.layout?.wide.pages[0]?.tiles[0]?.y).toBe(3);
});

it('连续版本冲突达到重试上限时恢复冲突分档并明确提示', async () => {
	const { desktop, log } = openDesktop();
	const write = server.saveLayout;
	const attempts = vi.spyOn(server, 'saveLayout').mockImplementation(async (input) => {
		const current = structuredClone(
			saved.layout ?? { compact: emptyProfile, medium: emptyProfile, wide: emptyProfile },
		);
		current.wide = { ...current.wide, hidden: ['peer-' + saved.revision] };
		current.medium = { ...current.medium, hidden: ['other'] };
		await write({ revision: saved.revision, layout: current });
		return write(input);
	});
	desktop.addPage('wide');
	await flushPromises();
	expect(attempts).toHaveBeenCalledTimes(4);
	expect(desktop.get('wide')).toEqual(saved.layout?.wide);
	expect(desktop.get('medium')).toEqual(emptyProfile);
	expect(log.report).toHaveBeenCalledExactlyOnceWith(
		expect.objectContaining({ code: 'DESKTOP_LAYOUT_CONFLICT', userVisible: true }),
	);
});

it('首批失败回滚时移除失败的页面，保留等待提交的新页面', async () => {
	const { desktop } = openDesktop();
	const failed = Promise.withResolvers<never>();
	vi.spyOn(server, 'saveLayout').mockReturnValueOnce(failed.promise);
	desktop.addPage('wide');
	await nextTick();
	desktop.addPage('wide');
	const next = desktop.page('wide').id;
	failed.reject(new Error('timeout'));
	await flushPromises();
	expect(saved.layout?.wide.pages.map((page) => page.id)).toEqual(['home', next]);
	expect(desktop.get('wide')).toEqual(saved.layout?.wide);
});

it('浮层按组件作用域阻断桌面翻页，关闭或卸载后不续接先前手势', async () => {
	const canvas = document.createElement('div');
	const step = vi.fn();
	const open = shallowRef(false);
	const mounted = shallowRef(true);
	const Overlay = defineComponent({
		setup() {
			useDismissLayer(
				() => open.value,
				() => true,
				'overlay',
			);
			return () => h('aside');
		},
	});
	const ChildWindow = defineComponent({
		setup() {
			provideDismissLayers();
			useOverlayVisibility();
			return () => (mounted.value ? h(Overlay) : null);
		},
	});
	const wrapper = mount(
		{
			setup() {
				const blocked = useOverlayVisibility();
				useDesktopNavigation(shallowRef(canvas), () => blocked.value, step);
				return () => h('div', { role: 'dialog', 'data-state': 'open' }, h(ChildWindow));
			},
		},
		{ attachTo: document.body },
	);

	function key() {
		document.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft', cancelable: true }));
	}

	function wheel() {
		canvas.dispatchEvent(new WheelEvent('wheel', { deltaY: 30, cancelable: true }));
	}

	function touch(type: string, clientX?: number) {
		canvas.dispatchEvent(new TouchEvent(type, { touches: clientX ? [{ clientX, clientY: 12 } as Touch] : [] }));
	}

	try {
		await nextTick();
		key();
		expect(step).toHaveBeenCalledExactlyOnceWith(-1);
		step.mockClear();
		wheel();
		touch('touchstart', 180);
		touch('touchmove', 50);
		open.value = true;
		wheel();
		key();
		open.value = false;
		touch('touchend');
		wheel();
		expect(step).not.toHaveBeenCalled();
		wheel();
		expect(step).toHaveBeenCalledExactlyOnceWith(1);
		open.value = true;
		mounted.value = false;
		await nextTick();
		key();
		expect(step).toHaveBeenLastCalledWith(-1);
	} finally {
		wrapper.unmount();
	}
});

it('只在同版本激活成功后清理被移除的应用和小组件，保留有效入口及其布局偏好', async () => {
	const { desktop } = openDesktop();
	const id = '@test/upgrade';
	const keep = id + ':applications:keep';
	const removed = id + ':applications:removed';
	const widget = id + ':widgets:summary';
	const hidden = id + ':applications:hidden';
	const version = '2.0.0';
	const installation = {
		version,
		enabled: true,
		hasBackend: false,
		runtime: null,
		issue: null,
		kind: 'application',
	} as const;
	const keys = new Set([keep, hidden]);
	for (const key of [keep, removed, widget, hidden, 'builtin:@nexus-terminal/settings'])
		desktop.setTileVisible(key, true);
	desktop.setTileVisible(hidden, false);
	desktop.setPinned(keep, true);
	desktop.setPinned(removed, true);

	const prune = (state: PluginStatusInfo) => pruneDesktopPlugins(desktop, new Map([[id, state]]), keys);

	const active = resolvePluginStatus({ version, installation, activated: { state: 'ready' } });
	prune(resolvePluginStatus({ version: '1.0.0', installation, activated: { state: 'ready' } }));
	prune({ version, status: PluginStatus.Starting, activated: false });
	prune({ version, status: PluginStatus.Failed, activated: false });
	expect(desktop.isTileVisible(removed)).toBe(true);
	expect(desktop.isTileVisible(widget)).toBe(true);
	expect(desktop.pins.value).toEqual([keep, removed]);
	prune(active);
	await nextTick();
	const restored = openDesktop().desktop;
	expect(restored.isTileVisible(keep)).toBe(true);
	expect(restored.isTileVisible('builtin:@nexus-terminal/settings')).toBe(true);
	expect(restored.isTileVisible(removed)).toBe(false);
	expect(restored.isTileVisible(widget)).toBe(false);
	expect(restored.get('wide').hidden).toContain(hidden);
	expect(restored.pins.value).toEqual([keep]);
	pruneDesktopPlugins(desktop, new Map([[id, active]]), new Set());
	expect(desktop.isTileVisible(keep)).toBe(false);
	expect(desktop.pins.value).toEqual([]);
});
