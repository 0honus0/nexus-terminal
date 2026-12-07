<script setup lang="ts">
	import { autoUpdate, flip, hide, offset, shift, useFloating } from '@floating-ui/vue';
	import { useEventListener, useMutationObserver } from '@vueuse/core';
	import { computed, onScopeDispose, shallowRef, useId, useTemplateRef, watch } from 'vue';
	import { useUiMotion } from '../ui-motion-api.js';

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
	let timer: ReturnType<typeof setTimeout> | undefined;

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

	function dismiss(): void {
		clearTimeout(timer);
		target = undefined;
		clicked = undefined;
		active.value = undefined;
	}

	function show(element: HTMLElement): void {
		const text = label(element);
		if (!text) return dismiss();
		active.value = { anchor: element, text };
	}

	function enter(element: HTMLElement, delay: number): void {
		if (element === target) return;
		dismiss();
		if (!label(element)) return;
		target = element;
		if (delay) timer = setTimeout(() => show(element), delay);
		else show(element);
	}

	useEventListener(document, 'pointerover', (event) => {
		if (event.pointerType === 'touch' || event.buttons) return;
		const element = candidate(event.target);
		if (element && candidate(event.relatedTarget) !== element) enter(element, 340);
	});
	useEventListener(document, 'pointerout', (event) => {
		if (event.pointerType === 'touch') return;
		if (target && candidate(event.target) === target && candidate(event.relatedTarget) !== target) dismiss();
	});
	useEventListener(document, 'focusin', (event) => {
		const element = candidate(event.target);
		if (element?.matches(':focus-visible')) enter(element, 0);
	});
	useEventListener(document, 'focusout', (event) => {
		if (target && candidate(event.target) === target) dismiss();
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
		clearTimeout(timer);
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
			if (!element?.hasAttribute('data-ui-tooltip-toggle')) return;
			element.dispatchEvent(new CustomEvent('ui-tooltip-open-change', { detail: true }));
			onCleanup(() => element.dispatchEvent(new CustomEvent('ui-tooltip-open-change', { detail: false })));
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
