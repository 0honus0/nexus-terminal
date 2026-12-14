<script setup lang="ts">
	import type { UiDialogProps } from '../ui-component-types.js';
	import { computed, getCurrentInstance, nextTick, shallowRef, watch, type VNodeChild } from 'vue';
	import { dismissTransientOverlay, useOverlayTarget } from '../ui-overlay.js';
	import { vToastBoundary } from '../ui-toast-boundary.js';
	import { useDismissLayer } from '../ui-dismiss-layer-api.js';
	import { useDialogGeometry } from '../ui-dialog-geometry.js';
	import {
		DialogClose,
		DialogContent,
		DialogDescription,
		DialogOverlay,
		DialogPortal,
		DialogRoot,
		DialogTitle,
	} from 'reka-ui';
	import { X } from '@lucide/vue';
	import UiButton from './UiButton.vue';
	import UiTransition from './UiTransition.vue';
	import UiScrollArea from './UiScrollArea.vue';
	import UiResizeHandle from './UiResizeHandle.vue';
	defineOptions({ inheritAttrs: false });
	const open = defineModel<boolean>('open', { default: false });
	let opener: HTMLElement | undefined;
	watch(
		open,
		(value) => {
			if (!value) return;
			opener = document.activeElement instanceof HTMLElement ? document.activeElement : undefined;
			dismissTransientOverlay();
		},
		{ immediate: true, flush: 'sync' },
	);
	const props = withDefaults(defineProps<UiDialogProps>(), {
		modal: true,
		size: 'md',
		showClose: true,
		closeDisabled: false,
		closeOnEscape: true,
		closeOnInteractOutside: true,
		gutter: 'auto',
		resizable: true,
	});
	const translate = getCurrentInstance()?.appContext.config.globalProperties.$t;
	const resizeLabel = computed(
		() =>
			props.resizeLabel ??
			(typeof translate === 'function' ? translate('desktop.resize', { title: props.title }) : props.title),
	);
	const emit = defineEmits<{
		storageError: [cause: unknown];
		closeAutoFocus: [event: Event];
		escapeKeyDown: [event: KeyboardEvent];
	}>();
	const element = shallowRef<HTMLElement>();
	const portalTarget = useOverlayTarget();
	const geometry = useDialogGeometry(props, open, element, (cause) => emit('storageError', cause));
	const sheet = computed(() => geometry.compact.value && (props.size === 'sm' || props.size === 'md'));
	const transition = computed(() => props.transitionPreset ?? (sheet.value ? 'sheet' : 'panel'));
	defineSlots<{
		title?: (props: { title: string }) => VNodeChild;
		body?: (props: { close: () => void }) => VNodeChild;
		default?: (props: { close: () => void }) => VNodeChild;
		footer?: (props: { close: () => void }) => VNodeChild;
	}>();

	function close() {
		updateOpen(false);
	}

	function updateOpen(value: boolean) {
		if (!value && props.closeDisabled) return;
		open.value = value;
	}

	function focusAutofocusTarget(event: Event): void {
		const target = element.value?.querySelector<HTMLElement>('[autofocus]:not(:disabled)');
		if (!target) return;
		target.focus({ preventScroll: true });
		if (target.ownerDocument.activeElement === target) event.preventDefault();
	}

	function restoreFocus(event: Event) {
		emit('closeAutoFocus', event);
		const target = opener;
		if (event.defaultPrevented || !target || !props.modal) return;
		// 业务触发器在 DialogRoot 外。给业务回调和下一个弹窗优先接管焦点。
		void nextTick(() => {
			if (target.isConnected && document.activeElement === document.body && !target.closest('[inert], [hidden]'))
				target.focus({ preventScroll: true });
		});
	}

	function escapeKeyDown(event: KeyboardEvent): void {
		if (props.closeDisabled || !props.closeOnEscape) event.preventDefault();
		else emit('escapeKeyDown', event);
	}

	useDismissLayer(
		() => open.value,
		() => {
			if (props.closeDisabled || !props.closeOnEscape) return false;
			close();
			return true;
		},
	);
</script>

<template>
	<DialogRoot :open="open" :modal="props.modal" @update:open="updateOpen">
		<DialogPortal :to="portalTarget">
			<UiTransition preset="fade"
				><DialogOverlay
					v-if="props.modal && open"
					force-mount
					data-ui="dialog-overlay"
					:data-sheet="transition === 'sheet' || undefined"
					class="ui-dialog-overlay"
			/></UiTransition>
			<UiTransition :preset="transition"
				><DialogContent
					v-if="open"
					force-mount
					as-child
					@open-auto-focus="focusAutofocusTarget"
					@close-auto-focus="restoreFocus"
					@escape-key-down="escapeKeyDown"
					@interact-outside="
						(event) => (props.closeDisabled || !props.closeOnInteractOutside) && event.preventDefault()
					"
				>
					<div
						ref="element"
						v-bind="{
							...$attrs,
							...(!props.description && !('aria-describedby' in $attrs)
								? { 'aria-describedby': undefined }
								: {}),
						}"
						data-ui="dialog"
						:data-size="props.size"
						:data-compact="geometry.compact.value || undefined"
						:data-sheet="sheet || undefined"
						:data-geometry="geometry.enabled.value || undefined"
						:data-draggable="(geometry.enabled.value && props.draggable) || undefined"
						:style="[geometry.viewportStyle.value, geometry.style.value]"
						class="ui-dialog"
					>
						<div class="ui-dialog__surface" data-ui-part="dialog-surface">
							<UiScrollArea as-child :gutter="props.gutter" overflow="hidden"
								><header
									v-toast-boundary
									class="ui-dialog__header"
									data-ui-part="dialog-header"
									:data-ui-selection="geometry.enabled.value && props.draggable ? 'none' : undefined"
								>
									<div class="ui-dialog__heading" data-ui-part="dialog-heading">
										<DialogTitle class="ui-dialog__title" data-ui-part="dialog-title"
											><slot name="title" :title="props.title">{{
												props.title
											}}</slot></DialogTitle
										><DialogDescription v-if="props.description" class="ui-dialog__description">{{
											props.description
										}}</DialogDescription>
									</div>
									<DialogClose v-if="props.showClose" as-child
										><UiButton
											class="ui-dialog__close"
											data-ui-part="dialog-close"
											appearance="ghost"
											icon-only
											:disabled="props.closeDisabled"
											:aria-label="props.closeLabel"
											><X :size="18" /></UiButton
									></DialogClose></header
							></UiScrollArea>
							<slot name="body" :close="close">
								<UiScrollArea
									v-if="$slots.default"
									:gutter="props.gutter"
									:scrollbar="props.scrollbar"
									class="ui-dialog__body"
									:aria-label="props.title"
									data-ui-part="dialog-body"
									><slot :close="close"
								/></UiScrollArea>
							</slot>
							<UiScrollArea v-if="$slots.footer" as-child :gutter="props.gutter" overflow="hidden"
								><footer class="ui-dialog__footer" data-ui-part="dialog-footer">
									<slot name="footer" :close="close" /></footer
							></UiScrollArea>
						</div>
						<UiResizeHandle
							v-if="geometry.enabled.value && props.resizable"
							edges
							:label="resizeLabel"
							@resize="geometry.resizeBy"
						/>
					</div> </DialogContent
			></UiTransition>
		</DialogPortal>
	</DialogRoot>
</template>

<style scoped>
	/* Reka 管理焦点、键盘、嵌套弹层及可访问 ID；此处只维护结构与主题变量。 */
	.ui-dialog-overlay {
		position: fixed;
		inset: 0;
		z-index: var(--ui-dialog-z-index, 100);
		background: var(--ui-dialog-overlay, #17152b55);
		backdrop-filter: var(--ui-dialog-overlay-filter, blur(7px));
	}
	.ui-dialog-overlay[data-sheet] {
		backdrop-filter: none;
	}
	.ui-dialog {
		--_dialog-visible-height: calc(100dvh - var(--_dialog-viewport-top) - var(--_dialog-viewport-bottom));
		--_dialog-padding-inline: var(--ui-dialog-padding, 26px);
		--_dialog-section-padding: clamp(10px, calc(var(--ui-dialog-padding, 26px) - 10px), 16px);
		--_dialog-titlebar-height: var(--_dialog-wide-titlebar-height, 68px);
		--_dialog-close-height: clamp(32px, calc(var(--_dialog-titlebar-height) / 2 + 2px), 40px);
		--_dialog-surface: var(--ui-dialog-background, var(--ui-surface));
		--_dialog-close-border: color-mix(in srgb, var(--ui-border) 76%, var(--_dialog-surface));

		position: fixed;
		top: calc(var(--_dialog-viewport-top) + var(--_dialog-visible-height) / 2);
		left: 50%;
		z-index: var(--ui-dialog-z-index, 100);
		display: flex;
		flex-direction: column;
		width: min(var(--ui-dialog-width, var(--_ui-dialog-width, 560px)), calc(100vw - 32px));
		max-height: calc(var(--_dialog-visible-height) - 48px);
		padding: 0;
		transform: translate(-50%, -50%);
		border: 1px solid var(--ui-dialog-border, var(--_dialog-edge, var(--ui-border)));
		border-radius: var(--ui-dialog-radius, 24px);
		background: var(--_dialog-surface);
		color: var(--ui-dialog-text, var(--ui-text));
		box-shadow: var(--ui-dialog-shadow, var(--_dialog-elevation, 0 8px 24px #18142f1a, 0 28px 72px #18142f33));
	}
	html[data-ui-dialog-titlebar-size='compact'] .ui-dialog {
		--_dialog-wide-titlebar-height: 52px;
		--_dialog-compact-titlebar-height: 38px;
	}
	html[data-ui-dialog-titlebar-size='comfortable'] .ui-dialog {
		--_dialog-wide-titlebar-height: 76px;
		--_dialog-compact-titlebar-height: 54px;
	}
	:where([data-ui-mode='dark']:not([data-ui-theme-mode='light']), [data-ui-theme-mode='dark']) .ui-dialog {
		--_dialog-edge: color-mix(in srgb, var(--ui-text) 23%, var(--ui-border));
		--_dialog-close-border: color-mix(in srgb, var(--ui-text) 13%, var(--ui-border));
		--_dialog-elevation: 0 8px 24px #0005, 0 28px 72px #0009;
	}
	.ui-dialog__surface {
		display: flex;
		flex: 1 1 auto;
		flex-direction: column;
		min-width: 0;
		min-height: 0;
		overflow: hidden;
		border-radius: inherit;
	}
	.ui-dialog[data-size='sm'] {
		--_ui-dialog-width: 360px;
	}
	.ui-dialog[data-size='lg'] {
		--_ui-dialog-width: 760px;
	}
	.ui-dialog[data-size='xl'] {
		--_ui-dialog-width: 960px;
	}
	.ui-dialog[data-size='fullscreen'] {
		inset: var(--_dialog-viewport-top) 0 var(--_dialog-viewport-bottom);
		width: 100%;
		height: var(--_dialog-visible-height);
		max-height: none;
		border-radius: 0;
		transform: none;
	}
	.ui-dialog:focus {
		outline: none;
	}
	.ui-dialog__header {
		display: flex;
		flex-shrink: 0;
		align-items: center;
		justify-content: space-between;
		gap: 18px;
		min-block-size: var(--_dialog-titlebar-height);
		padding: calc((var(--_dialog-titlebar-height) - var(--_dialog-close-height)) / 2) var(--_dialog-padding-inline);
		background: linear-gradient(
			to bottom,
			color-mix(in srgb, var(--ui-text) 6%, transparent) calc(100% - 16px),
			transparent
		);
	}
	.ui-dialog__close {
		--ui-button-height: var(--_dialog-close-height);
		--ui-button-background: color-mix(in srgb, var(--_dialog-surface) 72%, transparent);
		--ui-button-border: var(--_dialog-close-border);
		--ui-button-hover-background: var(--_dialog-surface);
		--ui-button-hover-border: var(--ui-border);
		--ui-button-text: var(--ui-muted);
		flex: none;
	}
	.ui-dialog__close :deep(svg) {
		--_dialog-close-icon-size: calc(var(--_dialog-close-height) / 2);

		inline-size: var(--_dialog-close-icon-size);
		block-size: var(--_dialog-close-icon-size);
	}
	.ui-dialog__heading {
		min-width: 0;
	}
	.ui-dialog[data-draggable] .ui-dialog__header {
		cursor: grab;
		touch-action: none;
	}
	.ui-dialog[data-draggable] .ui-dialog__header:active {
		cursor: grabbing;
	}
	.ui-dialog__title {
		margin: 0;
		font-size: var(--ui-dialog-title-font-size, 19px);
		font-weight: 650;
		line-height: 1.5;
		letter-spacing: -0.5px;
		overflow-wrap: anywhere;
	}
	.ui-dialog__description {
		margin: 8px 0 0;
		font-size: 12px;
		line-height: 1.8;
		color: var(--ui-muted);
		overflow-wrap: anywhere;
	}
	.ui-dialog__body {
		min-height: 0;
		padding: 18px var(--_dialog-padding-inline) var(--ui-dialog-padding, 26px);
	}
	.ui-dialog__body:where(:has(+ .ui-dialog__footer)) {
		padding-block-end: var(--_dialog-section-padding);
	}
	.ui-dialog[data-geometry] .ui-dialog__body {
		flex: 1 1 auto;
	}
	.ui-dialog__footer {
		display: flex;
		flex-shrink: 0;
		flex-wrap: wrap;
		align-items: center;
		align-content: center;
		min-block-size: calc(var(--ui-dialog-footer-min-content-height, 0px) + 2 * var(--_dialog-section-padding));
		gap: var(--ui-dialog-footer-gap, 12px);
		padding: var(--_dialog-section-padding) var(--_dialog-padding-inline);
		background: linear-gradient(
			to top,
			color-mix(in srgb, var(--ui-text) 4%, transparent) calc(100% - 14px),
			transparent
		);
	}
	.ui-dialog__footer > :deep(*) {
		flex: 1 1 0;
		min-width: 0;
	}
	.ui-dialog__footer :deep([data-ui='button']) {
		--ui-button-height: var(--ui-dialog-action-height, 36px);
		--ui-button-border: color-mix(in srgb, currentColor 28%, var(--ui-border));
		--ui-button-hover-border: color-mix(in srgb, currentColor 44%, var(--ui-border));
	}
	.ui-dialog__footer :deep([data-ui='button'][data-appearance='solid'][data-tone='primary']) {
		--ui-button-border: var(--ui-primary-hover);
		--ui-button-hover-border: color-mix(in srgb, var(--ui-primary-hover) 78%, var(--ui-text));
	}
	html[data-layout-profile='compact'] .ui-dialog {
		--ui-dialog-padding: 20px;
		max-height: calc(var(--_dialog-visible-height) - 32px);
	}
	html[data-layout-profile='compact'] .ui-dialog[data-size='fullscreen'] {
		max-height: none;
	}

	@media (max-width: 699px) {
		.ui-dialog {
			--_dialog-padding-inline: min(var(--ui-dialog-padding, 26px), 16px);
			--_dialog-titlebar-height: var(--_dialog-compact-titlebar-height, 46px);
			--_dialog-close-height: clamp(28px, calc(var(--_dialog-titlebar-height) - 12px), 38px);
		}
		.ui-dialog__header {
			gap: 12px;
		}
		.ui-dialog__title {
			font-size: var(--ui-dialog-title-font-size, 17px);
			line-height: 1.35;
		}
		.ui-dialog__body {
			padding-block-start: 16px;
		}
	}
</style>
