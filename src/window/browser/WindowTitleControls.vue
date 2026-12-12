<script setup lang="ts">
	import { LoaderCircle, Plus, X } from '@lucide/vue';
	import { TabsList, TabsRoot, TabsTrigger } from 'reka-ui';
	import { useI18n } from 'vue-i18n';
	import { computed, nextTick, onScopeDispose, ref, watch } from 'vue';
	import { UiButton, UiContextMenu, UiDropdownMenu } from '../../ui/browser/ui-components-api.js';
	import { useUiMotion } from '../../ui/browser/ui-motion-api.js';
	import type { WindowChrome } from './window-chrome.js';

	const { chrome, title, compact } = defineProps<{ chrome: WindowChrome; title: string; compact: boolean }>();
	const { t } = useI18n({ useScope: 'global' });
	const { fadeIn } = useUiMotion();
	const tabs = computed(() => chrome.tabs.value);
	const tabsList = ref<{ $el?: HTMLElement }>();

	watch(
		() => [chrome.tabs.value?.activeId, chrome.tabs.value?.items.length] as const,
		async ([activeId], [previousId]) => {
			await nextTick();
			if (activeId !== tabs.value?.activeId) return;
			const activeTab = tabsList.value?.$el?.querySelector<HTMLElement>(".window-tab:has([data-state='active'])");
			activeTab?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
			const label = activeTab?.querySelector<HTMLElement>('.window-tab__label');
			if (label && previousId !== undefined && activeId !== previousId) fadeIn(label);
		},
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
		v-if="tabs"
		:key="tabs.id"
		:model-value="tabs.activeId"
		activation-mode="manual"
		class="window-tabs"
		:class="{ 'is-compact': compact }"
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
		--_tab-top-radius: 10px;
		--_tab-bottom-radius: 8px;
		--_tab-gap: 5px;
		--_tab-hover-inset: 0px;
		display: flex;
		align-items: stretch;
		gap: var(--_tab-gap);
		min-width: 0;
		flex-wrap: nowrap;
		overflow: auto hidden;
		padding-inline: var(--_tab-bottom-radius);
		scroll-padding-inline: var(--_tab-bottom-radius);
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
		isolation: isolate;
		display: flex;
		align-items: center;
		flex: none;
		max-width: clamp(76px, calc(100cqi - var(--_tab-add-space) - 2 * var(--_tab-bottom-radius)), 210px);
		color: color-mix(in srgb, var(--ui-text) 25%, var(--ui-muted));
		transition: color var(--ui-motion-duration, 150ms) ease;
	}
	.window-tab:has([data-state='inactive']) + .window-tab:has([data-state='inactive'])::before {
		position: absolute;
		inset-block: 0;
		inset-inline-start: calc((var(--_tab-gap) + 1px) / -2);
		inline-size: 1px;
		block-size: min(16px, 50%);
		margin-block: auto;
		border-radius: 1px;
		background: color-mix(in srgb, var(--ui-text) 24%, transparent);
		pointer-events: none;
		content: '';
		transition: opacity var(--ui-motion-duration, 150ms) ease;
	}
	@media (hover: hover) {
		.window-tabs__list {
			--_tab-hover-inset: clamp(3px, calc(var(--_titlebar-height) - 30px), 6px);
		}
		.window-tab:has([data-state='inactive'])::after {
			position: absolute;
			inset: 0 0 var(--_tab-hover-inset);
			z-index: -1;
			border-radius: var(--_tab-top-radius);
			background: color-mix(in srgb, var(--ui-text) 10%, transparent);
			pointer-events: none;
			opacity: 0;
			content: '';
			transition: opacity var(--ui-motion-duration, 150ms) ease;
		}
		.window-tab:has([data-state='inactive']):hover {
			color: var(--ui-text);
		}
		.window-tab:has([data-state='inactive']):hover::after {
			opacity: 1;
		}
		.window-tab:has([data-state='inactive']):hover::before,
		.window-tab:hover + .window-tab:has([data-state='inactive'])::before {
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
	.window-tab:has([data-state='active']) {
		z-index: 1;
		border-radius: var(--_tab-top-radius) var(--_tab-top-radius) 0 0;
		background: var(--_window-tab-surface);
		color: var(--ui-text);
	}
	.window-tab:has([data-state='active'])::before,
	.window-tab:has([data-state='active'])::after {
		position: absolute;
		bottom: 0;
		width: calc(var(--_tab-bottom-radius) + 1px);
		height: var(--_tab-bottom-radius);
		pointer-events: none;
		content: '';
	}
	.window-tab:has([data-state='active'])::before {
		right: calc(100% - 1px);
		background: radial-gradient(
			circle at top left,
			transparent calc(var(--_tab-bottom-radius) - 0.5px),
			var(--_window-tab-surface) var(--_tab-bottom-radius)
		);
	}
	.window-tab:has([data-state='active'])::after {
		left: calc(100% - 1px);
		background: radial-gradient(
			circle at top right,
			transparent calc(var(--_tab-bottom-radius) - 0.5px),
			var(--_window-tab-surface) var(--_tab-bottom-radius)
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
	.window-tab:has([data-state='active']) .window-tab__dot,
	.window-tab:is([data-tone='warning'], [data-tone='danger']) .window-tab__dot {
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
		padding: 0 9px var(--_tab-hover-inset);
		font: inherit;
		font-size: 13px;
		font-weight: 460;
		line-height: 18px;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
		cursor: pointer;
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
		margin-block-end: var(--_tab-hover-inset);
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
		margin-inline-start: auto;
	}
	.window-actions__icon {
		display: grid;
		place-items: center;
		inline-size: var(--_titlebar-action-icon);
		block-size: var(--_titlebar-action-icon);
	}
	.window-tabs.is-compact .window-tabs__list {
		--_tab-top-radius: 10px;
		--_tab-bottom-radius: 3px;
		--_tab-hover-inset: 0px;
		--_tab-gap: 4px;
		touch-action: pan-x;
	}
	.window-tabs.is-compact .window-tab {
		align-items: center;
	}
	.window-tabs.is-compact .window-tab:has([data-state='active']) {
		border-radius: 0;
		background: transparent;
		box-shadow: inset 0 -2px var(--_tab-tone, var(--ui-primary));
	}
	.window-tabs.is-compact .window-tab:has([data-state='active'])::before,
	.window-tabs.is-compact .window-tab:has([data-state='active'])::after {
		content: none;
	}
	.window-tabs.is-compact .window-tab__trigger {
		padding-inline: 7px;
		font-size: 15px;
	}
	.window-tabs.is-compact .window-tab__trigger[data-state='active'] {
		font-weight: 600;
	}
	.window-tabs.is-compact .window-tab > :deep([data-ui='button'] svg),
	.window-tabs.is-compact > :deep([data-ui='button'] svg) {
		width: 17px;
		height: 17px;
	}
</style>
