<script setup lang="ts">
	import { LoaderCircle, Plus, X } from '@lucide/vue';
	import { useResizeObserver } from '@vueuse/core';
	import { TabsList, TabsRoot, TabsTrigger } from 'reka-ui';
	import { useI18n } from 'vue-i18n';
	import { computed, onScopeDispose, ref, watch, type Component } from 'vue';
	import { UiButton, UiContextMenu, UiDropdownMenu } from '../../ui/components/ui-components-api.js';
	import { useUiMotion } from '../../ui/motion/ui-motion-api.js';
	import type { WindowChrome } from './window-chrome.js';

	const { chrome, title, compact, icon, color } = defineProps<{
		chrome: WindowChrome;
		title: string;
		compact: boolean;
		icon?: Component;
		color?: string;
	}>();
	const { t } = useI18n({ useScope: 'global' });
	const { fadeIn } = useUiMotion();
	const tabs = computed(() => chrome.tabs.value);
	const tabsList = ref<{ $el?: HTMLElement }>();

	function revealActiveTab() {
		const activeTab = tabsList.value?.$el?.querySelector<HTMLElement>(".window-tab[data-active='true']");
		activeTab?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
		return activeTab;
	}

	useResizeObserver(
		() => tabsList.value?.$el,
		([entry]) => {
			if (entry.target.scrollWidth > entry.target.clientWidth) revealActiveTab();
		},
	);
	watch(
		[() => tabs.value?.activeId, () => tabs.value?.items.length, () => tabs.value?.id],
		([activeId], [previousId]) => {
			const activeTab = revealActiveTab();
			const label = activeTab?.querySelector<HTMLElement>('.window-tab__label');
			if (label && previousId !== undefined && activeId !== previousId) fadeIn(label);
		},
		{ flush: 'post' },
	);

	// Fullscreen touch tabs use native momentum scrolling. Draggable windows
	// disable touch gestures and need pointer-based scrolling instead.
	let gesture:
		| { list: HTMLElement; id: number; x: number; y: number; left: number; scaleX: number; dragging: boolean }
		| undefined;
	let suppressClick = false;

	function beginScroll(event: PointerEvent) {
		if (!event.isPrimary || event.button !== 0) return;
		endScroll();
		suppressClick = false;
		if (compact && event.pointerType === 'touch') return;
		const list = event.currentTarget as HTMLElement;
		if (list.scrollWidth <= list.clientWidth) return;
		const width = list.getBoundingClientRect().width;
		if (!width) return;
		gesture = {
			list,
			id: event.pointerId,
			x: event.clientX,
			y: event.clientY,
			left: list.scrollLeft,
			scaleX: list.offsetWidth / width,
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
		current.list.scrollLeft = current.left - dx * current.scaleX;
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
		v-if="tabs && (tabs.items.length || tabs.addLabel)"
		:key="tabs.id"
		:model-value="tabs.activeId"
		activation-mode="manual"
		class="window-tabs"
		:class="{ 'is-compact': compact }"
		@update:model-value="(value) => chrome.tab(tabs!.id, 'select', String(value))"
	>
		<slot v-if="!tabs.items.length" />
		<span v-else-if="icon && !compact" class="window-tabs__badge" :title="title" aria-hidden="true">
			<component :is="icon" :size="15" :style="{ color }" />
		</span>
		<TabsList
			v-if="tabs.items.length"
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
					:data-active="tab.id === tabs.activeId"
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
	<div v-if="chrome.actions.value.length" class="window-actions window-titlebar-actions">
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
						<component :is="action.icon" :size="13" />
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
				:title="action.tooltip?.text ?? action.label"
				:data-ui-tooltip-toggle="action.tooltip ? '' : undefined"
				:disabled="action.disabled || busy"
				@ui-tooltip-open-change="action.tooltip?.onOpenChange?.(($event as CustomEvent<boolean>).detail)"
				@click="!action.tooltip && chrome.action(registration, action.id)"
			>
				<span v-if="action.icon" class="window-actions__icon" aria-hidden="true">
					<component :is="action.icon" :size="13" />
				</span>
				<template v-else>{{ action.label }}</template>
			</UiButton>
		</template>
	</div>
</template>

<style scoped>
	.window-tabs {
		--_tab-add-space: 0px;
		--_tab-height: min(30px, calc(var(--_titlebar-height, 44px) - 10px));
		display: flex;
		align-items: center;
		flex: 1;
		gap: 6px;
		min-width: 0;
		container-type: inline-size;
	}
	.window-tabs__badge {
		display: grid;
		place-items: center;
		flex: none;
		inline-size: 25px;
		block-size: 25px;
		border-radius: 8px;
		color: var(--ui-primary);
		background: color-mix(in srgb, var(--ui-primary) 11%, transparent);
		box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--ui-primary) 15%, transparent);
	}
	.window-tabs:has(> [data-ui='button']) {
		--_tab-add-space: calc(var(--ui-button-height, 28px) + 6px);
	}
	.window-tabs__list {
		--_tab-radius: 9px;
		--_tab-gap: 3px;
		display: flex;
		align-items: center;
		gap: var(--_tab-gap);
		min-width: 0;
		flex-wrap: nowrap;
		overflow: auto hidden;
		padding-inline: 1px;
		scroll-padding-inline: 4px;
		scrollbar-width: none;
		overscroll-behavior-x: contain;
		touch-action: none;
		user-select: none;
	}
	.window-tabs.is-compact .window-tabs__list {
		touch-action: pan-x;
	}
	.window-tabs__list[data-dragging],
	.window-tabs__list[data-dragging] * {
		cursor: grabbing;
	}

	.window-tab {
		position: relative;
		isolation: isolate;
		display: flex;
		align-items: center;
		flex: none;
		block-size: var(--_tab-height);
		max-width: clamp(80px, calc(100cqi - var(--_tab-add-space) - 36px), 196px);
		border: 1px solid transparent;
		border-radius: var(--_tab-radius);
		color: color-mix(in srgb, var(--ui-text) 28%, var(--ui-muted));
		transition:
			background-color var(--ui-motion-duration, 140ms) ease,
			border-color var(--ui-motion-duration, 140ms) ease,
			box-shadow var(--ui-motion-duration, 140ms) ease,
			color var(--ui-motion-duration, 140ms) ease;
	}
	.window-tab[data-active='false'] + .window-tab[data-active='false']::before {
		position: absolute;
		inset-block: 0;
		inset-inline-start: calc((var(--_tab-gap) + 3px) / -2);
		inline-size: 1px;
		block-size: min(14px, 46%);
		margin-block: auto;
		border-radius: 1px;
		background: color-mix(in srgb, var(--ui-text) 18%, transparent);
		pointer-events: none;
		content: '';
		transition: opacity var(--ui-motion-duration, 140ms) ease;
	}
	@media (hover: hover) {
		.window-tab[data-active='false']:hover {
			background: color-mix(in srgb, var(--ui-text) 5.5%, transparent);
			color: var(--ui-text);
		}
		.window-tab[data-active='false']:hover::before,
		.window-tab:hover + .window-tab[data-active='false']::before {
			opacity: 0;
		}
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
	.window-tab:is([data-tone='warning'], [data-tone='danger']) {
		color: var(--ui-text);
	}
	.window-tab[data-active='true'] {
		z-index: 1;
		border-color: color-mix(in srgb, var(--_tab-tone, var(--ui-primary)) 22%, var(--ui-border));
		background: var(--_window-tab-surface, var(--ui-surface));
		color: var(--ui-text);
		box-shadow:
			0 2px 8px -4px light-dark(rgba(34, 24, 68, 0.18), rgba(0, 0, 0, 0.5)),
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.85));
	}
	.window-tab[data-active='true']::after {
		position: absolute;
		inset-inline: 11px;
		inset-block-end: 0;
		block-size: 2px;
		border-radius: 999px;
		background: color-mix(in srgb, var(--_tab-tone, var(--ui-primary)) 78%, transparent);
		pointer-events: none;
		content: '';
	}
	.window-tab__dot {
		width: 6.5px;
		height: 6.5px;
		border-radius: 50%;
		background: var(--_tab-tone);
		flex: none;
		transition: box-shadow var(--ui-motion-duration, 150ms) ease;
	}
	.window-tab[data-active='true'] .window-tab__dot,
	.window-tab:is([data-tone='warning'], [data-tone='danger']) .window-tab__dot {
		box-shadow: 0 0 0 2.5px color-mix(in srgb, var(--_tab-tone) 18%, transparent);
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
			animation: window-tab-spin calc(1s * var(--ui-motion-scale, 1)) linear infinite;
		}
	}
	.window-tab__trigger {
		display: flex;
		align-items: center;
		gap: 6.5px;
		min-width: 0;
		background: none;
		border: 0;
		color: inherit;
		height: 100%;
		padding: 0 10px;
		font: inherit;
		font-size: 12.5px;
		font-weight: 500;
		line-height: 18px;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
		cursor: pointer;
	}
	.window-tab[data-active='true'] .window-tab__trigger {
		font-weight: 620;
	}
	.window-tab:has(> [data-ui='button']) .window-tab__trigger {
		padding-inline-end: 4px;
	}
	.window-tab__label {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.window-tab > :deep([data-ui='button']) {
		flex: none;
		--ui-button-height: 20px;
		--ui-button-radius: 6px;
		margin-inline-end: 4px;
		opacity: 0.45;
		transition:
			opacity var(--ui-motion-duration, 120ms) ease,
			background-color var(--ui-motion-duration, 120ms) ease;
	}
	.window-tab:hover > :deep([data-ui='button']),
	.window-tab:focus-within > :deep([data-ui='button']),
	.window-tab[data-active='true'] > :deep([data-ui='button']) {
		opacity: 0.85;
	}
	.window-tab > :deep([data-ui='button']:hover) {
		opacity: 1;
	}
	.window-tabs > :deep([data-ui='button']) {
		flex: none;
		align-self: center;
		--ui-button-height: 26px;
		--ui-button-radius: 8px;
		color: var(--ui-muted);
	}
	.window-tabs > :deep([data-ui='button']:hover) {
		color: var(--ui-text);
	}
	.window-tab__trigger:focus-visible {
		outline-offset: -2px;
	}
	.window-actions {
		margin-inline-start: auto;
	}
	.window-actions__icon {
		display: grid;
		place-items: center;
		inline-size: var(--_titlebar-action-icon);
		block-size: var(--_titlebar-action-icon);
	}
</style>
