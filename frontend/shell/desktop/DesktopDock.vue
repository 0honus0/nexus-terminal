<script setup lang="ts">
	import { Check, ChevronRight, Package, PanelsTopLeft, Pencil, Plus } from '@lucide/vue';
	import { useEventListener, useTimeoutFn } from '@vueuse/core';
	import { computed, nextTick, onScopeDispose, ref } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { UiButton } from '../../ui/ui-base-api.js';
	import type { WindowApi } from '../window/window-api.js';
	import type { WindowApplication } from '../window/window-api.js';

	const { windows, pins, applications } = defineProps<{
		windows: WindowApi;
		pins: readonly string[];
		applications: ReadonlyMap<string, WindowApplication>;
	}>();
	const emit = defineEmits<{ add: []; prepare: [key: string]; open: [key: string, event: MouseEvent] }>();
	const editing = defineModel<boolean>('editing', { required: true });
	const { t } = useI18n({ useScope: 'global' });
	const root = ref<HTMLElement>();
	const reveal = ref<InstanceType<typeof UiButton>>();
	const action = ref<InstanceType<typeof UiButton>>();
	const openMode = ref<'automatic' | 'press'>();
	const expanded = computed(() => openMode.value !== undefined);
	const active = computed(() => windows.active.value);
	const running = computed(() => windows.items.value.filter((item) => !item.closing));
	const keys = computed(() =>
		[...new Set([...pins, ...running.value.map(({ application }) => application.key)])].filter((key) =>
			applications.has(key),
		),
	);

	let swallowTouchClick = false;
	let clearSwallowTimer: ReturnType<typeof setTimeout> | undefined;
	onScopeDispose(() => clearTimeout(clearSwallowTimer));

	useEventListener(
		'pointerdown',
		(event) => {
			if (!expanded.value || !(event.target instanceof Node)) return;
			if (!root.value?.contains(event.target)) {
				openMode.value = undefined;
				if (event.pointerType === 'touch') {
					swallowTouchClick = true;
					clearTimeout(clearSwallowTimer);
					clearSwallowTimer = setTimeout(() => {
						swallowTouchClick = false;
					}, 400);
				}
			} else if (event.pointerType === 'touch') openMode.value = 'press';
		},
		{ capture: true },
	);

	useEventListener(
		'click',
		(event) => {
			if (!swallowTouchClick) return;
			swallowTouchClick = false;
			clearTimeout(clearSwallowTimer);
			event.preventDefault();
			event.stopPropagation();
		},
		{ capture: true },
	);

	const { start: scheduleIdleClose, stop: cancelIdleClose } = useTimeoutFn(
		() => closeIfIdle(document.activeElement, false),
		150,
		{ immediate: false },
	);

	function openAutomatically(): void {
		cancelIdleClose();
		openMode.value ??= 'automatic';
	}

	async function enter(event: FocusEvent): Promise<void> {
		cancelIdleClose();
		const target = event.target;
		if (!(target instanceof HTMLElement) || !target.matches(':focus-visible') || expanded.value) return;
		openAutomatically();
		// 等待 nav 解除 inert，且不要抢走已移至其它控件的焦点。
		await nextTick();
		if (expanded.value && target === reveal.value?.$el && document.activeElement === target)
			action.value?.$el.focus({ preventScroll: true });
	}

	function close(): void {
		cancelIdleClose();
		reveal.value?.$el.focus({ preventScroll: true });
		openMode.value = undefined;
	}

	function closeIfIdle(focused: Node | null = document.activeElement, hovered = root.value?.matches(':hover')): void {
		if (
			openMode.value === 'automatic' &&
			!hovered &&
			!root.value?.contains(focused) &&
			!root.value?.hasAttribute('data-ui-tooltip-open')
		)
			openMode.value = undefined;
	}

	function leave(event: PointerEvent): void {
		if (event.pointerType !== 'touch') scheduleIdleClose();
	}

	function blur(event: FocusEvent): void {
		closeIfIdle(event.relatedTarget instanceof Node ? event.relatedTarget : null);
	}

	function performAction(): void {
		if (active.value) {
			for (const item of running.value) item.minimized = true;
		} else editing.value = !editing.value;
	}
</script>

<template>
	<div
		ref="root"
		class="dock-region"
		:class="{ 'is-expanded': expanded }"
		data-ui-tooltip-region
		@pointerenter="(event) => event.pointerType !== 'touch' && event.buttons === 0 && openAutomatically()"
		@pointerleave="leave"
		@focusin="enter"
		@focusout="blur"
		@ui-tooltip-open-change="closeIfIdle()"
		@keydown.esc.stop="close"
	>
		<UiButton
			ref="reveal"
			class="dock-reveal"
			:class="{ 'has-running': running.length > 0 }"
			icon-only
			density="compact"
			:aria-label="t('desktop.showTools')"
			:aria-expanded="expanded"
			:aria-hidden="expanded || undefined"
			:tabindex="expanded ? -1 : 0"
			aria-controls="desktop-dock"
			@click="openMode = $event.detail ? 'press' : 'automatic'"
		>
			<span class="dock-reveal__pill" aria-hidden="true">
				<span class="dock-reveal__grip" />
				<ChevronRight class="dock-reveal__chevron" :size="12" />
				<span v-if="running.length > 0" class="dock-reveal__badge" />
			</span>
		</UiButton>
		<nav
			id="desktop-dock"
			class="desktop-dock"
			:aria-label="t('desktop.tools')"
			:inert="!expanded"
			data-ui-tooltip-side="top"
		>
			<UiButton
				ref="action"
				class="dock-action"
				icon-only
				:aria-pressed="!active ? editing : undefined"
				:aria-label="t(active ? 'desktop.showDesktop' : editing ? 'desktop.finishEditing' : 'desktop.edit')"
				@click="performAction"
			>
				<component :is="active ? PanelsTopLeft : editing ? Check : Pencil" :size="20" :stroke-width="1.85" />
			</UiButton>
			<UiButton v-if="editing" class="dock-add" icon-only :aria-label="t('desktop.addTile')" @click="emit('add')"
				><Plus :size="20"
			/></UiButton>
			<span v-if="keys.length" class="dock-divider" aria-hidden="true" />
			<UiButton
				v-for="key in keys"
				:key="key"
				class="dock-app"
				:style="{ '--app-accent': applications.get(key)?.color }"
				:class="{ 'is-active': active?.application.key === key }"
				icon-only
				:aria-label="t('desktop.openWindow', { title: applications.get(key)?.label() })"
				:title="applications.get(key)?.label()"
				@pointerenter="(event: PointerEvent) => event.pointerType !== 'touch' && emit('prepare', key)"
				@focus="emit('prepare', key)"
				@click="(event: MouseEvent) => emit('open', key, event)"
			>
				<component :is="applications.get(key)?.icon ?? Package" :size="22" :stroke-width="1.7" />
				<span
					v-if="running.some(({ application }) => application.key === key)"
					class="dock-running"
					aria-hidden="true"
				/>
			</UiButton>
		</nav>
	</div>
</template>
<style scoped>
	.dock-region {
		position: fixed;
		left: 0;
		top: 50%;
		z-index: 40;
		width: calc(80px + env(safe-area-inset-left));
		max-height: 100dvh;
		padding: 12px 12px 12px max(12px, env(safe-area-inset-left));
		transform: translateY(-50%);
		pointer-events: none;
	}
	/* Keep the bridge from the edge to the toolbar stable throughout its animation.
	   Collapsed gutters still pass card drag/resize input through to the desktop. */
	.dock-region.is-expanded {
		pointer-events: auto;
	}
	.dock-reveal {
		position: absolute;
		left: 0;
		top: 50%;
		display: grid;
		place-items: center;
		width: calc(24px + env(safe-area-inset-left));
		min-width: 0;
		height: 76px;
		padding: 0 4px 0 max(4px, env(safe-area-inset-left));
		border: 0;
		border-radius: 0 16px 16px 0;
		background: transparent;
		box-shadow: none;
		backdrop-filter: none;
		color: var(--ui-primary);
		transform: translate3d(0, -50%, 0);
		cursor: pointer;
		pointer-events: auto;
		transition:
			opacity calc(150ms * var(--ui-motion-factor, 1) / var(--ui-motion-speed, 1)) ease,
			transform calc(160ms * var(--ui-motion-factor, 1) / var(--ui-motion-speed, 1))
				cubic-bezier(0.22, 1, 0.36, 1);
	}
	.dock-reveal__pill {
		position: relative;
		display: grid;
		place-items: center;
		width: 16px;
		height: 54px;
		border: 1px solid var(--ui-desktop-pill-border, var(--ui-border));
		border-radius: 999px;
		background: var(--ui-desktop-pill-bg, var(--ui-surface));
		box-shadow:
			0 6px 16px -4px light-dark(rgba(40, 28, 72, 0.16), rgba(0, 0, 0, 0.44)),
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.85));
		transition: transform calc(160ms * var(--ui-motion-factor, 1) / var(--ui-motion-speed, 1))
			cubic-bezier(0.22, 1, 0.36, 1);
	}
	.dock-reveal__grip {
		width: 3px;
		height: 20px;
		border-radius: 999px;
		background: color-mix(in srgb, var(--ui-primary) 42%, var(--ui-muted));
		transition: opacity calc(120ms * var(--ui-motion-factor, 1) / var(--ui-motion-speed, 1)) ease;
	}
	.dock-reveal__chevron {
		position: absolute;
		opacity: 0;
		transition: opacity calc(120ms * var(--ui-motion-factor, 1) / var(--ui-motion-speed, 1)) ease;
	}
	.dock-reveal__badge {
		position: absolute;
		bottom: 6px;
		width: 5px;
		height: 5px;
		border-radius: 50%;
		background: var(--ui-primary);
	}
	@media (hover: hover) {
		.dock-reveal:hover .dock-reveal__pill {
			transform: translate3d(2px, 0, 0) scale3d(1.12, 1.04, 1);
		}
		.dock-reveal:hover .dock-reveal__grip {
			opacity: 0;
		}
		.dock-reveal:hover .dock-reveal__chevron {
			opacity: 1;
		}
	}
	.is-expanded .dock-reveal {
		opacity: 0;
		transform: translate3d(-6px, -50%, 0);
		pointer-events: none;
	}
	.desktop-dock {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 7px;
		width: 58px;
		max-height: calc(100dvh - 24px - env(safe-area-inset-top) - env(safe-area-inset-bottom));
		overflow-y: auto;
		scrollbar-width: none;
		padding: 8px 7px;
		border: 1px solid var(--ui-desktop-pill-border, var(--ui-border));
		border-radius: 22px;
		background: var(--ui-desktop-pill-bg, color-mix(in srgb, var(--ui-surface) 90%, transparent));
		box-shadow: var(
			--ui-desktop-pill-shadow,
			0 12px 32px rgba(31, 22, 53, 0.14),
			inset 0 1px 0 rgba(255, 255, 255, 0.45)
		);
		backdrop-filter: var(--ui-desktop-pill-blur, blur(12px));
		-webkit-backdrop-filter: var(--ui-desktop-pill-blur, blur(12px));
		opacity: 0;
		transform: translate3d(-18px, 0, 0) scale3d(0.95, 0.95, 1);
		visibility: hidden;
		transition:
			transform calc(180ms * var(--ui-motion-factor, 1) / var(--ui-motion-speed, 1))
				cubic-bezier(0.22, 1, 0.36, 1),
			opacity calc(150ms * var(--ui-motion-factor, 1) / var(--ui-motion-speed, 1)) ease,
			visibility calc(180ms * var(--ui-motion-factor, 1) / var(--ui-motion-speed, 1));
		pointer-events: none;
	}
	.is-expanded .desktop-dock {
		opacity: 1;
		transform: translate3d(0, 0, 0) scale3d(1, 1, 1);
		visibility: visible;
		pointer-events: auto;
	}
	.desktop-dock :deep(button) {
		position: relative;
		display: grid;
		place-items: center;
		width: 42px;
		height: 42px;
		flex-shrink: 0;
		padding: 0;
		border: 0;
		border-radius: 14px;
		cursor: pointer;
		background: transparent;
		color: var(--app-accent, var(--ui-primary));
		transition:
			background var(--ui-motion-duration),
			color var(--ui-motion-duration),
			transform var(--ui-motion-duration) cubic-bezier(0.22, 1, 0.36, 1);
	}
	.desktop-dock :deep(button:hover),
	.dock-app.is-active {
		background: color-mix(in srgb, var(--app-accent, var(--ui-primary)) 14%, transparent);
	}
	@media (hover: hover) {
		.desktop-dock :deep(.dock-app:hover) {
			transform: scale3d(1.06, 1.06, 1);
		}
	}
	.desktop-dock :deep(button:active) {
		transform: scale3d(0.93, 0.93, 1);
	}
	.dock-action[aria-pressed='true'] {
		background: var(--ui-primary);
		color: var(--ui-primary-text);
		box-shadow: 0 4px 12px -2px color-mix(in srgb, var(--ui-primary) 45%, transparent);
	}
	.dock-action[aria-pressed='true']:hover {
		background: var(--ui-primary-hover);
		color: var(--ui-primary-text);
	}
	.dock-add {
		background: color-mix(in srgb, var(--ui-primary) 11%, transparent);
	}
	.desktop-dock :deep(button:focus-visible) {
		outline-offset: -2px;
	}
	.desktop-dock :deep(button:disabled) {
		opacity: 0.4;
		cursor: not-allowed;
	}
	.dock-app :deep(.dock-running) {
		position: absolute;
		left: 2px;
		width: 3.5px;
		height: 6px;
		border-radius: 999px;
		background: var(--app-accent, var(--ui-primary));
		transition: height var(--ui-motion-duration) cubic-bezier(0.22, 1, 0.36, 1);
	}
	.dock-app.is-active :deep(.dock-running) {
		height: 16px;
	}
	.dock-divider {
		width: 24px;
		height: 1px;
		margin: 1px 0;
		flex-shrink: 0;
		background: var(--ui-border);
	}
	@media (prefers-reduced-motion: reduce) {
		.desktop-dock {
			transition: none;
		}
	}
</style>
