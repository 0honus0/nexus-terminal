<script setup lang="ts">
	import { computed, nextTick, ref, shallowRef, watch } from 'vue';
	import { useEventListener, useMediaQuery, usePointerSwipe, useResizeObserver } from '@vueuse/core';
	import { CircleCheck, CircleAlert, Info, X, ChevronUp, ChevronDown } from '@lucide/vue';
	import {
		ToastProvider,
		ToastRoot,
		ToastAction,
		ToastDescription,
		ToastClose,
		ToastViewport,
		VisuallyHidden,
	} from 'reka-ui';
	import UiButton from './UiButton.vue';
	import type { UiToastStackProps } from './ui-component-types.js';
	import { useUiMotion } from '../motion/ui-motion-api.js';
	import { useToastClearance } from '../interaction/ui-toast-boundary-api.js';
	import { useOverlayTarget } from '../interaction/ui-overlay-api.js';
	import { compactViewportQuery, useVisibleViewport } from '../../platform/viewport/viewport-api.js';

	defineOptions({ inheritAttrs: false });
	const props = withDefaults(defineProps<UiToastStackProps>(), { duration: 5000 });
	const emit = defineEmits<{ dismiss: [id: string | number]; action: [id: string | number] }>();
	const compact = useMediaQuery(compactViewportQuery);
	const activeId = ref<string | number>();
	const expanded = ref(false);
	const card = ref<HTMLElement>();
	const message = ref<HTMLElement>();
	const fullscreenTarget = useOverlayTarget();
	const { viewportTop, viewportBottom } = useVisibleViewport();
	const clearance = useToastClearance(card, compact, viewportTop, viewportBottom);
	const truncated = ref(false);
	const icons = { info: Info, success: CircleCheck, warning: CircleAlert, error: CircleAlert };
	const activeIndex = computed(() => props.items.findIndex((item) => item.id === activeId.value));
	const active = computed(() => props.items[activeIndex.value]);
	const presentation = computed(() => {
		const item = active.value;
		return item && { item, position: props.items.length - activeIndex.value, total: props.items.length };
	});
	const shown = shallowRef<typeof presentation.value>();
	const { play } = useUiMotion();
	let dragging = false;
	let dragId: string | number | undefined;
	let transitionDirection = 0;
	let leaving = false;
	let restoreFocus = false;
	let swipeExit: { x: number; opacity: number; sign: number } | undefined;
	let revealFromStack = false;

	let stopAnimation = () => {};

	let suppressClick = false;
	let wheelAmount = 0;
	let wheelTime = 0;
	let wheelLockedUntil = 0;

	function measureText() {
		if (!expanded.value && message.value)
			truncated.value = message.value.scrollHeight > message.value.clientHeight + 1;
	}

	useResizeObserver(message, measureText);
	watch([() => shown.value?.item.message, expanded], () => nextTick(measureText));

	watch(
		() => props.items.map((item) => item.id),
		(ids, previous = []) => {
			const added = ids.at(-1);
			if (added !== undefined && !previous.includes(added)) {
				transitionDirection = 0;
				revealFromStack = false;
				swipeExit = undefined;
				activeId.value = added;
			} else if (!ids.includes(activeId.value!)) {
				const index = previous.indexOf(activeId.value!);
				transitionDirection = 0;
				activeId.value = ids[Math.max(0, Math.min(index - 1, ids.length - 1))];
			}
		},
		{ immediate: true, flush: 'sync' },
	);

	function show(next: typeof presentation.value) {
		if (shown.value?.item.id !== next?.item.id) {
			dragging = false;
			suppressClick = false;
			expanded.value = false;
			truncated.value = false;
		}
		if (!next) restoreFocus = false;
		shown.value = next;
	}

	function focusCard(element: HTMLElement) {
		const { activeElement, body } = element.ownerDocument;
		if (restoreFocus && activeElement === body) element.focus({ preventScroll: true });
		restoreFocus = false;
	}

	// Reka renders the announcement and teleports the card separately.
	// Keep the outgoing card mounted until Motion finishes on the actual list item.
	watch(
		presentation,
		(next) => {
			if (leaving) return;
			const element = card.value;
			const previousId = shown.value?.item.id;
			if (!element || previousId === next?.item.id) {
				show(next);
				return;
			}
			leaving = true;
			restoreFocus = element.contains(element.ownerDocument.activeElement);
			element.inert = true;
			stopAnimation();
			leaveToast(element, () => {
				leaving = false;
				const current = presentation.value;
				show(current);
				if (previousId === current?.item.id) {
					element.inert = false;
					focusCard(element);
				}
			});
		},
		{ immediate: true },
	);

	watch(
		card,
		(element) => {
			if (!element) return;
			focusCard(element);
			enterToast(element);
			measureText();
		},
		{ flush: 'post' },
	);

	function enterToast(element: HTMLElement) {
		const direction = transitionDirection;
		const fromStack = revealFromStack;
		transitionDirection = 0;
		revealFromStack = false;
		if (direction === 0 && fromStack) {
			stopAnimation = play(
				element,
				[
					{ opacity: 0.35, transform: 'translateY(8px) scale(0.96)' },
					{ opacity: 1, transform: 'translateY(0) scale(1)' },
				],
				190,
			);
			return;
		}
		stopAnimation =
			direction === 0
				? play(
						element,
						[
							{ opacity: 0, transform: 'translateY(var(--toast-enter-y, -24px)) scale(0.86)' },
							{
								opacity: 1,
								transform: 'translateY(var(--toast-bounce-y, 3px)) scale(1.018)',
								offset: 0.66,
							},
							{ opacity: 1, transform: 'translateY(0) scale(1)' },
						],
						320,
					)
				: play(
						element,
						[
							{ opacity: 0, transform: `translateY(${direction > 0 ? -12 : 12}px) scale(0.95)` },
							{ opacity: 1, transform: 'translateY(0) scale(1)' },
						],
						200,
					);
	}

	function leaveToast(element: HTMLElement, done: () => void) {
		const direction = transitionDirection;
		const exit = swipeExit;
		swipeExit = undefined;
		element.style.removeProperty('transform');
		element.style.removeProperty('opacity');
		if (exit) {
			const targetX = exit.sign * Math.max(element.clientWidth * 0.85, 180);
			play(
				element,
				[
					{ opacity: exit.opacity, transform: `translateX(${exit.x}px)` },
					{ opacity: 0, transform: `translateX(${targetX}px)` },
				],
				160,
				done,
				[0.2, 0, 0.4, 1],
			);
			return;
		}
		play(
			element,
			direction === 0
				? [
						{ opacity: 1, transform: 'translateY(0) scale(1)' },
						{ opacity: 0, transform: 'translateY(var(--toast-leave-y, -16px)) scale(0.92)' },
					]
				: [
						{ opacity: 1, transform: 'translateY(0) scale(1)' },
						{ opacity: 0, transform: `translateY(${direction > 0 ? 10 : -10}px) scale(0.95)` },
					],
			direction === 0 ? 190 : 130,
			done,
			[0.4, 0, 1, 1],
		);
	}

	function select(direction: number) {
		if (props.items.length < 2) return;
		const index = (activeIndex.value + direction + props.items.length) % props.items.length;
		transitionDirection = direction;
		revealFromStack = false;
		activeId.value = props.items[index]!.id;
	}

	function dismiss() {
		if (!active.value) return;
		transitionDirection = 0;
		revealFromStack = props.items.length > 1;
		emit('dismiss', active.value.id);
	}

	function toggleExpanded(event: MouseEvent) {
		expanded.value = !expanded.value;
		// Touch browsers do not consistently focus tapped buttons. Focus explicitly so
		// Reka pauses expiry while the full message is being read, on every browser.
		(event.currentTarget as HTMLButtonElement).focus({ preventScroll: true });
	}

	// Capture before Reka's dialog and menu listeners, regardless of which opened first.
	useEventListener(
		'keydown',
		(event) => {
			if (event.key !== 'Escape' || !active.value) return;
			event.preventDefault();
			event.stopPropagation();
			dismiss();
		},
		{ capture: true },
	);

	function keyboard(event: KeyboardEvent) {
		if (event.key === 'ArrowUp' || event.key === 'ArrowDown') {
			event.preventDefault();
			event.stopPropagation();
			select(event.key === 'ArrowUp' ? 1 : -1);
		}
	}

	function wheel(event: WheelEvent) {
		if (event.ctrlKey) return;
		event.stopPropagation();
		// Expanded text keeps native scrolling; it must not switch notifications.
		if (expanded.value && (event.target as HTMLElement).closest('.ui-toast__message')) return;
		event.preventDefault();
		if (props.items.length < 2) return;
		const now = performance.now();
		if (now < wheelLockedUntil || !Number.isFinite(event.deltaY)) return;
		if (now - wheelTime > 200 || Math.sign(wheelAmount) !== Math.sign(event.deltaY)) wheelAmount = 0;
		wheelTime = now;
		const pixels = event.deltaY * (event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? 200 : 1);
		wheelAmount += pixels;
		if (Math.abs(wheelAmount) < 32) return;
		select(wheelAmount > 0 ? -1 : 1);
		wheelAmount = 0;
		wheelLockedUntil = now + 260;
	}

	// Reka owns timeout/focus/announcements. VueUse owns the single bidirectional
	// pointer gesture, since Reka's swipe is intentionally limited to one direction.
	const swipe = usePointerSwipe(card, {
		threshold: 24,

		onSwipeStart(event) {
			stopAnimation();
			dragId = activeId.value;
			dragging =
				event.isPrimary &&
				event.button === 0 &&
				!(event.target as HTMLElement).closest('button, .ui-toast__message.is-expanded');
			suppressClick = false;
		},

		onSwipe() {
			if (!dragging || dragId !== activeId.value || !card.value) return;
			suppressClick = true;
			const x = -swipe.distanceX.value;
			if (Math.abs(x) > Math.abs(swipe.distanceY.value)) {
				card.value.style.transform = `translateX(${x}px)`;
				card.value.style.opacity = String(Math.max(0.3, 1 - Math.abs(x) / card.value.clientWidth));
			}
		},

		onSwipeEnd(event, direction) {
			if (!dragging || dragId !== activeId.value) return;
			dragging = false;
			const element = card.value;
			const x = -swipe.distanceX.value;
			const opacity = element ? Math.max(0.3, 1 - Math.abs(x) / Math.max(element.clientWidth, 1)) : 1;
			if (
				event.type !== 'pointercancel' &&
				(direction === 'left' || direction === 'right') &&
				Math.abs(x) >= 56
			) {
				swipeExit = { x, opacity, sign: Math.sign(x) || -1 };
				dismiss();
				return;
			}
			const hadOffset = !!element?.style.transform;
			if (element) {
				element.style.removeProperty('transform');
				element.style.removeProperty('opacity');
			}
			if (event.type === 'pointercancel') return;
			if (direction === 'up' || direction === 'down') {
				select(direction === 'up' ? -1 : 1);
			} else if (element && hadOffset) {
				stopAnimation = play(
					element,
					[
						{ opacity, transform: `translateX(${x}px)` },
						{ opacity: 1, transform: 'translateX(0)' },
					],
					160,
				);
			}
		},
	});

	// Prevent a drag ending over a button from becoming a click. A fresh press resets it.
	useEventListener(
		card,
		'click',
		(event) => {
			if (!suppressClick || event.detail === 0) return;
			suppressClick = false;
			event.preventDefault();
			event.stopImmediatePropagation();
		},
		{ capture: true },
	);
	useEventListener(card, 'pointercancel', () => {
		dragging = false;
		suppressClick = false;
	});
</script>

<template>
	<Teleport :to="fullscreenTarget ?? 'body'" :disabled="!fullscreenTarget">
		<ToastProvider :duration="expanded ? Infinity : duration" :label="label" disable-swipe>
			<ToastRoot
				v-if="shown"
				:key="shown.item.id"
				as-child
				:open="true"
				:duration="shown.item.actionLabel ? Infinity : undefined"
				@update:open="
					(open) => {
						if (!open && !leaving) dismiss();
					}
				"
			>
				<li
					ref="card"
					class="ui-toast"
					data-ui="toast"
					:data-tone="shown.item.tone"
					:data-expanded="expanded || undefined"
					@keydown="keyboard"
				>
					<div class="ui-toast__icon">
						<component :is="icons[shown.item.tone]" :size="17" aria-hidden="true" />
					</div>
					<div class="ui-toast__content">
						<ToastDescription as-child
							><p ref="message" class="ui-toast__message" :class="{ 'is-expanded': expanded }">
								{{ shown.item.message }}
							</p></ToastDescription
						>
						<div v-if="truncated || expanded" class="ui-toast__footer">
							<button
								class="ui-toast__expand"
								type="button"
								:aria-expanded="expanded"
								@click="toggleExpanded"
							>
								{{ expanded ? collapseLabel : expandLabel }}
								<ChevronUp v-if="expanded" :size="12" aria-hidden="true" />
								<ChevronDown v-else :size="12" aria-hidden="true" />
							</button>
						</div>
					</div>
					<div class="ui-toast__controls">
						<ToastAction
							v-if="shown.item.actionLabel"
							as-child
							:alt-text="shown.item.actionLabel"
							:close-on-click="false"
						>
							<UiButton density="compact" @click="emit('action', shown.item.id)">
								{{ shown.item.actionLabel }}
							</UiButton>
						</ToastAction>
						<ToastClose class="ui-toast__close" :data-ui-tooltip="closeLabel" :aria-label="closeLabel"
							><X :size="14" aria-hidden="true"
						/></ToastClose>
						<VisuallyHidden v-if="shown.total > 1">
							{{ positionLabel(shown.position, shown.total) }}
						</VisuallyHidden>
					</div>
				</li>
			</ToastRoot>
			<ToastViewport
				v-bind="$attrs"
				class="ui-toast-stack"
				:style="{ '--_toast-top': viewportTop + 'px', '--_toast-shift': clearance + 'px' }"
				data-ui="toast-stack"
				:data-compact="compact || undefined"
				:data-shifted="clearance > 0 || undefined"
				:data-count="Math.min(items.length, 3)"
				:label="label"
				@wheel="wheel"
				@touchmove.stop
				@pointerdown.stop
				@pointerup.stop
			/>
		</ToastProvider>
	</Teleport>
</template>

<style>
	.ui-toast-stack {
		position: fixed;
		z-index: 1000;
		--_toast-clearance: 0px;
		top: calc(var(--_toast-top) + max(16px, env(safe-area-inset-top) + var(--_toast-clearance)));
		left: 50%;
		transform: translateX(-50%);
		isolation: isolate;
		width: fit-content;
		min-width: min(260px, calc(100vw - 32px));
		max-width: min(440px, calc(100vw - 32px));
		margin: 0;
		padding: 0;
		list-style: none;
		outline: none;
		overscroll-behavior: contain;
		pointer-events: none;
	}
	.ui-toast-stack::before,
	.ui-toast-stack::after {
		position: absolute;
		z-index: -1;
		inset: 7px 14px -6px;
		border: 1px solid color-mix(in srgb, var(--ui-border) 78%, transparent);
		border-radius: 24px;
		background: color-mix(in srgb, var(--ui-surface) 82%, transparent);
		backdrop-filter: blur(18px) saturate(140%);
		-webkit-backdrop-filter: blur(18px) saturate(140%);
		box-shadow: 0 8px 20px color-mix(in srgb, #241b35 10%, transparent);
		content: '';
		opacity: 0;
		transform: translateY(-4px) scale(0.96);
		pointer-events: none;
		transition:
			opacity var(--ui-motion-duration, 180ms) ease,
			transform var(--ui-motion-duration, 220ms) cubic-bezier(0.22, 1, 0.36, 1);
	}
	.ui-toast-stack::before {
		inset: 14px 26px -12px;
		border-radius: 20px;
	}
	.ui-toast-stack[data-count='2']::after,
	.ui-toast-stack[data-count='3']::after {
		opacity: 0.92;
		transform: translateY(0) scale(1);
	}
	.ui-toast-stack[data-count='3']::before {
		opacity: 0.65;
		transform: translateY(0) scale(1);
	}
	.ui-toast {
		--toast-accent: var(--ui-primary);
		position: relative;
		box-sizing: border-box;
		display: grid;
		grid-template-columns: 28px minmax(0, 1fr) auto;
		align-items: center;
		column-gap: 11px;
		min-height: 58px;
		padding: 9px 12px 9px 10px;
		border: 1px solid color-mix(in srgb, var(--toast-accent) 22%, var(--ui-border));
		border-radius: 26px;
		background: color-mix(in srgb, color-mix(in srgb, var(--ui-surface) 95%, var(--toast-accent)) 92%, transparent);
		backdrop-filter: blur(22px) saturate(150%);
		-webkit-backdrop-filter: blur(22px) saturate(150%);
		color: var(--ui-text);
		box-shadow:
			0 14px 36px -8px color-mix(in srgb, #241b35 16%, transparent),
			0 3px 10px -2px color-mix(in srgb, #241b35 8%, transparent),
			inset 0 1px 0 color-mix(in srgb, #ffffff 48%, transparent);
		outline: none;
		touch-action: none !important;
		pointer-events: auto;
		will-change: transform, opacity;
		transition: border-radius var(--ui-motion-duration, 180ms) cubic-bezier(0.22, 1, 0.36, 1);
	}
	.ui-toast[data-tone='error'] {
		--toast-accent: var(--ui-danger);
	}
	.ui-toast[data-tone='warning'] {
		--toast-accent: var(--ui-warning);
	}
	.ui-toast[data-tone='success'] {
		--toast-accent: var(--ui-success);
	}
	.ui-toast[data-expanded] {
		border-radius: 20px;
		align-items: start;
		padding: 12px 14px;
		touch-action: pan-y !important;
	}
	@keyframes ui-toast-icon-pop {
		0% {
			transform: scale(0.62) rotate(-10deg);
			opacity: 0.4;
		}
		65% {
			transform: scale(1.1) rotate(3deg);
			opacity: 1;
		}
		100% {
			transform: scale(1) rotate(0deg);
			opacity: 1;
		}
	}
	.ui-toast__icon {
		display: grid;
		place-items: center;
		align-self: center;
		width: 28px;
		height: 28px;
		border-radius: 50%;
		color: var(--toast-accent);
		background: color-mix(in srgb, var(--toast-accent) 14%, transparent);
		animation: ui-toast-icon-pop calc(340ms * var(--ui-motion-scale, 1)) cubic-bezier(0.22, 1, 0.36, 1) both;
	}
	.ui-toast__content {
		min-width: 0;
		align-self: center;
	}
	.ui-toast__message {
		display: -webkit-box;
		-webkit-line-clamp: 2;
		-webkit-box-orient: vertical;
		margin: 0;
		overflow: hidden;
		font-size: 13px;
		font-weight: 500;
		line-height: 1.5;
		overflow-wrap: anywhere;
	}
	.ui-toast__message.is-expanded {
		display: block;
		max-height: min(240px, 35dvh);
		overflow: auto;
	}
	.ui-toast__footer {
		display: flex;
		align-items: center;
		margin-top: 5px;
	}
	.ui-toast__close,
	.ui-toast__expand {
		display: grid;
		place-items: center;
		flex: none;
		width: 24px;
		height: 24px;
		padding: 0;
		border: 0;
		border-radius: 7px;
		background: transparent;
		color: var(--ui-muted);
		cursor: pointer;
		transition:
			background-color var(--ui-motion-duration, 140ms) ease,
			color var(--ui-motion-duration, 140ms) ease;
	}
	.ui-toast__expand {
		display: inline-flex;
		gap: 3px;
		width: auto;
		height: 22px;
		padding-inline: 6px;
		margin-left: -6px;
		color: var(--ui-muted);
		font-size: 11px;
		font-weight: 500;
	}
	.ui-toast__close {
		align-self: center;
		width: 24px;
		height: 24px;
		border-radius: 50%;
		background: color-mix(in srgb, var(--ui-text) 5%, transparent);
	}
	.ui-toast__close:hover,
	.ui-toast__expand:hover {
		background: color-mix(in srgb, var(--ui-text) 10%, transparent);
		color: var(--ui-text);
	}
	.ui-toast:focus-visible,
	.ui-toast button:focus-visible {
		outline: 2px solid var(--ui-primary);
		outline-offset: 2px;
	}
	.ui-toast__controls {
		display: flex;
		align-items: center;
		justify-content: center;
		gap: 6px;
		min-width: 26px;
	}
	.ui-toast-stack[data-compact] {
		--_toast-clearance: var(--ui-toast-compact-offset, 0px);
		--_toast-edge: max(12px, env(safe-area-inset-left), env(safe-area-inset-right));
		top: calc(var(--_toast-top) + max(8px, env(safe-area-inset-top) + 6px + var(--_toast-clearance)));
		left: var(--_toast-edge);
		right: var(--_toast-edge);
		width: fit-content;
		min-width: min(200px, calc(100vw - var(--_toast-edge) * 2));
		max-width: min(440px, calc(100vw - var(--_toast-edge) * 2));
		margin-inline: auto;
		transform: none;
	}
	.ui-toast-stack[data-compact][data-shifted] {
		translate: 0 var(--_toast-shift);
		--toast-enter-y: 0px;
		--toast-leave-y: 0px;
	}
	.ui-toast-stack[data-compact] .ui-toast {
		grid-template-columns: 24px minmax(0, 1fr) auto;
		min-height: 40px;
		column-gap: 8px;
		padding: 5px 8px 5px 9px;
		border-radius: 22px;
	}
	.ui-toast-stack[data-compact] .ui-toast[data-expanded] {
		border-radius: 18px;
		padding: 10px 12px;
	}
	.ui-toast-stack[data-compact] .ui-toast__icon {
		align-self: center;
		width: 24px;
		height: 24px;
		margin-block-start: 0;
	}
	.ui-toast-stack[data-compact] .ui-toast[data-expanded] .ui-toast__icon,
	.ui-toast-stack[data-compact] .ui-toast[data-expanded] .ui-toast__controls {
		align-self: start;
	}
	.ui-toast-stack[data-compact] .ui-toast__controls {
		align-self: center;
	}
	.ui-toast-stack[data-compact] .ui-toast__close {
		width: 28px;
		height: 28px;
		padding: 4px;
		background-clip: content-box;
	}
	.ui-toast-stack[data-compact] .ui-toast__message {
		font-size: 12.5px;
		line-height: 1.4;
	}
</style>
