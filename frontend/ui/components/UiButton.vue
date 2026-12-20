<script setup lang="ts">
	import type { UiButtonProps } from '../ui-component-types.js';

	import { useTemplateRef, type VNodeChild } from 'vue';

	const props = withDefaults(defineProps<UiButtonProps>(), {
		appearance: 'soft',
		tone: 'neutral',
		density: 'default',
		type: 'button',
		disabled: false,
		loading: false,
		loadingAnimation: 'icon',
		block: false,
		iconOnly: false,
	});

	const slots = defineSlots<{
		default?: () => VNodeChild;
		leading?: () => VNodeChild;
		trailing?: () => VNodeChild;
	}>();

	const button = useTemplateRef<HTMLButtonElement>('button');

	defineExpose({
		focus(options?: FocusOptions): boolean {
			const target = button.value;
			if (!target?.isConnected || target.disabled || target.closest('[inert]')) return false;
			target.focus(options);
			return true;
		},
	});

	function animateIcon() {
		return props.loadingAnimation === 'icon' && (props.iconOnly || !!slots.leading);
	}

	function spinnerPlacement() {
		return !props.iconOnly && slots.leading ? 'leading' : 'content';
	}
</script>

<template>
	<button
		ref="button"
		data-ui="button"
		:data-ui-icon-only="props.iconOnly || undefined"
		:data-ui-tooltip="
			(props.title ?? (props.iconOnly && typeof $attrs['aria-label'] === 'string' ? $attrs['aria-label'] : '')) ||
			undefined
		"
		:data-appearance="props.appearance"
		:data-tone="props.tone"
		:data-density="props.density"
		:data-emphasized="props.emphasized || undefined"
		:type="props.type"
		:disabled="props.disabled || (props.loading && (!props.loadingFocusable || props.type !== 'button'))"
		:aria-disabled="(props.loading && props.loadingFocusable && props.type === 'button') || undefined"
		:aria-busy="props.loading || undefined"
		@click.capture="
			(event) => {
				if ((event.currentTarget as HTMLButtonElement).getAttribute('aria-disabled') === 'true') {
					event.preventDefault();
					event.stopImmediatePropagation();
				}
			}
		"
		:data-loading-animation="props.loading ? (animateIcon() ? 'icon' : 'spinner') : undefined"
		:data-loading-placement="props.loading && !animateIcon() ? spinnerPlacement() : undefined"
		class="ui-button"
		:class="{
			'ui-button--block': props.block,
			'ui-button--icon-only': props.iconOnly,
		}"
	>
		<span class="ui-button__content" data-ui-part="button-content">
			<span v-if="$slots.leading" class="ui-button__leading" data-ui-part="button-leading">
				<span class="ui-button__leading-content"><slot name="leading" /></span>
				<span
					v-if="props.loading && !animateIcon() && spinnerPlacement() === 'leading'"
					class="ui-button__loader"
					aria-hidden="true"
				>
					<span class="ui-button__spinner"></span>
				</span>
			</span>
			<slot />
			<slot name="trailing" />
		</span>
		<span
			v-if="props.loading && !animateIcon() && spinnerPlacement() === 'content'"
			class="ui-button__loader"
			aria-hidden="true"
		>
			<span class="ui-button__spinner"></span>
		</span>
	</button>
</template>

<style scoped>
	/*
	 * 基础按钮采用柔和胶囊造型与语义淡彩体系，默认轻盈无冗余毛玻璃开销。
	 * --ui-* 是允许主题与调用方覆盖的变量；--_ui-button-* 仅用于组件内部计算默认值。
	 * 不在按钮节点声明公共变量的默认值，以免遮住从 UI 根作用域继承的主题覆盖。
	 */
	.ui-button {
		--_ui-button-height: var(--ui-button-height, var(--ui-control-height, var(--_ui-control-height, 34px)));
		--_ui-button-page: var(--ui-background, #ffffff);
		--_ui-button-surface: var(--ui-surface, #f7f8fa);
		--_ui-button-text: var(--ui-text, #292537);
		--_ui-button-border: var(--ui-border, #d2d7df);
		--_ui-button-disabled-fill: var(
			--ui-disabled-background,
			color-mix(in srgb, var(--_ui-button-text) 5%, transparent)
		);
		--_ui-button-disabled-text: var(
			--ui-disabled-text,
			color-mix(in srgb, var(--_ui-button-text) 38%, transparent)
		);
		--_ui-button-disabled-border: var(
			--ui-disabled-border,
			color-mix(in srgb, var(--_ui-button-text) 8%, transparent)
		);
		--_ui-button-ink: var(--_ui-button-text);
		--_ui-button-fill: light-dark(
			color-mix(in srgb, var(--_ui-button-text) 5.5%, rgba(255, 255, 255, 0.72)),
			color-mix(in srgb, var(--_ui-button-text) 9%, transparent)
		);
		--_ui-button-fill-hover: light-dark(
			color-mix(in srgb, var(--_ui-button-text) 10%, rgba(255, 255, 255, 0.88)),
			color-mix(in srgb, var(--_ui-button-text) 15%, transparent)
		);
		--_ui-button-fill-active: light-dark(
			color-mix(in srgb, var(--_ui-button-text) 14%, rgba(255, 255, 255, 0.92)),
			color-mix(in srgb, var(--_ui-button-text) 20%, transparent)
		);
		--_ui-button-edge: color-mix(in srgb, var(--_ui-button-text) 13%, transparent);
		--_ui-button-edge-hover: color-mix(in srgb, var(--_ui-button-text) 22%, transparent);
		--_ui-button-shadow: none;
		--_ui-button-shadow-hover: none;
		--_ui-button-shadow-active: none;

		box-sizing: border-box;
		position: relative;
		display: inline-flex;
		min-width: var(--_ui-button-height);
		min-height: var(--_ui-button-height);
		height: var(--_ui-button-height);
		align-items: center;
		justify-content: center;
		gap: var(--ui-button-gap, var(--ui-control-gap, var(--_ui-control-gap, 7px)));
		margin: 0;
		padding-block: 0;
		padding-inline: var(
			--ui-button-padding-inline,
			var(--ui-control-padding-inline, var(--_ui-control-padding-inline, 14px))
		);
		border: 1px solid var(--ui-button-border, var(--_ui-button-edge));
		border-radius: var(--ui-button-radius, var(--_ui-button-radius, 999px));
		background-color: var(--ui-button-background, var(--_ui-button-fill));
		background-image: var(--ui-button-background-image, none);
		color: var(--ui-button-text, var(--_ui-button-ink));
		font-family: var(--ui-font-family, inherit);
		font-size: var(--ui-button-font-size, var(--ui-control-font-size, var(--_ui-control-font-size, 13px)));
		font-weight: var(--ui-button-font-weight, 600);
		line-height: 1;
		white-space: nowrap;
		box-shadow: var(--ui-button-shadow, var(--_ui-button-shadow));
		-webkit-backdrop-filter: var(--ui-button-backdrop-filter, none);
		backdrop-filter: var(--ui-button-backdrop-filter, none);
		appearance: none;
		cursor: pointer;
		user-select: none;
		-webkit-tap-highlight-color: transparent;
		transition:
			background-color var(--ui-motion-duration, 140ms) var(--ui-motion-ease, cubic-bezier(0.2, 0.8, 0.2, 1)),
			border-color var(--ui-motion-duration, 140ms) var(--ui-motion-ease, cubic-bezier(0.2, 0.8, 0.2, 1)),
			color var(--ui-motion-duration, 140ms) var(--ui-motion-ease, cubic-bezier(0.2, 0.8, 0.2, 1)),
			box-shadow var(--ui-motion-duration, 140ms) var(--ui-motion-ease, cubic-bezier(0.2, 0.8, 0.2, 1));
	}

	:where([data-ui-mode='dark']:not([data-ui-theme-mode='light']), [data-ui-theme-mode='dark']) .ui-button,
	.ui-button:where([data-ui-mode='dark']:not([data-ui-theme-mode='light']), [data-ui-theme-mode='dark']) {
		--_ui-button-page: var(--ui-background, #18161f);
		--_ui-button-surface: var(--ui-surface, #23202d);
		--_ui-button-text: var(--ui-text, #e8e4f1);
		--_ui-button-border: var(--ui-border, #363141);
	}

	.ui-button[data-density='large'] {
		--_ui-control-height: 38px;
		--_ui-control-padding-inline: 20px;
		--_ui-control-font-size: 13px;
		font-weight: var(--ui-button-font-weight, 650);
	}

	.ui-button--block {
		width: 100%;
	}

	.ui-button--icon-only {
		width: var(--_ui-button-height);
		padding-inline: 0;
	}

	.ui-button[data-tone='primary'] {
		--_ui-button-accent: var(--ui-primary, #7752b4);
	}

	.ui-button[data-tone='danger'] {
		--_ui-button-accent: var(--ui-danger, #b03e54);
	}

	.ui-button[data-tone='success'] {
		--_ui-button-accent: var(--ui-success, #326b58);
	}

	.ui-button[data-tone='warning'] {
		--_ui-button-accent: var(--ui-warning, #875b21);
	}

	.ui-button:is([data-tone='primary'], [data-tone='danger'], [data-tone='success'], [data-tone='warning']) {
		--_ui-button-ink: var(--_ui-button-accent);
		--_ui-button-fill: color-mix(in srgb, var(--_ui-button-accent) 10%, transparent);
		--_ui-button-fill-hover: color-mix(in srgb, var(--_ui-button-accent) 17%, transparent);
		--_ui-button-fill-active: color-mix(in srgb, var(--_ui-button-accent) 23%, transparent);
		--_ui-button-edge: color-mix(in srgb, var(--_ui-button-accent) 19%, transparent);
		--_ui-button-edge-hover: color-mix(in srgb, var(--_ui-button-accent) 30%, transparent);
	}

	.ui-button[data-appearance='solid'] {
		--_ui-button-fill: var(--_ui-button-text);
		--_ui-button-fill-hover: color-mix(in srgb, var(--_ui-button-text) 86%, var(--_ui-button-page));
		--_ui-button-fill-active: color-mix(in srgb, var(--_ui-button-text) 78%, var(--_ui-button-page));
		--_ui-button-ink: var(--_ui-button-page);
		--_ui-button-edge: transparent;
		--_ui-button-edge-hover: transparent;
		--_ui-button-shadow: 0 4px 12px -6px rgb(0 0 0 / 24%);
		--_ui-button-shadow-hover: 0 6px 16px -6px rgb(0 0 0 / 32%);
		--_ui-button-shadow-active: none;
	}

	.ui-button[data-appearance='solid'][data-tone='primary'] {
		--_ui-button-fill: var(--ui-primary, #7752b4);
		--_ui-button-fill-hover: var(--ui-primary-hover, #65419f);
		--_ui-button-fill-active: color-mix(
			in srgb,
			var(--ui-primary-hover, #65419f) 90%,
			light-dark(#000000, #ffffff)
		);
		--_ui-button-ink: var(--ui-primary-text, #ffffff);
		--_ui-button-edge: transparent;
		--_ui-button-edge-hover: transparent;
		--_ui-button-shadow: 0 4px 12px -6px color-mix(in srgb, var(--ui-primary, #7752b4) 52%, transparent);
		--_ui-button-shadow-hover: 0 6px 16px -6px color-mix(in srgb, var(--ui-primary, #7752b4) 62%, transparent);
		--_ui-button-shadow-active: none;
	}

	.ui-button[data-appearance='solid']:is([data-tone='danger'], [data-tone='success'], [data-tone='warning']) {
		--_ui-button-fill: var(--_ui-button-accent);
		--_ui-button-fill-hover: color-mix(in srgb, var(--_ui-button-accent) 88%, light-dark(#000000, #ffffff));
		--_ui-button-fill-active: color-mix(in srgb, var(--_ui-button-accent) 80%, light-dark(#000000, #ffffff));
		--_ui-button-ink: light-dark(#ffffff, #181422);
		--_ui-button-edge: transparent;
		--_ui-button-edge-hover: transparent;
		--_ui-button-shadow: 0 4px 12px -6px color-mix(in srgb, var(--_ui-button-accent) 52%, transparent);
		--_ui-button-shadow-hover: 0 6px 16px -6px color-mix(in srgb, var(--_ui-button-accent) 62%, transparent);
		--_ui-button-shadow-active: none;
	}

	.ui-button[data-appearance='ghost'] {
		--_ui-button-fill: transparent;
		--_ui-button-fill-hover: color-mix(in srgb, var(--_ui-button-text) 7%, transparent);
		--_ui-button-fill-active: color-mix(in srgb, var(--_ui-button-text) 11%, transparent);
		--_ui-button-edge: transparent;
		--_ui-button-edge-hover: transparent;
		--_ui-button-shadow: none;
		--_ui-button-shadow-hover: none;
		--_ui-button-shadow-active: none;
	}

	.ui-button[data-appearance='ghost']:is(
			[data-tone='primary'],
			[data-tone='danger'],
			[data-tone='success'],
			[data-tone='warning']
		) {
		--_ui-button-fill-hover: color-mix(in srgb, var(--_ui-button-accent) 11%, transparent);
		--_ui-button-fill-active: color-mix(in srgb, var(--_ui-button-accent) 17%, transparent);
	}

	/* 浮起按钮。调用方可传入局部强调色，不需要了解阴影或交互态。 */
	.ui-button[data-appearance='raised'] {
		--_ui-button-color: var(--ui-button-accent, var(--_ui-button-accent, var(--ui-primary)));
		--_ui-button-ink: var(--_ui-button-text);
		--_ui-button-fill: light-dark(#ffffffdb, #ffffff1f);
		--_ui-button-fill-hover: color-mix(
			in srgb,
			var(--_ui-button-color) 14%,
			light-dark(white, var(--_ui-button-surface))
		);
		--_ui-button-fill-active: color-mix(
			in srgb,
			var(--_ui-button-color) 22%,
			light-dark(white, var(--_ui-button-surface))
		);
		--_ui-button-edge: color-mix(in srgb, var(--_ui-button-color) 26%, transparent);
		--_ui-button-edge-hover: color-mix(in srgb, var(--_ui-button-color) 40%, transparent);
		--_ui-button-shadow: 0 3px 10px -6px color-mix(in srgb, var(--_ui-button-color) 28%, rgb(28 22 58 / 16%));
		--_ui-button-shadow-hover: 0 4px 12px -6px color-mix(in srgb, var(--_ui-button-color) 34%, rgb(28 22 58 / 18%));
		--_ui-button-shadow-active: var(--_ui-button-shadow);
	}
	.ui-button[data-appearance='raised'][data-tone='neutral'].ui-button--icon-only {
		--_ui-button-ink: var(--ui-muted, var(--_ui-button-text));
		--_ui-button-ink-hover: var(--_ui-button-color);
		--_ui-button-fill: light-dark(rgb(255 255 255 / 78%), rgb(38 34 54 / 80%));
		--_ui-button-fill-hover: light-dark(
			white,
			color-mix(in srgb, var(--_ui-button-color) 14%, var(--_ui-button-surface))
		);
		--_ui-button-fill-active: var(--_ui-button-fill);
		--_ui-button-edge: light-dark(#fffffff0, #ffffff1a);
		--_ui-button-edge-hover: color-mix(in srgb, var(--_ui-button-color) 26%, transparent);
		--_ui-button-shadow:
			0 6px 18px -8px light-dark(rgb(48 36 84 / 14%), rgb(0 0 0 / 44%)),
			0 1px 2px light-dark(rgb(48 36 84 / 5%), rgb(0 0 0 / 24%)), inset 0 1px 0 light-dark(#fffffffa, #ffffff14);
		--_ui-button-shadow-hover: var(--_ui-button-shadow);
	}
	.ui-button[data-appearance='raised']:not([data-tone='neutral']) {
		--_ui-button-ink: light-dark(white, #161324);
		--_ui-button-fill: var(--_ui-button-color);
		--_ui-button-fill-hover: color-mix(in srgb, var(--_ui-button-color) 88%, black);
		--_ui-button-fill-active: color-mix(in srgb, var(--_ui-button-color) 82%, black);
		--_ui-button-edge: transparent;
		--_ui-button-edge-hover: transparent;
		--_ui-button-shadow: 0 4px 12px -6px color-mix(in srgb, var(--_ui-button-color) 44%, transparent);
		--_ui-button-shadow-hover: 0 6px 16px -6px color-mix(in srgb, var(--_ui-button-color) 56%, transparent);
	}

	/* 淡色胶囊在悬停时突出语义色。 */
	.ui-button[data-appearance='chip'] {
		--_ui-button-edge: transparent;
		--_ui-button-edge-hover: transparent;
		--_ui-button-fill: color-mix(in srgb, var(--_ui-button-accent) 13%, var(--ui-button-chip-surface, #ffffff99));
		--_ui-button-fill-hover: var(--_ui-button-accent);
		--_ui-button-fill-active: color-mix(in srgb, var(--_ui-button-accent) 88%, black);
		--_ui-button-ink-hover: white;
	}
	.ui-button[data-appearance='chip'][data-tone='primary'] {
		--_ui-button-ink-hover: var(--ui-primary-text);
	}
	.ui-button[data-appearance='chip'][data-tone='danger'] {
		--_ui-button-fill: color-mix(in srgb, var(--_ui-button-accent) 12%, light-dark(white, var(--_ui-button-page)));
	}
	.ui-button[data-appearance='chip'][data-tone='warning'] {
		--_ui-button-fill: color-mix(in srgb, var(--_ui-button-accent) 16%, var(--ui-button-chip-surface, #ffffff99));
	}
	.ui-button[data-appearance='chip'][data-tone='neutral'] {
		--_ui-button-fill: var(
			--ui-button-chip-surface,
			color-mix(in srgb, var(--_ui-button-text) 6%, var(--_ui-button-page))
		);
		--_ui-button-fill-hover: color-mix(in srgb, var(--ui-primary) 15%, var(--ui-button-chip-surface, white));
		--_ui-button-fill-active: color-mix(in srgb, var(--ui-primary) 22%, var(--ui-button-chip-surface, white));
		--_ui-button-ink-hover: var(--ui-primary);
	}
	.ui-button[data-appearance='chip'][data-emphasized] {
		--_ui-button-fill: light-dark(
			white,
			color-mix(in srgb, var(--_ui-button-accent, var(--ui-primary)) 22%, var(--_ui-button-surface))
		);
	}

	/* 不透明的浅色操作按钮，可在工具栏和表单中复用。 */
	.ui-button[data-appearance='tinted'] {
		--_ui-button-color: var(--ui-button-accent, var(--_ui-button-accent, var(--_ui-button-text)));
		--_ui-button-fill: color-mix(in srgb, var(--_ui-button-color) 11%, var(--_ui-button-surface));
		--_ui-button-fill-hover: color-mix(in srgb, var(--_ui-button-color) 19%, var(--_ui-button-surface));
		--_ui-button-fill-active: color-mix(in srgb, var(--_ui-button-color) 25%, var(--_ui-button-surface));
		--_ui-button-edge: color-mix(in srgb, var(--_ui-button-color) 26%, var(--_ui-button-border));
		--_ui-button-edge-hover: color-mix(in srgb, var(--_ui-button-color) 46%, var(--_ui-button-border));
	}
	.ui-button[data-appearance='tinted'].ui-button--icon-only {
		--_ui-button-radius: var(--ui-control-radius, 9px);
	}
	.ui-button[data-appearance='tinted']:not(.ui-button--icon-only) {
		--_ui-button-base: light-dark(white, var(--_ui-button-surface));
		--_ui-button-fill: color-mix(in srgb, var(--_ui-button-color) 12%, var(--_ui-button-base));
		--_ui-button-fill-hover: color-mix(in srgb, var(--_ui-button-color) 20%, var(--_ui-button-base));
		--_ui-button-fill-active: color-mix(in srgb, var(--_ui-button-color) 26%, var(--_ui-button-base));
		--_ui-button-edge: color-mix(in srgb, var(--_ui-button-color) 20%, transparent);
		--_ui-button-edge-hover: color-mix(in srgb, var(--_ui-button-color) 30%, transparent);
	}
	.ui-button[data-appearance='tinted'][data-emphasized] {
		--_ui-button-fill: color-mix(
			in srgb,
			var(--_ui-button-color) 18%,
			light-dark(white, var(--_ui-button-surface))
		);
		--_ui-button-fill-hover: var(--_ui-button-fill-active);
		--_ui-button-edge: color-mix(in srgb, var(--_ui-button-color) 30%, transparent);
		--_ui-button-edge-hover: color-mix(in srgb, var(--_ui-button-color) 40%, transparent);
	}

	.ui-button[data-appearance='subtle'] {
		--_ui-button-color: var(--ui-button-accent, var(--_ui-button-accent, var(--ui-primary)));
		--_ui-button-radius: 8px;
		--_ui-button-fill: light-dark(transparent, var(--ui-surface-input, var(--_ui-button-surface)));
		--_ui-button-edge: light-dark(
			transparent,
			color-mix(in srgb, var(--ui-button-subtle-border, var(--_ui-button-border)) 82%, transparent)
		);
		--_ui-button-fill-hover: color-mix(in srgb, var(--_ui-button-color) 9%, var(--_ui-button-surface));
		--_ui-button-edge-hover: color-mix(in srgb, var(--_ui-button-color) 40%, var(--_ui-button-border));
		--_ui-button-fill-active: var(--_ui-button-fill);
	}

	.ui-button:is([data-appearance='link'], [data-appearance='segment']) {
		--_ui-button-height: var(--ui-button-height, 30px);
		--_ui-button-ink: var(--ui-muted);
		--_ui-button-ink-hover: var(--_ui-button-text);
		--_ui-button-fill: transparent;
		--_ui-button-fill-hover: transparent;
		--_ui-button-fill-active: var(--_ui-button-fill-hover);
		border: 0;
		font-weight: var(--ui-button-font-weight, 560);
		padding-inline: var(--ui-button-padding-inline, 15px);
	}
	.ui-button[data-appearance='link'] {
		--_ui-button-fill-hover: color-mix(in srgb, var(--_ui-button-text) 6%, transparent);
		gap: var(--ui-button-gap, 4px);
		padding-inline: var(--ui-button-padding-inline, 4px 10px);
	}
	.ui-button[data-appearance='segment'][aria-pressed='true'] {
		--_ui-button-fill: light-dark(
			color-mix(in srgb, var(--ui-primary) 13%, white),
			color-mix(in srgb, var(--ui-primary) 26%, var(--_ui-button-surface))
		);
		--_ui-button-fill-hover: var(--_ui-button-fill);
		--_ui-button-ink: var(--ui-primary);
		--_ui-button-ink-hover: var(--ui-primary);
		--_ui-button-shadow: 0 2px 6px -2px color-mix(in srgb, var(--ui-primary) 26%, transparent);
		--_ui-button-shadow-hover: var(--_ui-button-shadow);
		--_ui-button-shadow-active: var(--_ui-button-shadow);
		font-weight: var(--ui-button-font-weight, 660);
	}

	.ui-button[data-appearance='segment'][data-density='compact'] {
		--_ui-button-height: var(--ui-button-height, 28px);
		--_ui-button-radius: 6px;
		--_ui-button-shadow: none;
		padding-inline: var(--ui-button-padding-inline, 10px);
		min-inline-size: 0;
	}
	.ui-button[data-appearance='segment'][data-density='compact'][aria-pressed='true'] {
		--_ui-button-fill: color-mix(in srgb, var(--ui-primary) 14%, var(--_ui-button-surface));
		--_ui-button-ink: var(--_ui-button-text);
		--_ui-button-ink-hover: var(--_ui-button-text);
		font-weight: var(--ui-button-font-weight, 600);
	}

	.ui-button:not(:disabled):not([aria-disabled='true']):hover {
		background-color: var(--ui-button-hover-background, var(--ui-button-background, var(--_ui-button-fill-hover)));
		border-color: var(--ui-button-hover-border, var(--ui-button-border, var(--_ui-button-edge-hover)));
		color: var(--ui-button-hover-text, var(--ui-button-text, var(--_ui-button-ink-hover, var(--_ui-button-ink))));
		box-shadow: var(--ui-button-hover-shadow, var(--ui-button-shadow, var(--_ui-button-shadow-hover)));
	}

	.ui-button:not(:disabled):not([aria-disabled='true']):active {
		background-color: var(
			--ui-button-active-background,
			var(--ui-button-background, var(--_ui-button-fill-active))
		);
		border-color: var(
			--ui-button-active-border,
			var(--ui-button-hover-border, var(--ui-button-border, var(--_ui-button-edge-hover)))
		);
		color: var(
			--ui-button-active-text,
			var(--ui-button-hover-text, var(--ui-button-text, var(--_ui-button-ink-hover, var(--_ui-button-ink))))
		);
		box-shadow: var(--ui-button-active-shadow, var(--ui-button-shadow, var(--_ui-button-shadow-active)));
	}

	.ui-button:not(:disabled):focus-visible {
		outline: 2px solid var(--ui-button-focus-color, var(--ui-focus-color, var(--ui-primary, #7752b4)));
		outline-offset: 2px;
		box-shadow: var(--ui-button-focus-shadow, none);
	}

	.ui-button:disabled:not([aria-busy='true']),
	.ui-button[aria-disabled='true']:not([aria-busy='true']) {
		cursor: not-allowed;
		border-color: var(--ui-button-disabled-border, var(--_ui-button-disabled-border));
		background-color: var(--ui-button-disabled-background, var(--_ui-button-disabled-fill));
		background-image: none;
		color: var(--ui-button-disabled-text, var(--_ui-button-disabled-text));
		box-shadow: none;
		opacity: var(--ui-button-disabled-opacity, 1);
		-webkit-backdrop-filter: var(--ui-button-disabled-backdrop-filter, none);
		backdrop-filter: var(--ui-button-disabled-backdrop-filter, none);
	}

	.ui-button__content {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: inherit;
	}

	.ui-button[aria-busy='true'] {
		cursor: progress;
	}

	.ui-button__leading,
	.ui-button__leading-content {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		flex: none;
	}
	.ui-button__leading {
		position: relative;
	}

	.ui-button[data-loading-placement='content'] .ui-button__content,
	.ui-button[data-loading-placement='leading'] .ui-button__leading-content {
		/* opacity 保留布局及无障碍名称，所有插槽在加载期间仍保持挂载。 */
		opacity: 0;
	}

	.ui-button__loader {
		position: absolute;
		inset: 0;
		display: grid;
		place-items: center;
		pointer-events: none;
	}

	.ui-button__spinner {
		box-sizing: border-box;
		width: 14px;
		height: 14px;
		flex: none;
		border: 1.75px solid color-mix(in srgb, currentColor 18%, transparent);
		border-top-color: currentColor;
		border-right-color: color-mix(in srgb, currentColor 58%, transparent);
		border-radius: 50%;
		transform-origin: center;
	}

	@media (prefers-reduced-motion: no-preference) {
		html[data-ui-motion='full'] .ui-button__spinner,
		html[data-ui-motion='full']
			.ui-button[data-loading-animation='icon']:not(.ui-button--icon-only)
			.ui-button__leading,
		html[data-ui-motion='full'] .ui-button--icon-only[data-loading-animation='icon'] .ui-button__content {
			animation: ui-button-spin calc(820ms * var(--ui-motion-scale, 1)) linear infinite;
		}
	}

	@keyframes ui-button-spin {
		to {
			transform: rotate(360deg);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.ui-button {
			transition: none;
		}
	}

	@media (forced-colors: active) {
		.ui-button {
			border-color: ButtonText;
			background: ButtonFace;
			color: ButtonText;
			box-shadow: none;
		}

		.ui-button:disabled,
		.ui-button[aria-disabled='true'] {
			border-color: GrayText;
			color: GrayText;
		}

		.ui-button:not(:disabled):focus-visible {
			outline-color: Highlight;
			box-shadow: none;
		}
	}
</style>
