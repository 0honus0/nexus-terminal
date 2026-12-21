<script setup lang="ts">
	import { autoUpdate, flip, hide, offset, shift, useFloating } from '@floating-ui/vue';
	import { useEventListener, useMutationObserver, useTimeoutFn } from '@vueuse/core';
	import { computed, onScopeDispose, shallowRef, useId, useTemplateRef, watch } from 'vue';
	import { useUiMotion } from '../motion/ui-motion-api.js';

	const id = 'nexus-ui-tooltip-' + useId();
	const active = shallowRef<{ anchor: HTMLElement; text: string }>();
	const anchor = computed(() => active.value?.anchor ?? null);
	const body = computed(() => (active.value ? document.body : undefined));
	const content = useTemplateRef<HTMLDivElement>('content');
	const { fadeIn } = useUiMotion();
	const placement = computed(() =>
		anchor.value?.closest('footer, [data-ui-tooltip-side="top"]') ? 'top' : 'bottom',
	);
	const portal = computed(() => anchor.value?.ownerDocument.fullscreenElement ?? 'body');
	const { floatingStyles, isPositioned, middlewareData } = useFloating(anchor, content, {
		placement,
		open: computed(() => !!active.value),
		strategy: 'fixed',
		middleware: [offset(7), flip({ padding: 10 }), shift({ padding: 10 }), hide()],
		whileElementsMounted: autoUpdate,
	});
	const visible = computed(() => isPositioned.value && !middlewareData.value.hide?.referenceHidden);
	let target: HTMLElement | undefined;
	let clicked: HTMLElement | undefined;
	const openTimer = useTimeoutFn(show, 340, { immediate: false });
	let pointer: Pick<PointerEvent, 'clientX' | 'clientY'> | undefined;
	const closeTimer = useTimeoutFn(dismiss, 180, { immediate: false });

	function candidate(node: EventTarget | null): HTMLElement | undefined {
		if (!(node instanceof Element)) return;
		return node.closest<HTMLElement>('[data-ui-tooltip]') ?? undefined;
	}

	function label(element: HTMLElement): string | undefined {
		if (!element.isConnected || element.closest('[inert], [hidden]')) return;
		if (element.getAttribute('aria-expanded') === 'true') return;
		if (element.matches('[data-ui-tooltip-toggle]:is(:disabled, [aria-disabled="true"])')) return;
		return element.dataset.uiTooltip?.trim() || undefined;
	}

	function overTooltip(point = pointer): boolean {
		if (!point || !visible.value || !content.value) return false;
		const bounds = content.value.getBoundingClientRect();
		return (
			point.clientX >= bounds.left &&
			point.clientX <= bounds.right &&
			point.clientY >= bounds.top &&
			point.clientY <= bounds.bottom
		);
	}

	function keepOpen(): void {
		closeTimer.stop();
	}

	function dismiss(): void {
		openTimer.stop();
		keepOpen();
		target = undefined;
		clicked = undefined;
		active.value = undefined;
	}

	function show(element: HTMLElement): void {
		const text = label(element);
		if (!text) return dismiss();
		active.value = { anchor: element, text };
	}

	function enter(element: HTMLElement, delayed: boolean): void {
		if (element === target && (delayed || active.value)) return keepOpen();
		dismiss();
		if (!label(element)) return;
		target = element;
		if (delayed) openTimer.start(element);
		else show(element);
	}

	function inHoverGap({ clientX, clientY }: Pick<PointerEvent, 'clientX' | 'clientY'>): boolean {
		if (!target || !content.value || !visible.value) return false;
		const trigger = target.getBoundingClientRect();
		const tooltip = content.value.getBoundingClientRect();
		const [upper, lower] = trigger.top <= tooltip.top ? [trigger, tooltip] : [tooltip, trigger];
		if (upper.bottom >= lower.top) return false;

		const progress = (clientY - upper.bottom) / (lower.top - upper.bottom);
		if (progress < 0 || progress > 1) return false;
		// The tooltip may be shifted sideways near a viewport edge.
		const left = upper.left + (lower.left - upper.left) * progress;
		const right = upper.right + (lower.right - upper.right) * progress;
		return clientX >= left - 2 && clientX <= right + 2;
	}

	function followPointer(event: PointerEvent, destination: EventTarget | null = event.target): void {
		if (event.pointerType === 'touch') return;
		pointer = destination ? { clientX: event.clientX, clientY: event.clientY } : undefined;
		if (!target) return;
		if (candidate(destination) === target || target.matches(':focus-visible')) return keepOpen();
		if (!active.value || !visible.value || !pointer) return dismiss();
		// Non-interactive help is hoverable by position, never by intercepting a click.
		if (overTooltip() || inHoverGap(pointer)) return keepOpen();
		if (!closeTimer.isPending.value) closeTimer.start();
	}

	useEventListener(document, 'pointerover', (event) => {
		if (event.pointerType === 'touch' || event.buttons) return;
		if (overTooltip(event)) return keepOpen();
		const element = candidate(event.target);
		if (element && candidate(event.relatedTarget) !== element) enter(element, true);
	});
	useEventListener(document, 'pointerout', (event) => followPointer(event, event.relatedTarget));
	useEventListener(document, 'pointermove', (event) => followPointer(event));
	useEventListener(document, 'focusin', (event) => {
		const element = candidate(event.target);
		if (element?.matches(':focus-visible')) enter(element, false);
	});
	useEventListener(document, 'focusout', (event) => {
		if (
			target &&
			candidate(event.target) === target &&
			!target.matches(':hover') &&
			!overTooltip() &&
			!(pointer && inHoverGap(pointer))
		)
			dismiss();
	});
	useEventListener(
		document,
		'pointerdown',
		(event) => {
			const element = candidate(event.target);
			if (element !== target || !element?.hasAttribute('data-ui-tooltip-toggle')) dismiss();
		},
		true,
	);
	useEventListener(document, 'click', (event) => {
		const element = candidate(event.target);
		if (!element?.hasAttribute('data-ui-tooltip-toggle') || !label(element)) return;
		if (clicked === element) return dismiss();
		openTimer.stop();
		keepOpen();
		clicked = element;
		target = element;
		show(element);
	});
	useEventListener(document, ['fullscreenchange', 'visibilitychange'], dismiss);
	useEventListener(window, 'blur', dismiss);
	useEventListener(
		document,
		'keydown',
		(event) => {
			if (event.key !== 'Escape') return;
			const current = active.value;
			if (current && candidate(event.target) === current.anchor) {
				event.preventDefault();
				event.stopImmediatePropagation();
			}
			dismiss();
		},
		true,
	);
	useMutationObserver(
		anchor,
		() => {
			const current = active.value;
			if (current) show(current.anchor);
		},
		{ attributeFilter: ['data-ui-tooltip', 'aria-expanded', 'aria-disabled', 'disabled', 'inert', 'hidden'] },
	);
	useMutationObserver(
		body,
		() => {
			if (anchor.value && !label(anchor.value)) dismiss();
		},
		{ childList: true, subtree: true },
	);
	watch(
		visible,
		(shown) => {
			if (shown && content.value) fadeIn(content.value);
		},
		{ flush: 'post' },
	);

	watch(
		() => (visible.value ? anchor.value : null),
		(element, _, onCleanup) => {
			if (!element) return;
			const toggle = element.hasAttribute('data-ui-tooltip-toggle') ? element : undefined;
			const region = element.closest('[data-ui-tooltip-region]');

			function notify(detail: boolean): void {
				region?.toggleAttribute('data-ui-tooltip-open', detail);
				toggle?.dispatchEvent(new CustomEvent('ui-tooltip-open-change', { detail }));
				if (region && region !== toggle)
					region.dispatchEvent(new CustomEvent('ui-tooltip-open-change', { detail }));
			}

			notify(true);
			onCleanup(() => notify(false));
		},
		{ flush: 'post' },
	);

	const descriptionTarget = computed(() => {
		const element = anchor.value;
		if (!element) return;
		const name = element.getAttribute('aria-label') ?? element.textContent?.trim();
		if (active.value?.text !== name) return element;
	});
	watch(descriptionTarget, (element, _, onCleanup) => {
		if (!element) return;

		const describedBy = () => (element.getAttribute('aria-describedby') ?? '').split(/\s+/u).filter(Boolean);

		element.setAttribute('aria-describedby', [...describedBy(), id].join(' '));
		onCleanup(() => {
			const remaining = describedBy().filter((value) => value !== id);
			if (remaining.length) element.setAttribute('aria-describedby', remaining.join(' '));
			else element.removeAttribute('aria-describedby');
		});
	});
	onScopeDispose(dismiss);
</script>

<template>
	<Teleport v-if="active" :to="portal">
		<div v-show="visible" :id="id" ref="content" role="tooltip" class="ui-tooltip" :style="floatingStyles">
			{{ active.text }}
		</div>
	</Teleport>
</template>

<style scoped>
	.ui-tooltip {
		z-index: var(--ui-tooltip-z-index, 130);
		max-inline-size: min(360px, calc(100vw - 20px));
		padding: 4px 8px;
		border: 1px solid var(--ui-tooltip-border, #493d55);
		border-radius: 7px;
		background: var(--ui-tooltip-background, #312a3c);
		color: var(--ui-tooltip-text, #f9f6fc);
		box-shadow: 0 4px 12px #13101f30;
		font-size: 12px;
		font-weight: 500;
		line-height: 18px;
		white-space: pre-line;
		overflow-wrap: anywhere;
		pointer-events: none;
	}
	:where([data-ui-mode='dark']:not([data-ui-theme-mode='light']), [data-ui-theme-mode='dark']) .ui-tooltip {
		background: var(--ui-tooltip-background, #42394e);
		border-color: var(--ui-tooltip-border, #63556f);
		color: var(--ui-tooltip-text, #fcf8ff);
	}
	@media (forced-colors: active) {
		.ui-tooltip {
			border-color: CanvasText;
		}
	}
</style>
