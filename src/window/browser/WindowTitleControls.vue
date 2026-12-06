<script setup lang="ts">
	import { LoaderCircle, Plus, X } from '@lucide/vue';
	import { TabsList, TabsRoot, TabsTrigger } from 'reka-ui';
	import { useI18n } from 'vue-i18n';
	import { computed, nextTick, onScopeDispose, ref, watch } from 'vue';
	import { UiButton, UiContextMenu, UiDropdownMenu } from '../../ui/browser/ui-components-api.js';
	import type { WindowChrome } from './window-chrome.js';

	const { chrome, title } = defineProps<{ chrome: WindowChrome; title: string }>();
	const { t } = useI18n({ useScope: 'global' });
	const tabs = computed(() => chrome.tabs.value);
	const tabsList = ref<{ $el?: HTMLElement }>();

	watch(
		() => [chrome.tabs.value?.activeId, chrome.tabs.value?.items.length] as const,
		async () => {
			await nextTick();
			const activeTab = tabsList.value?.$el?.querySelector<HTMLElement>(".window-tab:has([data-state='active'])");
			activeTab?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
		},
	);

	// The titlebar disables native touch gestures for window dragging. Handle
	// horizontal movement here for mouse, touch and pen at every viewport size.
	let gesture: { list: HTMLElement; id: number; x: number; y: number; left: number; dragging: boolean } | undefined;
	let suppressClick = false;

	function beginScroll(event: PointerEvent) {
		if (!event.isPrimary || event.button !== 0) return;
		endScroll();
		suppressClick = false;
		const list = event.currentTarget as HTMLElement;
		if (list.scrollWidth <= list.clientWidth) return;
		gesture = {
			list,
			id: event.pointerId,
			x: event.clientX,
			y: event.clientY,
			left: list.scrollLeft,
			dragging: false,
		};
		window.addEventListener('pointermove', moveScroll);
		window.addEventListener('pointerup', endScroll);
		window.addEventListener('pointercancel', endScroll);
	}

	function moveScroll(event: PointerEvent) {
		const current = gesture;
		if (!current || event.pointerId !== current.id) return;
		const dx = event.clientX - current.x;
		if (!current.dragging) {
			if (Math.abs(dx) < 6 || Math.abs(dx) < Math.abs(event.clientY - current.y)) return;
			current.dragging = true;
			suppressClick = true;
			current.list.dataset.dragging = '';
			if (current.list.isConnected) current.list.setPointerCapture(event.pointerId);
		}
		event.preventDefault();
		current.list.scrollLeft = current.left - dx;
	}

	function endScroll(event?: PointerEvent) {
		if (event && event.pointerId !== gesture?.id) return;
		const current = gesture;
		gesture = undefined;
		if (current) {
			delete current.list.dataset.dragging;
			if (current.list.hasPointerCapture(current.id)) current.list.releasePointerCapture(current.id);
		}
		window.removeEventListener('pointermove', moveScroll);
		window.removeEventListener('pointerup', endScroll);
		window.removeEventListener('pointercancel', endScroll);
	}

	function filterClick(event: MouseEvent) {
		if (!suppressClick || event.detail === 0) return;
		suppressClick = false;
		event.preventDefault();
		event.stopImmediatePropagation();
	}

	function scrollWheel(event: WheelEvent) {
		const list = event.currentTarget as HTMLElement;
		if (event.ctrlKey || event.metaKey || list.scrollWidth <= list.clientWidth) return;
		const delta = Math.abs(event.deltaX) >= Math.abs(event.deltaY) ? event.deltaX : event.deltaY;
		const pixels = delta * (event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? list.clientWidth : 1);
		if (!pixels) return;
		event.preventDefault();
		list.scrollLeft += pixels;
	}

	onScopeDispose(() => endScroll());
</script>

<template>
	<TabsRoot
		v-if="tabs"
		:key="tabs.id"
		:model-value="tabs.activeId"
		activation-mode="manual"
		class="window-tabs"
		@update:model-value="(value) => chrome.tab(tabs!.id, 'select', String(value))"
	>
		<TabsList
			ref="tabsList"
			class="window-tabs__list"
			:aria-label="title"
			@pointerdown="beginScroll"
			@click.capture="filterClick"
			@wheel="scrollWheel"
		>
			<UiContextMenu
				v-for="tab in tabs.items"
				:key="tab.id"
				:items="tab.menu ?? []"
				:disabled="tab.disabled || !tab.menu?.length"
				@select="(id) => chrome.tab(tabs!.id, 'menu', tab.id, id)"
			>
				<div
					class="window-tab"
					:data-tone="tab.status?.tone"
					:data-ui-tooltip="tab.status ? tab.label + ' · ' + tab.status.label : undefined"
				>
					<TabsTrigger
						:value="tab.id"
						:disabled="tab.disabled"
						class="window-tab__trigger"
						:aria-description="tab.status?.label"
						@mousedown.capture.prevent
						@click="
							(event: MouseEvent) => {
								if (event.detail) {
									(event.currentTarget as HTMLElement).focus({ preventScroll: true });
									chrome.tab(tabs!.id, 'select', tab.id);
								}
							}
						"
					>
						<LoaderCircle
							v-if="tab.status?.busy"
							class="window-tab__spinner"
							:size="13"
							aria-hidden="true"
						/>
						<span v-else-if="tab.status" class="window-tab__dot" aria-hidden="true" />
						<span class="window-tab__label">{{ tab.label }}</span>
					</TabsTrigger>
					<UiButton
						v-if="tab.closable"
						appearance="ghost"
						density="compact"
						icon-only
						:disabled="tab.disabled"
						:aria-label="t('desktop.closeTab', { title: tab.label })"
						@click="chrome.tab(tabs!.id, 'close', tab.id)"
						><X :size="13"
					/></UiButton>
				</div>
			</UiContextMenu>
		</TabsList>
		<UiButton
			v-if="tabs.addLabel"
			appearance="ghost"
			density="compact"
			icon-only
			:aria-label="tabs.addLabel"
			:title="tabs.addLabel"
			@click="chrome.tab(tabs!.id, 'add')"
			><Plus :size="16"
		/></UiButton>
	</TabsRoot>
	<slot v-else />
	<div v-if="chrome.actions.value.length" class="window-actions">
		<template v-for="{ registration, action, key, busy } in chrome.actions.value" :key="key">
			<UiDropdownMenu
				v-if="action.items"
				:items="action.items"
				:transition="action.menuTransition"
				@select="(id) => chrome.action(registration, action.id, id)"
			>
				<UiButton
					appearance="ghost"
					density="compact"
					:icon-only="!!action.icon"
					:aria-label="action.label"
					:title="action.label"
					:disabled="action.disabled || busy"
				>
					<span v-if="action.icon" class="window-actions__icon" aria-hidden="true">
						<component :is="action.icon" :size="16" />
					</span>
					<template v-else>{{ action.label }}</template>
				</UiButton>
			</UiDropdownMenu>
			<UiButton
				v-else
				appearance="ghost"
				density="compact"
				:icon-only="!!action.icon"
				:aria-label="action.label"
				:title="action.label"
				:disabled="action.disabled || busy"
				@click="chrome.action(registration, action.id)"
			>
				<span v-if="action.icon" class="window-actions__icon" aria-hidden="true">
					<component :is="action.icon" :size="16" />
				</span>
				<template v-else>{{ action.label }}</template>
			</UiButton>
		</template>
	</div>
</template>

<style scoped>
	.window-tabs {
		--_tab-add-space: 0px;
		display: flex;
		align-items: stretch;
		flex: 1;
		gap: 2px;
		min-width: 0;
		container-type: inline-size;
	}
	.window-tabs:has(> [data-ui='button']) {
		--_tab-add-space: calc(var(--ui-button-height) + 2px);
	}
	.window-tabs__list {
		--_tab-curve-size: 10px;
		display: flex;
		align-items: stretch;
		gap: 5px;
		min-width: 0;
		flex-wrap: nowrap;
		overflow: auto hidden;
		padding-inline: var(--_tab-curve-size);
		scroll-padding-inline: var(--_tab-curve-size);
		scrollbar-width: none;
		overscroll-behavior-x: contain;
		touch-action: none;
		user-select: none;
	}
	.window-tabs__list[data-dragging],
	.window-tabs__list[data-dragging] * {
		cursor: grabbing;
	}

	.window-tab {
		position: relative;
		display: flex;
		align-items: center;
		flex: none;
		max-width: clamp(76px, calc(100cqi - var(--_tab-add-space) - 2 * var(--_tab-curve-size)), 210px);
		border-radius: 9px;
		background: color-mix(in srgb, var(--_window-tab-surface) 45%, transparent);
		color: var(--ui-muted);
		transition:
			background var(--ui-motion-duration, 150ms) ease,
			color var(--ui-motion-duration, 150ms) ease;
	}
	.window-tab:not(:has([data-state='active'])):hover {
		background: color-mix(in srgb, var(--_window-tab-surface) 72%, transparent);
		color: var(--ui-text);
	}
	.window-tab[data-tone='success'] {
		--_tab-tone: var(--ui-success);
	}
	.window-tab[data-tone='warning'] {
		--_tab-tone: var(--ui-warning);
	}
	.window-tab[data-tone='info'] {
		--_tab-tone: var(--ui-app-blue, var(--ui-primary));
	}
	.window-tab[data-tone='danger'] {
		--_tab-tone: var(--ui-danger);
	}
	.window-tab[data-tone='neutral'] {
		--_tab-tone: var(--ui-muted);
	}
	.window-tab[data-tone='warning']:not(:has([data-state='active'])),
	.window-tab[data-tone='danger']:not(:has([data-state='active'])) {
		background: color-mix(in srgb, var(--_tab-tone) 12%, transparent);
		color: var(--ui-text);
	}
	.window-tab[data-tone='warning']:not(:has([data-state='active'])):hover,
	.window-tab[data-tone='danger']:not(:has([data-state='active'])):hover {
		background: color-mix(in srgb, var(--_tab-tone) 18%, transparent);
	}
	.window-tab:has([data-state='active']) {
		z-index: 1;
		border-radius: 9px 9px 0 0;
		background: var(--_window-tab-surface);
		color: var(--ui-text);
	}
	.window-tab:has([data-state='active'])::before,
	.window-tab:has([data-state='active'])::after {
		position: absolute;
		bottom: 0;
		width: calc(var(--_tab-curve-size) + 1px);
		height: var(--_tab-curve-size);
		pointer-events: none;
		content: '';
	}
	.window-tab:has([data-state='active'])::before {
		right: calc(100% - 1px);
		background: radial-gradient(
			circle at top left,
			transparent calc(var(--_tab-curve-size) - 0.5px),
			var(--_window-tab-surface) var(--_tab-curve-size)
		);
	}
	.window-tab:has([data-state='active'])::after {
		left: calc(100% - 1px);
		background: radial-gradient(
			circle at top right,
			transparent calc(var(--_tab-curve-size) - 0.5px),
			var(--_window-tab-surface) var(--_tab-curve-size)
		);
	}
	.window-tab[data-tone='warning']:has([data-state='active']),
	.window-tab[data-tone='danger']:has([data-state='active']),
	.window-tab[data-tone='info']:has([data-state='active']) {
		box-shadow: inset 0 2.5px 0 var(--_tab-tone);
	}
	.window-tab__dot {
		width: 7px;
		height: 7px;
		border-radius: 50%;
		background: var(--_tab-tone);
		flex: none;
		transition: box-shadow var(--ui-motion-duration, 150ms) ease;
	}
	.window-tab:has([data-state='active']) .window-tab__dot {
		box-shadow: 0 0 0 3px color-mix(in srgb, var(--_tab-tone) 18%, transparent);
	}
	.window-tab__spinner {
		color: var(--_tab-tone);
		flex: none;
	}
	@keyframes window-tab-spin {
		to {
			transform: rotate(360deg);
		}
	}
	@media (prefers-reduced-motion: no-preference) {
		html:not([data-ui-motion='reduced']) .window-tab__spinner {
			animation: window-tab-spin 1s linear infinite;
		}
	}
	.window-tab__trigger {
		display: flex;
		align-items: center;
		gap: 7px;
		min-width: 0;
		background: none;
		border: 0;
		color: inherit;
		height: 100%;
		padding: 0 9px;
		font: inherit;
		font-size: 13px;
		line-height: 18px;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
		cursor: pointer;
	}
	.window-tab:has([data-state='active']) .window-tab__trigger {
		font-weight: 560;
	}
	.window-tab:has(> [data-ui='button']) .window-tab__trigger {
		padding-inline-end: 6px;
	}
	.window-tab__label {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.window-tab > :deep([data-ui='button']) {
		flex: none;
		--ui-button-height: var(--_window-tab-close-height, min(28px, calc(var(--_titlebar-height) - 12px)));
		margin-inline-end: 1px;
		border-radius: 999px;
		opacity: 0.56;
		transition: opacity var(--ui-motion-duration, 120ms) ease;
	}
	.window-tab:hover > :deep([data-ui='button']),
	.window-tab:focus-within > :deep([data-ui='button']),
	.window-tab:has([data-state='active']) > :deep([data-ui='button']) {
		opacity: 1;
	}
	.window-tabs > :deep([data-ui='button']) {
		flex: none;
		align-self: center;
		border-radius: 999px;
		color: var(--ui-muted);
	}
	.window-tabs > :deep([data-ui='button']:hover) {
		color: var(--ui-text);
	}
	.window-tab__trigger:focus-visible {
		outline-offset: -2px;
	}
	.window-actions {
		--_window-action-icon-size: clamp(16px, calc(var(--_titlebar-height) - 14px), 18px);
		--_window-action-open-border: color-mix(in srgb, var(--ui-primary) 42%, transparent);
		--ui-button-height: min(30px, calc(var(--_titlebar-height) - 6px));
		--ui-button-radius: var(--ui-control-radius, 8px);
		--ui-button-text: var(--ui-muted);
		--ui-button-background: color-mix(in srgb, var(--ui-text) 5%, transparent);
		--ui-button-hover-background: color-mix(in srgb, var(--ui-text) 10%, transparent);
		--ui-button-active-background: color-mix(in srgb, var(--ui-text) 15%, transparent);
		--ui-button-focus-shadow: none;
		--ui-button-disabled-background: transparent;
		--ui-button-disabled-border: transparent;
		--ui-button-disabled-backdrop-filter: none;
		--ui-button-disabled-text: var(--ui-muted);
		--ui-button-disabled-opacity: 0.55;
		position: relative;
		inset-block-start: clamp(-1px, calc(30px - var(--_titlebar-height)), 0px);
		display: flex;
		align-items: center;
		align-self: center;
		gap: 4px;
		margin-inline-start: auto;
		flex: none;
	}
	.window-actions :deep(.ui-button--icon-only) {
		--_window-action-diameter: min(26px, calc(var(--_titlebar-height) - 8px));
		--_window-action-inset: calc((var(--ui-button-height) - var(--_window-action-diameter)) / 2);
		--ui-button-radius: 50%;
		--ui-button-border: transparent;
		--ui-button-hover-border: transparent;
		--ui-button-background-image: none;
		--ui-button-shadow: none;
		--ui-button-hover-shadow: none;
		--ui-button-active-shadow: none;
		--ui-button-backdrop-filter: none;
		/* 透明边框保留点击范围，背景只绘制在内侧圆形区域。 */
		border-width: var(--_window-action-inset);
		background-clip: padding-box;
	}
	.window-actions__icon {
		display: grid;
		place-items: center;
		width: var(--_window-action-icon-size);
		height: var(--_window-action-icon-size);
	}
	.window-actions__icon :deep(svg) {
		width: var(--_window-action-icon-size);
		height: var(--_window-action-icon-size);
		stroke-width: 1.75;
	}
	.window-actions :deep([data-ui='button']:not(:disabled):is(:hover, :focus-visible, [data-state='open'])) {
		--ui-button-text: var(--ui-text);
	}
	.window-actions :deep([data-ui='button']:focus-visible) {
		outline-offset: -2px;
	}
	.window-actions :deep([data-ui='button'][data-state='open']) {
		--ui-button-background: color-mix(in srgb, var(--ui-primary) 16%, transparent);
		--ui-button-hover-background: var(--ui-button-background);
		--ui-button-active-background: var(--ui-button-background);
	}
	.window-actions :deep([data-ui='button']:not(.ui-button--icon-only)[data-state='open']) {
		--ui-button-border: var(--_window-action-open-border);
	}
	.window-actions :deep(.ui-button--icon-only:is(:focus-visible, [data-state='open'])) {
		outline-offset: calc(-1 * var(--_window-action-inset));
	}
	.window-actions :deep(.ui-button--icon-only[data-state='open']:not(:focus-visible)) {
		outline: 1px solid var(--_window-action-open-border);
	}
	@media (pointer: coarse), (hover: none) {
		.window-actions {
			--ui-button-height: min(34px, calc(var(--_titlebar-height) - 6px));
		}
	}
	@media (forced-colors: active) {
		.window-actions :deep(.ui-button--icon-only) {
			--_window-action-inset: 1px;
		}
	}
</style>
