<script setup lang="ts">
	import { computed, ref } from 'vue';
	import { unrefElement, useElementSize } from '@vueuse/core';
	import { useUiMotion } from '../ui-motion-api.js';
	import { useTransientOverlay } from '../ui-overlay.js';
	import type { UiSelectProps } from '../ui-component-types.js';
	import {
		SelectContent,
		SelectIcon,
		SelectItem,
		SelectItemIndicator,
		SelectItemText,
		SelectPortal,
		SelectRoot,
		SelectScrollDownButton,
		SelectScrollUpButton,
		SelectTrigger,
		SelectValue,
		SelectViewport,
	} from 'reka-ui';
	import { Check, ChevronDown, ChevronUp } from '@lucide/vue';
	defineOptions({ inheritAttrs: false });
	const value = defineModel<string>();
	const open = defineModel<boolean>('open', { default: false });
	const trigger = ref<InstanceType<typeof SelectTrigger>>();
	// Keep the popup width independent of transforms on the trigger's ancestors.
	const { width: triggerWidth } = useElementSize(() => (open.value ? trigger.value : undefined), undefined, {
		box: 'border-box',
	});
	const popupMinWidth = computed(() => {
		const element = unrefElement(trigger);
		return (triggerWidth.value || (element instanceof HTMLElement ? element.offsetWidth : 0)) + 'px';
	});
	const { play } = useUiMotion();
	const visibleClip = 'inset(-48px)';
	const props = withDefaults(defineProps<UiSelectProps>(), {
		density: 'default',
		required: false,
		disabled: false,
		invalid: false,
		block: false,
		appearance: 'plain',
		textAlign: 'start',
		contentAlign: 'center',
	});
	const unavailable = computed(() => props.disabled || props.options.length === 0);
	const overlay = useTransientOverlay(open, unavailable);
	// 选项弹层装卸会暂时清空 Reka 的选项登记；触发器文字由稳定的数据源提供。
	const selectedLabel = computed(
		() => props.options.find((option) => option.value === value.value)?.label ?? props.placeholder ?? '',
	);
	let pendingContent: HTMLElement | null = null;

	function beforeEnter(wrapper: Element) {
		pendingContent = wrapper.querySelector<HTMLElement>('[data-ui="select-content"]');
		pendingContent?.setAttribute('data-positioning', '');
	}

	function placed() {
		if (!open.value || !pendingContent) return;
		const content = pendingContent;
		pendingContent = null;
		// Reka moves the wrapper into place before emitting placed. Animate only the content.
		content.removeAttribute('data-positioning');
		const openingClip = content.dataset.side === 'top' ? 'inset(18px -48px -48px)' : 'inset(-48px -48px 18px)';
		play(
			content,
			[
				{ opacity: 0, clipPath: openingClip },
				{ opacity: 1, clipPath: visibleClip },
			],
			150,
		);
	}

	function leave(wrapper: Element, done: () => void) {
		const content = wrapper.querySelector<HTMLElement>('[data-ui="select-content"]');
		if (!content || content === pendingContent) {
			pendingContent = null;
			done();
			return;
		}
		wrapper.setAttribute('inert', '');
		play(
			content,
			[
				{ opacity: 1, clipPath: visibleClip },
				{ opacity: 0, clipPath: visibleClip },
			],
			90,
			done,
		);
	}
</script>

<template>
	<SelectRoot
		v-model="value"
		v-model:open="open"
		:name="props.name"
		:required="props.required"
		:disabled="unavailable"
	>
		<SelectTrigger
			ref="trigger"
			v-bind="$attrs"
			data-ui="select"
			:data-density="props.density"
			:data-appearance="props.appearance"
			:data-text-align="props.textAlign"
			:aria-invalid="props.invalid || undefined"
			class="ui-select"
			:class="{ 'ui-select--block': props.block }"
		>
			<SelectValue class="ui-select__value" :placeholder="props.placeholder">{{ selectedLabel }}</SelectValue>
			<SelectIcon class="ui-select__icon"><ChevronDown :size="15" /></SelectIcon>
		</SelectTrigger>
		<SelectPortal :to="overlay.target.value" v-if="props.options.length">
			<Transition appear :css="false" @before-enter="beforeEnter" @leave="leave">
				<SelectContent
					v-if="open"
					force-mount
					data-ui="select-content"
					:data-appearance="props.appearance"
					:data-text-align="props.textAlign"
					:data-match-trigger-width="props.matchTriggerWidth || undefined"
					class="ui-select-content"
					:style="{
						minWidth: `min(${popupMinWidth}, var(--reka-select-content-available-width, calc(100vw - 24px)))`,
						width: props.matchTriggerWidth ? popupMinWidth : undefined,
					}"
					position="popper"
					:body-lock="false"
					:disable-outside-pointer-events="false"
					@placed="placed"
					@pointer-down-outside="overlay.interactOutside"
					@close-auto-focus="overlay.closeAutoFocus"
					:align="props.contentAlign"
					:side-offset="6"
					:collision-padding="overlay.collisionPadding.value"
				>
					<SelectScrollUpButton class="ui-select-scroll"><ChevronUp :size="15" /></SelectScrollUpButton>
					<SelectViewport class="ui-select-viewport">
						<SelectItem
							v-for="option in props.options"
							:key="option.value"
							:value="option.value"
							:disabled="option.disabled"
							class="ui-select-option"
						>
							<SelectItemText class="ui-select-option__label">{{ option.label }}</SelectItemText>
							<SelectItemIndicator
								v-if="props.appearance === 'filled'"
								class="ui-select-option__indicator"
							>
								<Check :size="13" aria-hidden="true" />
							</SelectItemIndicator>
						</SelectItem>
					</SelectViewport>
					<SelectScrollDownButton class="ui-select-scroll"><ChevronDown :size="15" /></SelectScrollDownButton>
				</SelectContent>
			</Transition>
		</SelectPortal>
	</SelectRoot>
</template>

<style scoped>
	/* Reka 负责焦点、键盘、原生表单值和弹层定位；主题只覆盖 --ui-* 变量。 */
	.ui-select {
		--_ui-select-fill: var(--ui-surface, #fff);
		--_ui-select-border: var(--ui-border, #eae7f0);
		--_ui-select-active-border: var(--ui-primary, #8b63d3);

		display: inline-flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--ui-control-gap, var(--_ui-control-gap, 8px));
		min-width: 0;
		max-width: 100%;
		height: var(--ui-select-height, var(--ui-control-height, var(--_ui-control-height, 36px)));
		padding: 0 var(--ui-control-padding-inline, var(--_ui-control-padding-inline, 11px));
		border: 1px solid var(--ui-select-border, var(--_ui-select-border));
		border-radius: var(--ui-select-radius, var(--ui-control-radius, 9px));
		background: var(--ui-select-background, var(--_ui-select-fill));
		color: var(--ui-select-text, var(--ui-text, #302d40));
		font-family: var(--ui-font-family, inherit);
		font-size: var(--ui-select-font-size, var(--ui-control-font-size, var(--_ui-control-font-size, 13px)));
		font-weight: inherit;
		line-height: 1.5;
		text-align: start;
		cursor: pointer;
		user-select: none;
		-webkit-user-select: none;
		caret-color: transparent;
		transition:
			border-color var(--ui-motion-duration, 140ms) ease,
			box-shadow var(--ui-motion-duration, 140ms) ease;
	}
	.ui-select--block {
		width: 100%;
	}
	.ui-select__value {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.ui-select__icon {
		display: flex;
		flex: none;
		color: var(--ui-muted, #8b879a);
	}
	.ui-select[data-text-align='center'] {
		--_ui-select-center-inset: var(--ui-select-center-inset, 26px);
		display: inline-grid;
		grid-template-columns: minmax(0, var(--_ui-select-center-inset)) minmax(0, 1fr) minmax(
				0,
				var(--_ui-select-center-inset)
			);
		gap: 0;
		padding-inline: 0;
		text-align: center;
	}
	.ui-select[data-text-align='center'] .ui-select__value {
		grid-column: 2;
	}
	.ui-select[data-text-align='center'] .ui-select__icon {
		grid-column: 3;
		justify-self: center;
	}
	.ui-select[data-appearance='filled'] {
		--_ui-select-fill: color-mix(in srgb, var(--ui-muted, #8b879a) 9%, var(--ui-surface, #fff));
		--_ui-select-border: color-mix(in srgb, var(--ui-muted, #8b879a) 14%, var(--ui-border, #eae7f0));
		--_ui-select-active-border: color-mix(in srgb, var(--ui-primary, #8b63d3) 45%, var(--ui-border, #eae7f0));
	}
	.ui-select[data-appearance='filled'] .ui-select__value {
		font-weight: 480;
	}
	.ui-select[data-appearance='filled'][data-state='open'] {
		--_ui-select-fill: color-mix(in srgb, var(--ui-primary, #8b63d3) 11%, var(--ui-surface, #fff));
		--_ui-select-active-border: color-mix(in srgb, var(--ui-primary, #8b63d3) 70%, var(--ui-border, #eae7f0));
	}
	.ui-select[data-appearance='filled'][data-state='open'] .ui-select__icon {
		color: var(--ui-primary, #8b63d3);
		transform: rotate(180deg);
	}
	.ui-select[data-placeholder] {
		color: var(--ui-muted, #8b879a);
	}
	.ui-select:not(:disabled):hover,
	.ui-select[data-state='open'] {
		border-color: var(--_ui-select-active-border);
	}
	.ui-select:focus-visible {
		outline: 2px solid var(--ui-primary, #8b63d3);
		outline-offset: 2px;
	}
	.ui-select[aria-invalid='true'] {
		border-color: var(--ui-danger, #ca5468);
	}
	.ui-select:disabled {
		cursor: not-allowed;
		opacity: var(--ui-disabled-opacity, 0.55);
	}
	/* SelectContent 的多层透传不保留父级 scope 属性，弹层用唯一全局类名定位。 */
	:global(.ui-select-content) {
		--_ui-select-menu-border: var(--ui-border, #eae7f0);
		--_ui-select-menu-fill: var(--ui-surface, #fff);
		--_ui-select-menu-shadow: 0 12px 36px #17132d24;

		z-index: var(--ui-select-z-index, 110);
		width: max-content;
		max-width: min(calc(100vw - 24px), var(--reka-select-content-available-width));
		max-height: min(320px, var(--reka-select-content-available-height));
		overflow: hidden;
		border: 1px solid var(--ui-select-border, var(--_ui-select-menu-border));
		border-radius: var(--ui-select-menu-radius, 12px);
		background: var(--ui-select-menu-background, var(--_ui-select-menu-fill));
		color: var(--ui-select-text, var(--ui-text, #302d40));
		font-family: var(--ui-font-family, inherit);
		font-size: var(--ui-select-option-font-size, 13px);
		box-shadow: var(--ui-select-shadow, var(--_ui-select-menu-shadow));
		text-align: start;
		user-select: none;
		-webkit-user-select: none;
		caret-color: transparent;
	}
	:global(.ui-select-content[data-text-align='center']) {
		text-align: center;
	}
	:global(.ui-select-content[data-appearance='filled']) {
		--_ui-select-menu-border: color-mix(in srgb, var(--ui-muted, #8b879a) 19%, var(--ui-border, #eae7f0));
		--_ui-select-menu-fill: light-dark(
			color-mix(in srgb, white 40%, var(--ui-surface, #fff)),
			color-mix(in srgb, var(--ui-muted, #8b879a) 10%, var(--ui-surface, #23202d))
		);
		--_ui-select-menu-shadow:
			0 12px 28px light-dark(#2010332e, #07050b99), 0 2px 5px light-dark(#20103317, #07050b73);
	}
	:global(.ui-select-content[data-appearance='filled'] .ui-select-viewport) {
		padding: 4px;
	}
	:global(.ui-select-content[data-appearance='filled'] .ui-select-option) {
		padding-inline: 19px;
	}
	:global(.ui-select-content[data-appearance='filled'][data-match-trigger-width] .ui-select-option) {
		padding-inline: 4px 20px;
	}
	:global(.ui-select-content[data-appearance='filled'] .ui-select-option[data-state='checked']) {
		background: color-mix(in srgb, var(--ui-primary, #8b63d3) 10%, transparent);
		font-weight: 500;
	}
	:global(.ui-select-content[data-appearance='filled'] .ui-select-option[data-highlighted]) {
		background: color-mix(in srgb, var(--ui-primary, #8b63d3) 17%, transparent);
	}
	:global(.ui-select-content .ui-select-option__indicator) {
		position: absolute;
		inset-block-start: 50%;
		inset-inline-end: 6px;
		display: flex;
		color: var(--ui-primary, #8b63d3);
		transform: translateY(-50%);
	}
	:global(.ui-select-content[data-positioning]) {
		opacity: 0;
	}
	.ui-select-viewport {
		padding: 5px;
	}
	.ui-select-option {
		position: relative;
		display: flex;
		align-items: center;
		min-height: var(--ui-select-option-height, 36px);
		padding: 7px 10px;
		border-radius: 7px;
		outline: none;
		cursor: pointer;
		user-select: none;
	}
	.ui-select-option__label {
		flex: 1;
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.ui-select-option[data-highlighted] {
		background: color-mix(in srgb, var(--ui-primary, #8b63d3) 12%, transparent);
	}
	.ui-select-option[data-disabled] {
		color: var(--ui-muted, #8b879a);
		opacity: var(--ui-disabled-opacity, 0.55);
		cursor: not-allowed;
	}
	.ui-select-scroll {
		display: flex;
		justify-content: center;
		align-items: center;
		height: 24px;
		color: var(--ui-muted, #8b879a);
	}
	@media (pointer: coarse) {
		.ui-select-option {
			min-height: 44px;
		}
	}
	@media (prefers-reduced-motion: reduce) {
		.ui-select {
			transition: none;
		}
	}
	@media (forced-colors: active) {
		.ui-select,
		:global(.ui-select-content) {
			background: Canvas;
			color: CanvasText;
			border-color: ButtonText;
			box-shadow: none;
		}
		.ui-select-option[data-highlighted] {
			outline: 1px solid Highlight;
		}
	}
</style>
