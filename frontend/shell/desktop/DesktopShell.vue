<script setup lang="ts">
	import type { WindowLauncher } from '../window/window-plugin-api.js';
	import { ChevronLeft, ChevronRight, MoveDiagonal2, Package, Palette, Plus, X } from '@lucide/vue';
	import { useEventListener, useResizeObserver, useTimeoutFn, useWindowSize } from '@vueuse/core';
	import { PaginationList, PaginationListItem, PaginationRoot } from 'reka-ui';
	import { computed, nextTick, onMounted, onScopeDispose, ref, shallowRef, toValue, watch } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { LayoutProfiles } from '../layout/layout-api.js';
	import {
		LayoutProfileSchema,
		resolveLayoutProfile,
		type LayoutProfile,
	} from '../../platform/viewport/viewport-api.js';
	import type { LogApi } from '../../platform/log/log-api.js';
	import { PluginView } from '../../plugin/runtime/plugin-view-api.js';
	import {
		contributionPluginId,
		resolveApplicationLabel,
		type PluginComponentEntry,
		type PluginContributionList,
		type PluginIconAppearance,
	} from '../../plugin/runtime/plugin-browser-api.js';
	import { UiButton, UiContextMenu, UiDialog, UiList, UiListItem, UiScrollArea } from '../../ui/ui-components-api.js';
	import { provideDismissLayers, useOverlayVisibility, type DismissLayer } from '../../ui/ui-dismiss-layer-api.js';
	import { useUiMotion } from '../../ui/ui-motion-api.js';
	import { WindowApi, WindowLayer, type DesktopWindow, type WindowApplication } from '../window/window-api.js';
	import type { DesktopApi, DesktopPage, DesktopTile } from './desktop-api.js';
	import { computeDesktopGridMetrics, paginateDesktopPages, type DesktopDisplayPage } from './desktop-grid-layout.js';
	import DesktopGrid from './DesktopGrid.vue';
	import DesktopTileCover from './DesktopTileCover.vue';
	import DesktopDock from './DesktopDock.vue';
	import DesktopStylePopover from './DesktopStylePopover.vue';
	import { useDesktopStyle } from './desktop-style.js';
	import { useDesktopHistory } from './desktop-history.js';
	import { useDesktopNavigation } from './desktop-navigation.js';
	import { useDesktopPreload } from './desktop-preload.js';

	const {
		contributions,
		blockedPlugins,
		pluginIcons,
		pendingPluginNames,
		inventorySettled,
		log,
		builtins,
		desktop,
		escapeAction,
		windowLauncher,
		theme,
		wallpaper,
	} = defineProps<{
		contributions: PluginContributionList;
		blockedPlugins: ReadonlySet<string>;
		pluginIcons: ReadonlyMap<string, PluginIconAppearance>;
		pendingPluginNames: ReadonlyMap<string, string>;
		inventorySettled: boolean;
		log: Pick<LogApi, 'report'>;
		builtins: readonly WindowApplication[];
		desktop: DesktopApi;
		escapeAction: 'minimize' | 'close';
		windowLauncher: Pick<WindowLauncher, 'attach'>;
		theme?: 'system' | 'light' | 'dark';
		wallpaper?: 'silk' | 'grid' | 'dunes' | 'minimal';
	}>();
	const emit = defineEmits<{
		blockedApplication: [pluginId: string, open: (key: string) => DesktopWindow | undefined];
		'update:theme': [value: 'system' | 'light' | 'dark'];
		'update:wallpaper': [value: 'silk' | 'grid' | 'dunes' | 'minimal'];
	}>();
	const desktopStyle = useDesktopStyle();
	const styleOpen = ref(false);
	const styleTrigger = ref<HTMLElement>();
	const { t, n, locale } = useI18n({ useScope: 'global' });
	const { width, height } = useWindowSize({ includeScrollbar: false });
	const { play } = useUiMotion();
	const profile = computed(() => resolveLayoutProfile(width.value));
	const profileConfig = computed(() => LayoutProfiles[profile.value]);
	const windows = new WindowApi(log, (pluginId) => blockedPlugins.has(pluginId));
	const dismissLayers = provideDismissLayers();
	const overlayOpen = useOverlayVisibility();
	const compact = computed(() => profile.value === 'compact');
	const editing = ref(false);
	const adding = ref(false);
	useDesktopHistory(() => {
		const layers: DismissLayer[] = [];
		if (editing.value)
			layers.push(() => {
				editing.value = false;
				return true;
			});
		const visible = windows.items.value
			.filter((item) => !item.minimized && !item.closing)
			.sort((a, b) => a.stack - b.stack);
		for (const item of visible)
			layers.push(() => {
				item.minimized = true;
				return true;
			});
		const active = windows.active.value;
		if (active?.maximized)
			layers.push(() => {
				active.maximized = false;
				return true;
			});
		// 后台详情随实例保留，只有前台窗口的内容和全局浮层处理本次返回。
		return [...layers, ...(active?.dismissLayers?.value ?? []), ...dismissLayers.value];
	});
	const gridFrame = ref<HTMLElement>();
	const pagination = ref<HTMLElement>();
	type DragPoint = Pick<MouseEvent, 'clientX' | 'clientY'>;
	const draggingTile = shallowRef<{
		source: string;
		profile: LayoutProfile;
		key: string;
		offsetX: number;
		offsetY: number;
	}>();
	const dragPageId = ref<string>();
	const dropPageId = ref<string>();
	let dragPoint: DragPoint | undefined;
	let dragCancelled = false;
	let nextDragPageId: string | undefined;
	const { start: scheduleDragTurn, stop: stopDragTurn } = useTimeoutFn(advanceDragPage, 520, { immediate: false });
	const frameSize = ref({ width: 0, height: 0 });
	const activeSlice = ref(0);
	onMounted(() => {
		if (!gridFrame.value) return;
		frameSize.value = { width: gridFrame.value.clientWidth, height: gridFrame.value.clientHeight };
	});
	useResizeObserver(gridFrame, ([entry]) => {
		const nextWidth = Math.round(entry.contentRect.width);
		const nextHeight = Math.round(entry.contentRect.height);
		if (frameSize.value.width === nextWidth && frameSize.value.height === nextHeight) return;
		frameSize.value = { width: nextWidth, height: nextHeight };
	});
	const plugins = computed(() => {
		if (!inventorySettled) return [];
		return contributions.value.filter(
			(entry): entry is PluginComponentEntry =>
				'component' in entry && !blockedPlugins.has(entry.context.self.id),
		);
	});
	const applications = computed(
		() =>
			new Map<string, WindowApplication>([
				...builtins.map((app) => [app.key, app] as const),
				...plugins.value
					.filter(({ kind }) => kind === 'applications')
					.map(
						(plugin) =>
							[
								plugin.key,
								{
									key: plugin.key,

									label: () => resolveApplicationLabel(plugin.label, locale.value),

									icon: pluginIcons.get(plugin.context.self.id)?.component ?? plugin.icon ?? Package,
									color: pluginIcons.get(plugin.context.self.id)?.color,
									multipleWindows: plugin.multipleWindows,
									size: plugin.defaultWindowSize,
									scrollMode: plugin.scrollMode,
									scrollbarGutter: plugin.scrollbarGutter,
									plugin,
								},
							] as const,
					),
			]),
	);
	const widgets = computed(
		() => new Map(plugins.value.filter(({ kind }) => kind === 'widgets').map((entry) => [entry.key, entry])),
	);
	const page = computed(() => desktop.page(profile.value));
	const pages = computed(() => desktop.get(profile.value).pages);
	const launchers = computed(() => {
		const live = applications.value;
		if (!pendingPluginNames.size) return live;
		const placed = pages.value.flatMap(({ tiles }) => tiles.map(({ key }) => key));
		const result = new Map(live);
		for (const key of new Set([...placed, ...desktop.pins.value])) {
			if (result.has(key)) continue;
			const pluginId = contributionPluginId(key);
			if (!pluginId || !key.startsWith(`${pluginId}:applications:`)) continue;
			const name = pendingPluginNames.get(pluginId);
			if (!name) continue;
			const appearance = pluginIcons.get(pluginId);
			result.set(key, {
				key,

				label: () => name,

				icon: appearance?.component ?? Package,
				color: appearance?.color,
			});
		}
		return result;
	});
	const availableWidth = computed(
		() =>
			frameSize.value.width ||
			Math.max(0, Math.min(width.value, profileConfig.value.maxWidth) - profileConfig.value.paddingInline * 2),
	);
	const availableHeight = computed(() => frameSize.value.height || Math.max(0, height.value - 88));
	const gridMetrics = computed(() =>
		computeDesktopGridMetrics(profile.value, availableWidth.value, availableHeight.value, desktop.rows),
	);
	const gridCellHeight = computed(() => {
		if (!editing.value || gridMetrics.value.visibleRows >= desktop.rows) return gridMetrics.value.cellHeight;
		return Math.max(48, Math.min(gridMetrics.value.cellHeight, Math.floor(availableHeight.value / desktop.rows)));
	});
	const gridMargin = computed(() => {
		if (!editing.value || gridMetrics.value.visibleRows >= desktop.rows) return gridMetrics.value.margin;
		return Math.min(gridMetrics.value.margin, Math.max(2, Math.floor(gridCellHeight.value / 14)));
	});
	const editingOverflows = computed(
		() => editing.value && gridCellHeight.value * desktop.rows > availableHeight.value,
	);
	const displayPages = computed<readonly DesktopDisplayPage[]>(() =>
		editing.value
			? pages.value.map((item) => ({ key: item.id, pageId: item.id, sliceIndex: 0, page: item }))
			: paginateDesktopPages(pages.value, profileConfig.value.columns, gridMetrics.value.visibleRows),
	);
	const currentDisplay = computed(() => {
		const matches = displayPages.value.filter((item) => item.pageId === (dragPageId.value ?? page.value.id));
		return matches[Math.min(activeSlice.value, Math.max(0, matches.length - 1))] ?? displayPages.value[0]!;
	});
	const currentDisplayIndex = computed(() => Math.max(0, displayPages.value.indexOf(currentDisplay.value)));
	watch(
		currentDisplayIndex,
		() => {
			if (compact.value)
				pagination.value
					?.querySelector('[aria-current="page"]')
					?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
		},
		{ flush: 'post' },
	);
	const displayKey = computed(() => `${profile.value}:${currentDisplay.value.key}`);
	const renderedPages = computed(() => {
		const current = currentDisplay.value;
		// GridStack keeps the drag and touch listeners on the original card until release.
		const dragSource = displayPages.value.find(({ pageId }) => pageId === draggingTile.value?.source);
		return dragSource && dragSource.key !== current.key ? [dragSource, current] : [current];
	});
	const preloads = useDesktopPreload(
		() => applications.value,
		() => [...desktop.pins.value, ...currentDisplay.value.page.tiles.map(({ key }) => key)],
	);
	const numberedPages = computed(() => profile.value !== 'compact' || editing.value);
	let turningPageId: string | undefined;
	let pageTurn: { from: string; to: string; direction: number } | undefined;
	let finishPageExit: (() => void) | undefined;
	useDesktopNavigation(gridFrame, () => editing.value || !!windows.active.value || overlayOpen.value, stepPage);
	useEventListener(() => (draggingTile.value ? document : undefined), 'mousemove', updateDrag, {
		capture: true,
		passive: true,
	});
	useEventListener(document, 'touchcancel', cancelDrag, { capture: true });
	useEventListener(document, 'keydown', (event) => event.key === 'Escape' && cancelDrag(), { capture: true });
	useEventListener(window, 'blur', cancelDrag);
	watch([profile, editing], () => {
		activeSlice.value = 0;
		clearDrag();
	});
	watch(
		() => page.value.id,
		(id) => {
			if (turningPageId === id) {
				turningPageId = undefined;
				return;
			}
			activeSlice.value = 0;
		},
	);

	const definitions = computed(() =>
		[...applications.value.keys(), ...widgets.value.keys()].map((key) => ({ key, w: 1, h: 1 })),
	);
	const addable = computed(() => {
		const placed = new Set(pages.value.flatMap(({ tiles }) => tiles.map(({ key }) => key)));
		return definitions.value.filter(({ key }) => !placed.has(key));
	});
	watch(
		definitions,
		(tiles) => {
			for (const target of LayoutProfileSchema.options) desktop.ensure(target, tiles);
		},
		{ immediate: true },
	);
	watch([() => blockedPlugins, contributions], () => windows.syncPluginViews());
	const detachLauncher = windowLauncher.attach((key) => !!openApplication(key));
	onScopeDispose(() => {
		detachLauncher();
		windows.close();
	});

	function open(key: string, event?: MouseEvent): void {
		if (!editing.value) toggleApplication(key, event);
	}

	function toggleApplication(key: string, event?: MouseEvent): void {
		const application = applicationForLaunch(key);
		if (!application) {
			if (launchers.value.has(key)) reportPluginNotReady();
			return;
		}
		preloads.opened(key);
		const launcher = event?.currentTarget ?? document.activeElement;
		windows.toggle(application, launcher instanceof HTMLElement ? launcher : undefined);
	}

	function openApplication(key: string) {
		const application = applicationForLaunch(key);
		if (!application || application.plugin?.lifetime.signal.aborted) return;
		preloads.opened(key);
		return windows.open(application);
	}

	function applicationForLaunch(key: string): WindowApplication | undefined {
		const pluginId = contributionPluginId(key);
		if (pluginId && blockedPlugins.has(pluginId)) {
			emit('blockedApplication', pluginId, openApplication);
			return;
		}
		return applications.value.get(key);
	}

	function reportPluginNotReady(): void {
		log.report({ source: 'desktop', code: 'DESKTOP_PLUGIN_NOT_READY', level: 'warn', userVisible: true });
	}

	function tileLabel(tile: Pick<DesktopTile, 'key'>): string {
		const application = launchers.value.get(tile.key);
		if (application) return application.label();
		const widget = widgets.value.get(tile.key);
		if (widget) return toValue(widget.label);
		const id = contributionPluginId(tile.key);
		return id ? (pendingPluginNames.get(id) ?? id) : tile.key;
	}

	function tileEntry(tile: DesktopTile): PluginComponentEntry | undefined {
		const entry = applications.value.get(tile.key)?.plugin;
		if (!entry?.tile) return;
		if (tile.w > 1 || tile.h > 1 || entry.tile.showAtIconSize) return entry;
	}

	function contextItems(tile: DesktopTile) {
		const app = applications.value.get(tile.key);
		const pinned = desktop.pins.value.includes(tile.key);
		return [
			pinned ? { id: 'unpin', label: t('desktop.unpin') } : { id: 'pin', label: t('desktop.pin') },
			...(app?.multipleWindows ? [{ id: 'new', label: t('desktop.newWindow') }] : []),
		];
	}

	function contextAction(tile: DesktopTile, action: string): void {
		if (action === 'pin' || action === 'unpin') desktop.setPinned(tile.key, action === 'pin');
		else if (action === 'new') openApplication(tile.key);
	}

	function saveLayout(source: DesktopPage, tiles: DesktopTile[]): void {
		if (editing.value && source === page.value) desktop.setTiles(profile.value, source.id, tiles);
	}

	function clearDrag(): void {
		stopDragTurn();
		draggingTile.value = undefined;
		dragPageId.value = undefined;
		dropPageId.value = undefined;
		dragPoint = undefined;
		nextDragPageId = undefined;
		dragCancelled = false;
	}

	function cancelDrag(): void {
		if (!draggingTile.value) return;
		dragCancelled = true;
		stopDragTurn();
		dragPageId.value = undefined;
		dropPageId.value = undefined;
	}

	function trackDrag(source: DesktopPage, start?: { tile: HTMLElement; point: DragPoint }): void {
		if (!start) {
			if (draggingTile.value?.source === source.id) clearDrag();
			return;
		}
		const { tile, point } = start;
		const key = tile.dataset.tile;
		if (!editing.value || source !== page.value || !key) return;
		clearDrag();
		const { left, top } = tile.getBoundingClientRect();
		draggingTile.value = {
			source: source.id,
			profile: profile.value,
			key,
			offsetX: point.clientX - left,
			offsetY: point.clientY - top,
		};
		updateDrag(point);
	}

	function edgePage({ clientX, clientY }: DragPoint): string | undefined {
		const rect = gridFrame.value?.getBoundingClientRect();
		if (!rect || clientY < rect.top || clientY > rect.bottom) return;
		const edge = Math.min(36, rect.width / 6);
		const index = currentDisplayIndex.value;
		if (clientX <= rect.left + edge) return displayPages.value[index - 1]?.pageId;
		if (clientX >= rect.right - edge) return displayPages.value[index + 1]?.pageId;
	}

	function updateDrag(point: DragPoint): void {
		if (!draggingTile.value || dragCancelled) return;
		dragPoint = point;
		dropPageId.value = pageAt(point);
		const destination = dropPageId.value ? undefined : edgePage(point);
		if (destination === nextDragPageId) return;
		stopDragTurn();
		nextDragPageId = destination;
		if (destination) scheduleDragTurn();
	}

	function advanceDragPage(): void {
		const destination = nextDragPageId;
		nextDragPageId = undefined;
		if (!dragPoint || !draggingTile.value || dragCancelled) return;
		if (destination && destination === edgePage(dragPoint)) dragPageId.value = destination;
		updateDrag(dragPoint);
	}

	function pageAt({ clientX, clientY }: DragPoint): string | undefined {
		for (const button of pagination.value?.querySelectorAll<HTMLElement>('[data-page-drop]') ?? []) {
			const { left, right, top, bottom } = button.getBoundingClientRect();
			if (clientX >= left && clientX <= right && clientY >= top && clientY <= bottom)
				return button.dataset.pageDrop;
		}
	}

	function activeGrid(): HTMLElement | undefined {
		return Array.from(gridFrame.value?.children ?? []).find(
			(element): element is HTMLElement =>
				element instanceof HTMLElement && element.dataset.pageKey === displayKey.value,
		);
	}

	function dropOnPage(source: DesktopPage, key: string, point: DragPoint): boolean {
		const drag = draggingTile.value;
		if (!editing.value || drag?.source !== source.id || drag.key !== key) return false;
		if (dragCancelled || drag.profile !== profile.value) return true;
		const pager = pageAt(point);
		const destination = pager ?? dragPageId.value;
		if (!destination || destination === source.id) return false;
		if (!source.tiles.some((tile) => tile.key === key)) return true;
		if (pager) moveTileToPage(key, destination);
		else {
			const frame = gridFrame.value?.getBoundingClientRect();
			if (!frame || point.clientY < frame.top || point.clientY > frame.bottom) return true;
			const cellWidth = (frame.width + gridMargin.value * 2) / profileConfig.value.columns;
			moveTileToPage(key, destination, {
				x: Math.round((point.clientX - drag.offsetX - frame.left + gridMargin.value) / cellWidth),
				y: Math.round(
					(point.clientY - drag.offsetY - frame.top + (activeGrid()?.scrollTop ?? 0)) / gridCellHeight.value,
				),
			});
		}
		return true;
	}

	function moveTileToPage(key: string, destination: string, preferred?: Pick<DesktopTile, 'x' | 'y'>): boolean {
		if (!desktop.moveTile(profile.value, key, destination, preferred)) return false;
		const target = displayPages.value.find(({ pageId }) => pageId === destination);
		if (target?.key === currentDisplay.value.key) desktop.selectPage(profile.value, destination);
		else if (target) turnDisplay(target);
		return true;
	}

	function moveByKeyboard(event: KeyboardEvent, tile: DesktopTile, nudge: (event: KeyboardEvent) => void): void {
		if (event.key !== 'PageUp' && event.key !== 'PageDown') return nudge(event);
		if (!editing.value || pages.value.length < 2 || draggingTile.value) return;
		event.preventDefault();
		const target = displayPages.value[currentDisplayIndex.value + (event.key === 'PageUp' ? -1 : 1)];
		if (!target || !moveTileToPage(tile.key, target.pageId, tile)) return;
		void nextTick(() => {
			activeGrid()
				?.querySelector<HTMLElement>(`[data-tile="${CSS.escape(tile.key)}"] .desktop-tile__move`)
				?.focus();
		});
	}

	function turnDisplay(
		target: DesktopDisplayPage,
		offset = displayPages.value.indexOf(target) - currentDisplayIndex.value,
	): void {
		if (currentDisplay.value.key === target.key) return;
		const turn = { from: displayKey.value, to: `${profile.value}:${target.key}`, direction: Math.sign(offset) };
		pageTurn = turn;
		if (page.value.id !== target.pageId) {
			turningPageId = target.pageId;
			desktop.selectPage(profile.value, target.pageId);
		}
		activeSlice.value = target.sliceIndex;
		void nextTick(() => {
			if (pageTurn === turn) pageTurn = undefined;
		});
	}

	function enterPage(element: Element, done: () => void): void {
		const root = element as HTMLElement;
		root.inert = false;
		if (!pageTurn || root.dataset.pageKey !== pageTurn.to) return done();
		root.style.willChange = 'transform, opacity';
		play(
			root,
			[
				{ transform: `translate3d(${pageTurn.direction * 20}%, 0, 0)`, opacity: 0 },
				{ transform: 'translate3d(0, 0, 0)', opacity: 1 },
			],
			200,
			() => {
				root.style.willChange = '';
				done();
			},
		);
	}

	function leavePage(element: Element, done: () => void): void {
		finishPageExit?.();
		const root = element as HTMLElement;
		if (!pageTurn || root.dataset.pageKey !== pageTurn.from) return done();
		root.inert = true;
		root.style.willChange = 'transform, opacity';
		finishPageExit = play(
			root,
			[
				{ transform: 'translate3d(0, 0, 0)', opacity: 1 },
				{ transform: `translate3d(${-pageTurn.direction * 14}%, 0, 0)`, opacity: 0 },
			],
			170,
			() => {
				root.style.willChange = '';
				finishPageExit = undefined;
				done();
			},
		);
	}

	function stepPage(offset: number): void {
		const list = displayPages.value;
		const target = list[(currentDisplayIndex.value + offset + list.length) % list.length];
		if (target) turnDisplay(target, offset);
	}
</script>

<template>
	<div
		class="desktop-shell"
		:data-profile="profile"
		:style="{
			'--desktop-max-width': `${profileConfig.maxWidth}px`,
			'--desktop-padding-inline': `${profileConfig.paddingInline}px`,
		}"
	>
		<main class="desktop-main" :aria-label="t('desktop.title')">
			<div
				ref="gridFrame"
				class="desktop-grid-frame"
				:data-dragging="draggingTile ? '' : undefined"
				:data-editing-overflow="editingOverflows ? '' : undefined"
			>
				<TransitionGroup :css="false" @enter="enterPage" @leave="leavePage">
					<DesktopGrid
						v-for="display in renderedPages"
						:key="`${profile}:${display.key}`"
						class="desktop-grid-page"
						:data-page-key="`${profile}:${display.key}`"
						:data-drag-source="display.key !== currentDisplay.key ? '' : undefined"
						:aria-hidden="display.key !== currentDisplay.key || undefined"
						:page="display.page"
						:columns="profileConfig.columns"
						:rows="editing ? desktop.rows : gridMetrics.visibleRows"
						:cell-height="gridCellHeight"
						:margin="gridMargin"
						:editing="editing"
						:drop-on-page="dropOnPage"
						@layout="saveLayout"
						@drag="trackDrag"
					>
						<template #default="{ tile, nudge }">
							<div class="desktop-tile" :class="{ 'is-editing': editing }">
								<UiContextMenu
									v-if="launchers.has(tile.key)"
									:items="contextItems(tile)"
									:disabled="editing"
									@select="(action) => contextAction(tile, action)"
								>
									<div
										class="desktop-tile__content"
										:inert="editing"
										@pointerenter="
											(event: PointerEvent) =>
												!editing && event.pointerType !== 'touch' && preloads.prepare(tile.key)
										"
										@focusin="!editing && preloads.prepare(tile.key)"
									>
										<PluginView
											v-if="tileEntry(tile)"
											:key="tileEntry(tile)!.instance"
											:entry="tileEntry(tile)!"
											:log="log"
										>
											<template #default="{ context, view }">
												<component
													:is="tileEntry(tile)!.tile!.component"
													:context="context"
													:view="view"
													:size="{ columns: tile.w, rows: tile.h }"
													:open="
														() => {
															if (!view.signal.aborted) open(tile.key);
														}
													"
												/>
											</template>
										</PluginView>
										<slot
											v-else
											name="tile"
											:application="launchers.get(tile.key)!"
											:size="{ columns: tile.w, rows: tile.h }"
											:open="(event?: MouseEvent) => open(tile.key, event)"
										>
											<DesktopTileCover
												class="application-tile"
												:size="{ columns: tile.w, rows: tile.h }"
												:color="launchers.get(tile.key)?.color"
												:icon="launchers.get(tile.key)?.icon"
												:label="launchers.get(tile.key)!.label()"
												:aria-busy="!applications.has(tile.key) || undefined"
												@open="(event) => open(tile.key, event)"
											/>
										</slot>
									</div>
								</UiContextMenu>
								<UiScrollArea
									v-else-if="widgets.has(tile.key)"
									role="region"
									class="desktop-widget"
									:aria-label="toValue(widgets.get(tile.key)!.label)"
									:inert="editing"
								>
									<PluginView
										:key="widgets.get(tile.key)!.instance"
										:entry="widgets.get(tile.key)!"
										:log="log"
									/>
								</UiScrollArea>
								<DesktopTileCover
									v-else-if="pendingPluginNames.has(contributionPluginId(tile.key) ?? '')"
									class="application-tile"
									:inert="editing"
									:size="{ columns: tile.w, rows: tile.h }"
									:label="tileLabel(tile)"
									:color="pluginIcons.get(contributionPluginId(tile.key) ?? '')?.color"
									:icon="pluginIcons.get(contributionPluginId(tile.key) ?? '')?.component ?? Package"
									aria-busy="true"
									@open="reportPluginNotReady"
								/>
								<div v-else class="desktop-tile__placeholder">
									<Package :size="20" /><span>{{ tileLabel(tile) }}</span>
								</div>
								<button
									v-show="editing"
									class="desktop-tile__move"
									type="button"
									:aria-label="t('desktop.move', { title: tileLabel(tile) })"
									:aria-keyshortcuts="pages.length > 1 ? 'PageUp PageDown' : undefined"
									:data-ui-tooltip="t('desktop.move', { title: tileLabel(tile) })"
									@keydown="(event) => moveByKeyboard(event, tile, nudge)"
								/>
								<span v-show="editing" class="desktop-tile__resize" aria-hidden="true">
									<MoveDiagonal2 :size="18" />
								</span>
								<button
									v-if="editing && !launchers.has(tile.key)"
									class="desktop-tile__remove"
									type="button"
									:aria-label="t('desktop.removeTile', { title: tileLabel(tile) })"
									:data-ui-tooltip="t('desktop.removeTile', { title: tileLabel(tile) })"
									@click="desktop.remove(profile, tile.key)"
								>
									<X :size="16" />
								</button>
							</div>
						</template>
					</DesktopGrid>
				</TransitionGroup>
			</div>
			<footer ref="pagination" class="desktop-pagination" data-ui-selection="none">
				<div
					class="desktop-bar"
					:data-editing="editing || undefined"
					:data-single-page="(displayPages.length <= 1 && !editing) || undefined"
				>
					<DesktopStylePopover
						v-model:open="styleOpen"
						:trigger="styleTrigger"
						:style-value="desktopStyle"
						:theme="theme"
						:wallpaper="wallpaper"
						@update:style-value="(value) => (desktopStyle = value)"
						@update:theme="emit('update:theme', $event)"
						@update:wallpaper="emit('update:wallpaper', $event)"
					/>
					<PaginationRoot
						class="desktop-pages"
						:class="{ 'desktop-pages--dots': !numberedPages }"
						:page="currentDisplayIndex + 1"
						:total="displayPages.length"
						:items-per-page="1"
						:sibling-count="numberedPages ? 1 : 2"
						:show-edges="numberedPages"
						:aria-label="t('desktop.pages')"
						@update:page="(index) => turnDisplay(displayPages[index - 1]!)"
					>
						<button
							v-if="profile !== 'compact'"
							type="button"
							:aria-label="t('desktop.previousPage')"
							:data-ui-tooltip="t('desktop.previousPage')"
							:disabled="displayPages.length === 1"
							@click="stepPage(-1)"
						>
							<ChevronLeft :size="16" />
						</button>
						<PaginationList v-slot="{ items }" class="desktop-pages__list">
							<template
								v-for="(item, index) in items"
								:key="item.type === 'page' ? displayPages[item.value - 1]!.key : 'ellipsis:' + index"
							>
								<div
									v-if="item.type === 'page'"
									class="desktop-pages__item"
									:class="{ 'is-editing': editing }"
								>
									<PaginationListItem
										v-if="item.type === 'page'"
										:value="item.value"
										:aria-label="t('desktop.pageNumber', { page: item.value })"
										:data-page-drop="
											editing && displayPages[item.value - 1]!.pageId !== page.id
												? displayPages[item.value - 1]!.pageId
												: undefined
										"
										:data-drop-target="
											dropPageId === displayPages[item.value - 1]!.pageId || undefined
										"
										:class="{
											'desktop-pages__dot': !numberedPages,
											'desktop-pages__dot--edge':
												!numberedPages &&
												((index === 0 && item.value > 1) ||
													(index === items.length - 1 && item.value < displayPages.length)),
										}"
									>
										<span>{{ numberedPages ? n(item.value) : '' }}</span>
									</PaginationListItem>
									<button
										v-if="editing"
										class="desktop-pages__remove"
										type="button"
										:aria-label="t('desktop.removePage', { page: item.value })"
										:data-ui-tooltip="t('desktop.removePage', { page: item.value })"
										:disabled="pages.length === 1"
										@click="desktop.removePage(profile, displayPages[item.value - 1]!.pageId)"
									>
										<span><X :size="11" /></span>
									</button>
								</div>
								<span v-else class="desktop-pages__ellipsis" aria-hidden="true">…</span>
							</template>
						</PaginationList>
						<button
							v-if="profile !== 'compact'"
							type="button"
							:aria-label="t('desktop.nextPage')"
							:data-ui-tooltip="t('desktop.nextPage')"
							:disabled="displayPages.length === 1"
							@click="stepPage(1)"
						>
							<ChevronRight :size="16" />
						</button>
						<UiButton
							v-if="editing"
							class="desktop-pages__add"
							appearance="ghost"
							icon-only
							:aria-label="t('desktop.addPage')"
							@click="desktop.addPage(profile)"
							><Plus :size="15"
						/></UiButton>
						<span
							class="desktop-pages__summary"
							role="status"
							:aria-label="
								t('desktop.pageStatus', { page: currentDisplayIndex + 1, total: displayPages.length })
							"
						>
							{{ n(currentDisplayIndex + 1) }} / {{ n(displayPages.length) }}
						</span>
					</PaginationRoot>
					<span class="desktop-bar__sep" aria-hidden="true" />
					<button
						ref="styleTrigger"
						type="button"
						class="desktop-bar__style-btn"
						:aria-expanded="styleOpen"
						:aria-label="t('desktop.styleButton')"
						:data-ui-tooltip="t('desktop.styleButton')"
						@click="styleOpen = !styleOpen"
					>
						<Palette :size="16" :stroke-width="1.8" aria-hidden="true" />
						<span class="desktop-bar__style-dot" :data-style="desktopStyle" aria-hidden="true" />
					</button>
				</div>
			</footer>
		</main>
		<WindowLayer :profile="profile" :windows="windows" :log="log" :escape-action="escapeAction">
			<template #blocked="{ application }">
				<slot name="blocked-window" :application="application" :open-application="openApplication" />
			</template>
			<template #default="{ application, minimized }"
				><slot
					name="window"
					:application="application"
					:minimized="minimized"
					:open-application="openApplication"
			/></template>
		</WindowLayer>
		<DesktopDock
			v-model:editing="editing"
			:windows="windows"
			:pins="desktop.pins.value"
			:applications="launchers"
			@add="adding = true"
			@prepare="preloads.prepare"
			@open="toggleApplication"
		/>

		<UiDialog v-model:open="adding" :title="t('desktop.addTile')" :close-label="t('closeApplication')">
			<p v-if="!addable.length">{{ t('desktop.noTiles') }}</p>
			<UiList v-else>
				<UiListItem v-for="item in addable" :key="item.key" :title="tileLabel(item)">
					<template #actions
						><UiButton
							density="compact"
							@click="
								desktop.add(profile, item);
								adding = false;
							"
							>{{ t('desktop.addTile') }}</UiButton
						></template
					>
				</UiListItem>
			</UiList>
		</UiDialog>
	</div>
</template>

<style scoped>
	.desktop-shell {
		position: relative;
		isolation: isolate;
		height: 100dvh;
		overflow: hidden;
		background: var(--ui-background);
	}
	/* 复杂多层渐进壁纸提升到独立静态合成层，悬停、翻页和工具栏滑动不再触发整屏重绘。 */
	.desktop-shell::before {
		content: '';
		position: absolute;
		inset: 0;
		z-index: 0;
		background: var(--ui-desktop-background, light-dark(#e9e3ee, #211a2c));
		contain: strict;
		transform: translateZ(0);
		pointer-events: none;
	}
	.desktop-main {
		position: relative;
		z-index: 1;
		--desktop-top-inset: 28px;
		display: flex;
		flex-direction: column;
		max-width: var(--desktop-max-width);
		height: 100%;
		min-height: 0;
		margin: auto;
		padding: max(var(--desktop-top-inset), env(safe-area-inset-top))
			max(var(--desktop-padding-inline, 32px), env(safe-area-inset-right)) env(safe-area-inset-bottom)
			max(var(--desktop-padding-inline, 32px), env(safe-area-inset-left));
	}
	:where(.desktop-shell[data-profile='compact']) .desktop-main {
		--desktop-top-inset: 20px;
	}
	@media (max-width: 359px) {
		.desktop-shell[data-profile='compact'] .desktop-main {
			padding-inline: max(16px, env(safe-area-inset-left)) max(16px, env(safe-area-inset-right));
		}
	}
	.desktop-grid-frame {
		position: relative;
		display: flex;
		flex: 1;
		min-height: 0;
		overflow: clip;
	}
	.desktop-grid-frame > .desktop-grid-page {
		position: absolute;
		inset: 0;
		min-width: 0;
		contain: layout style;
	}
	.desktop-grid-frame[data-dragging],
	.desktop-grid-frame[data-dragging] > .desktop-grid-page {
		overflow: visible;
	}
	.desktop-grid-frame[data-dragging] + .desktop-pagination {
		position: relative;
		z-index: 1;
	}
	.desktop-grid-frame[data-editing-overflow] > .desktop-grid-page {
		overflow-x: hidden;
		overflow-y: auto;
	}
	.desktop-grid-frame > .desktop-grid-page[data-drag-source] {
		z-index: 1;
		visibility: hidden;
		pointer-events: none;
	}
	.desktop-grid-page[data-drag-source] :deep(.ui-draggable-dragging) {
		visibility: visible;
	}
	.desktop-tile {
		position: relative;
		flex: 1;
		min-width: 0;
		min-height: 0;
	}
	.desktop-tile,
	.desktop-tile__content {
		border-radius: inherit;
	}
	.desktop-tile__content {
		width: 100%;
		height: 100%;
		container-type: size;
	}
	.desktop-widget {
		width: 100%;
		height: 100%;
		padding: 12px;
		background: color-mix(in srgb, var(--ui-surface) 84%, transparent);
	}
	.desktop-tile__placeholder {
		display: grid;
		place-content: center;
		justify-items: center;
		gap: 6px;
		width: 100%;
		height: 100%;
		color: var(--ui-muted);
		background: color-mix(in srgb, var(--ui-surface) 57%, transparent);
		font-size: 12px;
	}
	.is-editing .desktop-tile__content {
		pointer-events: none;
	}
	.desktop-tile__move,
	.desktop-tile__remove {
		position: absolute;
		z-index: 2;
		top: 7px;
		display: grid;
		place-items: center;
		width: 28px;
		height: 28px;
		padding: 0;
		border: 1px solid var(--ui-border);
		border-radius: 8px;
		background: var(--ui-surface);
		color: var(--ui-muted);
	}
	/* An edit-only surface captures the whole card, including plugin content.
	 * Explicit controls remain above it; the existing gesture/keyboard handling stays shared. */
	.desktop-tile__move {
		inset: 0;
		z-index: 1;
		width: 100%;
		height: 100%;
		border: 0;
		border-radius: inherit;
		background: transparent;
		cursor: grab;
		touch-action: none;
	}
	.desktop-tile__move:focus-visible {
		outline: 2px solid var(--ui-primary);
		outline-offset: -3px;
	}
	.desktop-tile__remove {
		right: 8px;
		top: 8px;
		border-radius: 50%;
		border-color: color-mix(in srgb, var(--ui-danger) 24%, var(--ui-border));
		background: var(--ui-surface);
		box-shadow: 0 3px 10px rgba(0, 0, 0, 0.12);
		cursor: pointer;
		color: var(--ui-danger);
	}
	.desktop-tile.is-editing {
		outline: 1.5px dashed color-mix(in srgb, var(--ui-primary) 54%, transparent);
		outline-offset: -1.5px;
	}
	.desktop-tile.is-editing:has(.desktop-tile__content) {
		background: color-mix(in srgb, var(--ui-surface) 44%, transparent);
	}
	.desktop-tile__resize {
		position: absolute;
		z-index: 2;
		display: grid;
		place-items: center;
		padding: 0;
		border: 1px solid color-mix(in srgb, var(--ui-border) 75%, transparent);
		color: var(--ui-primary);
		cursor: nwse-resize;
		width: 36px;
		height: 36px;
		right: 6px;
		bottom: 6px;
		border-radius: 12px;
		background: var(--ui-surface);
		box-shadow:
			0 4px 12px -3px light-dark(rgba(40, 30, 72, 0.16), rgba(0, 0, 0, 0.42)),
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.8));
		transform: none;

		touch-action: none;
	}

	.desktop-pagination {
		display: flex;
		align-items: center;
		justify-content: center;
		flex-shrink: 0;
		min-width: 0;
		height: 62px;
	}
	@media (orientation: landscape) and (max-height: 480px) {
		.desktop-main {
			--desktop-top-inset: 16px;
		}
		.desktop-pagination {
			height: 48px;
		}
	}
	.desktop-bar {
		position: relative;
		display: inline-flex;
		align-items: center;
		gap: 4px;
		max-width: 100%;
		padding: 4px 6px;
		border: 1px solid var(--ui-desktop-pill-border, color-mix(in srgb, var(--ui-border) 62%, transparent));
		border-radius: 999px;
		background: var(--ui-desktop-pill-bg, color-mix(in srgb, var(--ui-surface) 84%, transparent));
		box-shadow: var(--ui-desktop-pill-shadow, 0 8px 26px #33224c12);
		backdrop-filter: var(--ui-desktop-pill-blur, blur(12px));
		-webkit-backdrop-filter: var(--ui-desktop-pill-blur, blur(12px));
		transition: border-color var(--ui-motion-duration);
	}
	.desktop-bar[data-editing] {
		border-color: color-mix(in srgb, var(--ui-primary) 42%, var(--ui-desktop-pill-border, var(--ui-border)));
	}
	.desktop-bar[data-single-page] .desktop-pages :deep(button:disabled) {
		min-width: 22px;
		opacity: 0.22;
	}
	.desktop-bar__sep {
		width: 1px;
		height: 18px;
		flex: none;
		background: color-mix(in srgb, var(--ui-border) 78%, transparent);
		margin-inline: 2px;
	}
	.desktop-bar__style-btn {
		position: relative;
		display: inline-grid;
		place-items: center;
		width: 34px;
		height: 34px;
		flex: none;
		padding: 0;
		border: 0;
		border-radius: 50%;
		background: transparent;
		color: var(--ui-muted);
		cursor: pointer;
		transition:
			background var(--ui-motion-duration),
			color var(--ui-motion-duration),
			transform var(--ui-motion-duration);
	}
	.desktop-bar__style-btn:hover,
	.desktop-bar__style-btn[aria-expanded='true'] {
		background: color-mix(in srgb, var(--ui-primary) 13%, transparent);
		color: var(--ui-primary);
	}
	.desktop-bar__style-btn:active {
		transform: scale3d(0.94, 0.94, 1);
	}
	.desktop-bar__style-dot {
		position: absolute;
		right: 5px;
		bottom: 5px;
		width: 7px;
		height: 7px;
		border-radius: 50%;
		box-shadow: 0 0 0 1.5px var(--ui-surface);
		background: linear-gradient(135deg, #e4b4ca, #7752b4);
	}
	.desktop-bar__style-dot[data-style='glass'] {
		background: linear-gradient(135deg, #8bd8f6, #6355d4);
	}
	.desktop-bar__style-dot[data-style='ceramic'] {
		background: linear-gradient(135deg, #dbe2f5, #5762d5);
	}
	.desktop-bar__style-dot[data-style='cream'] {
		background: linear-gradient(135deg, #f3dec6, #b05c40);
	}
	.desktop-pages {
		position: relative;
		display: flex;
		align-items: center;
		gap: 2px;
		min-width: 0;
		max-width: 100%;
		color: var(--ui-muted);
	}
	.desktop-pages :deep(button) {
		display: grid;
		place-items: center;
		flex-shrink: 0;
		min-width: 30px;
		height: 34px;
		border: 0;
		border-radius: 999px;
		background: transparent;
		color: inherit;
		box-shadow: none;
		backdrop-filter: none;
		cursor: pointer;
		transition:
			background var(--ui-motion-duration),
			color var(--ui-motion-duration);
	}
	.desktop-pages :deep(button):enabled:hover {
		background: color-mix(in srgb, var(--ui-text) 6%, transparent);
		color: var(--ui-text);
	}
	.desktop-pages :deep(button):disabled {
		opacity: 0.3;
		cursor: default;
	}
	.desktop-pages__add {
		min-width: 30px;
		height: 30px;
		margin-inline-start: 2px;
		border-radius: 999px;
		color: var(--ui-primary);
		background: color-mix(in srgb, var(--ui-primary) 12%, transparent);
	}
	.desktop-pages__add:hover {
		background: color-mix(in srgb, var(--ui-primary) 20%, transparent);
	}
	.desktop-pages__list {
		display: flex;
		align-items: center;
		min-width: 0;
	}
	.desktop-pages__list :deep(button span) {
		display: grid;
		place-items: center;
		width: 26px;
		height: 26px;
		border-radius: 999px;
		font-family: var(--ui-font-numeral);
		font-size: 12px;
		font-weight: 700;
		font-variant-numeric: tabular-nums;
	}
	.desktop-pages__ellipsis {
		width: 24px;
		text-align: center;
	}
	.desktop-pages__summary {
		position: absolute;
		width: 1px;
		height: 1px;
		padding: 0;
		overflow: hidden;
		clip-path: inset(50%);
	}
	.desktop-pages :deep([aria-current='page'] span) {
		color: var(--ui-primary);
		background: color-mix(in srgb, var(--ui-primary) 13%, transparent);
		font-weight: 650;
	}
	.desktop-pages :deep([data-drop-target] span) {
		color: var(--ui-primary);
		background: color-mix(in srgb, var(--ui-primary) 16%, var(--ui-surface));
		outline: 1px solid var(--ui-primary);
	}
	.desktop-pages--dots {
		padding: 0 9px;
	}
	.desktop-pages--dots :deep(button) {
		min-width: 24px;
		height: 32px;
	}
	.desktop-pages--dots :deep(.desktop-pages__dot span) {
		width: 5px;
		height: 5px;
		border-radius: 999px;
		background: color-mix(in srgb, var(--ui-muted) 40%, transparent);
		transition:
			width var(--ui-motion-duration),
			background var(--ui-motion-duration);
	}
	.desktop-pages--dots .desktop-pages__dot--edge span {
		width: 3.5px;
		height: 3.5px;
		opacity: 0.55;
	}
	:deep(.desktop-pages__dot[aria-current='page'] span) {
		width: 18px;
		background: var(--ui-primary);
	}

	.desktop-pages__item {
		position: relative;
	}
	.desktop-pages__item.is-editing {
		margin-inline: 4px;
	}
	.desktop-pages .desktop-pages__remove {
		position: absolute;
		top: -7px;
		right: -8px;
		width: 28px;
		min-width: 28px;
		height: 28px;
		transition: opacity var(--ui-motion-duration);
	}
	.desktop-pages .desktop-pages__remove:disabled {
		opacity: 0;
		pointer-events: none;
	}
	.desktop-pages__list .desktop-pages__remove span {
		display: grid;
		place-items: center;
		width: 16px;
		height: 16px;
		border: 1px solid var(--ui-border);
		border-radius: 50%;
		background: var(--ui-surface);
		color: var(--ui-muted);
	}
	.desktop-pages__remove:enabled:hover span {
		color: var(--ui-primary);
		border-color: currentColor;
	}
</style>
