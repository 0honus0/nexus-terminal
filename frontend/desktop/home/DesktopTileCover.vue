<script setup lang="ts">
	import { Package } from '@lucide/vue';
	import { computed, type Component } from 'vue';
	import { UiActionCard } from '../../ui/components/ui-components-api.js';
	import type { DesktopTileProps } from './desktop-manager.js';

	// 本体磁贴通过 data-desktop-part 定位封面部件，summary 插槽可用 cover-field 标记标题和值。
	const { size, icon = Package } = defineProps<{
		size: DesktopTileProps['size'];
		label: string;
		shortLabel?: string;
		icon?: Component;
		art?: Component;
		color?: string;
	}>();
	const emit = defineEmits<{ open: [event: MouseEvent] }>();
	const single = computed(() => size.columns === 1 && size.rows === 1);
</script>

<template>
	<UiActionCard
		class="desktop-cover"
		:data-summary="(!single && !!$slots.summary) || undefined"
		:data-single="single || undefined"
		:style="color ? { '--app-accent': color } : undefined"
		:label="label"
		@click="emit('open', $event)"
	>
		<span class="desktop-cover__layout" data-desktop-part="cover-layout">
			<span class="desktop-cover__identity" data-desktop-part="cover-identity">
				<span class="application-tile__icon" data-desktop-part="cover-icon" aria-hidden="true">
					<component :is="icon" :stroke-width="1.65" />
				</span>
				<span class="desktop-cover__title" data-desktop-part="cover-title">
					<span :class="{ 'desktop-cover__full-title': shortLabel }">{{ label }}</span>
					<span v-if="shortLabel" class="desktop-cover__short-title">{{ shortLabel }}</span>
				</span>
			</span>
			<span v-if="!single && art" class="desktop-cover__art" data-desktop-part="cover-art" aria-hidden="true">
				<component :is="art" :stroke-width="1.15" />
			</span>
			<span v-if="!single && $slots.summary" class="desktop-cover__summary" data-desktop-part="cover-summary"
				><slot name="summary"
			/></span>
		</span>
	</UiActionCard>
</template>

<style scoped>
	.desktop-cover {
		--_accent: var(--app-accent, var(--ui-primary));
		--desktop-cover-padding: clamp(8px, 7.5cqmin, 20px);
		--_ink: var(--desktop-cover-text, var(--ui-text));
		--_muted: var(--desktop-cover-muted, var(--ui-muted));
		--_art: var(--desktop-cover-art, var(--_accent));
		--_edge: var(--desktop-cover-edge, color-mix(in srgb, var(--_ink) 15%, transparent));
		color: var(--_ink);
		background: var(
			--desktop-cover-background,
			linear-gradient(
				150deg,
				color-mix(in srgb, var(--_accent) 10%, var(--ui-surface)),
				color-mix(in srgb, var(--_accent) 18%, var(--ui-surface))
			)
		);
		box-shadow:
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.72)),
			inset 0 0 0 1px var(--_edge);
	}
	.desktop-cover:not([data-single])::before {
		content: '';
		position: absolute;
		inset: 0;
		z-index: 0;
		border-radius: inherit;
		background: var(--ui-tile-bloom, none);
		pointer-events: none;
	}
	:where([data-ui-desktop-style='glass']) .desktop-cover:not([data-single]) {
		backdrop-filter: blur(14px) saturate(155%);
		-webkit-backdrop-filter: blur(14px) saturate(155%);
	}
	.desktop-cover__layout {
		position: relative;
		isolation: isolate;
		display: flex;
		flex-direction: column;
		justify-content: space-between;
		gap: clamp(5px, 5cqb, 12px);
		width: 100%;
		height: 100%;
		padding: var(--desktop-cover-padding);
	}
	.desktop-cover__identity {
		z-index: 1;
		display: flex;
		align-items: center;
		gap: clamp(5px, 6cqmin, 11px);
		min-width: 0;
	}
	.application-tile__icon {
		display: grid;
		flex: none;
		place-items: center;
		width: clamp(22px, 24cqmin, 40px);
		aspect-ratio: 1;
		border: 0;
		border-radius: clamp(7px, 9.5cqmin, 12px);
		background: color-mix(in srgb, var(--_accent) 12%, var(--ui-tile-icon-bg, rgba(255, 255, 255, 0.48)));
		box-shadow:
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.72)),
			inset 0 0 0 1px color-mix(in srgb, var(--_edge) 85%, transparent);
		color: var(--_ink);
		transition: transform var(--ui-motion-duration) cubic-bezier(0.22, 1, 0.36, 1);
	}
	.application-tile__icon > svg {
		width: 60%;
		height: 60%;
	}
	.desktop-cover__title {
		display: -webkit-box;
		min-width: 0;
		max-width: 100%;
		overflow: hidden;
		font-size: clamp(11px, 8cqi, 15.5px);
		font-weight: 600;
		letter-spacing: -0.01em;
		line-height: 1.3;
		text-overflow: ellipsis;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
	}
	.desktop-cover__short-title {
		display: none;
	}
	.desktop-cover__art {
		position: absolute;
		inset-block-start: 50%;
		inset-inline-end: max(4px, calc(var(--desktop-cover-padding) * 0.65));
		display: grid;
		place-items: center;
		width: min(44cqi, 52cqb, 132px);
		aspect-ratio: 1;
		border: 0;
		border-radius: 0;
		background: transparent;
		color: var(--_art);
		opacity: 0.17;
		pointer-events: none;
		transform: translateY(-50%) rotate(-9deg);
	}
	.desktop-cover__art > svg {
		width: var(--desktop-cover-art-size, 82%);
		height: var(--desktop-cover-art-size, 82%);
	}
	.desktop-cover__summary {
		z-index: 1;
		display: flex;
		flex-wrap: wrap;
		align-items: flex-end;
		gap: clamp(7px, 6cqi, 24px);
		min-width: 0;
	}
	.desktop-cover__summary :deep([data-desktop-part='cover-field']) {
		display: grid;
		gap: 3px;
		min-width: 0;
		font-size: clamp(10px, 6cqi, 12px);
		line-height: 1.2;
		overflow-wrap: anywhere;
	}
	.desktop-cover__summary :deep([data-desktop-part='cover-field'] > span) {
		color: var(--_muted);
	}
	.desktop-cover__summary :deep([data-desktop-part='cover-field'] > strong) {
		font-size: clamp(13px, 7cqi, 21px);
		font-weight: 630;
	}
	.desktop-cover:not([data-summary]) .desktop-cover__layout {
		justify-content: center;
	}
	.desktop-cover:not([data-summary]):focus-visible {
		--ui-action-card-radius: 19px;
	}
	.desktop-cover:not([data-summary]) .desktop-cover__identity {
		flex-direction: column;
		text-align: center;
	}
	.desktop-cover:not([data-summary]) .application-tile__icon {
		width: clamp(24px, 47cqmin, 90px);
		border-radius: clamp(7px, 13cqmin, 21px);
		background: linear-gradient(150deg, color-mix(in srgb, var(--_accent) 66%, var(--ui-surface)), var(--_accent));
		color: #fff;
		box-shadow: inset 0 1px 1px #ffffff50;
	}
	.desktop-cover:not([data-summary]) .desktop-cover__art {
		display: none;
	}
	.desktop-cover[data-single] {
		--desktop-cover-padding: 2px 2px 0;
		color: var(--ui-text);
		background: transparent;
		box-shadow: none;
		overflow: visible;
	}
	.desktop-cover[data-single] .desktop-cover__layout {
		align-items: center;
		justify-content: center;
		gap: 0;
	}
	.desktop-cover[data-single] .desktop-cover__identity {
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: clamp(5px, 6.5cqb, 7px);
		width: 100%;
		min-height: 0;
		text-align: center;
	}
	.desktop-cover[data-single] .application-tile__icon {
		flex-shrink: 1;
		width: auto;
		height: clamp(44px, min(72cqi, 66cqb), 60px);
		min-height: 0;
		border: 0;
		border-radius: 26%;
		background:
			radial-gradient(ellipse 85% 60% at 24% 8%, rgba(255, 255, 255, 0.34), transparent 62%),
			linear-gradient(
				152deg,
				light-dark(color-mix(in srgb, var(--_accent) 72%, #fff), color-mix(in srgb, var(--_accent) 84%, #fff)),
				light-dark(var(--_accent), color-mix(in srgb, var(--_accent) 74%, #000))
			);
		color: #fff;
		box-shadow:
			inset 0 1.5px 1px rgba(255, 255, 255, 0.46),
			inset 0 -1.5px 2px rgba(0, 0, 0, 0.14),
			0 10px 22px -6px color-mix(in srgb, var(--_accent) 44%, transparent),
			0 2px 6px -1px color-mix(in srgb, var(--_accent) 20%, transparent);
	}
	@media (hover: hover) {
		.desktop-cover[data-single]:hover .application-tile__icon {
			transform: translate3d(0, -2px, 0) scale3d(1.04, 1.04, 1);
		}
	}
	.desktop-cover[data-single]:active .application-tile__icon {
		transform: scale3d(0.95, 0.95, 1);
	}
	.desktop-cover[data-single] .application-tile__icon > svg {
		width: 52%;
		height: 52%;
	}
	.desktop-cover[data-single] .desktop-cover__title {
		flex: none;
		color: var(--ui-text);
		font-size: clamp(11px, 13cqi, 12.5px);
		font-weight: 530;
		line-height: 1.3;
		overflow-wrap: anywhere;
	}
	@container (max-width: 190px) {
		.desktop-cover__full-title {
			display: none;
		}
		.desktop-cover__short-title {
			display: inline;
		}
	}
	@container (max-width: 109px) {
		.desktop-cover {
			--desktop-cover-padding: clamp(6px, 9cqi, 10px);
		}
		.desktop-cover__identity {
			flex-direction: column;
			align-items: start;
		}
		.desktop-cover:not([data-summary]) .desktop-cover__identity {
			align-items: center;
		}
		.desktop-cover__title {
			font-size: clamp(10px, 13cqi, 13px);
		}
		.desktop-cover__summary {
			flex-direction: column;
			align-items: flex-start;
			gap: clamp(7px, 6cqb, 14px);
		}
	}
	@container (max-width: 109px) and (max-height: 155px) {
		.desktop-cover__art {
			display: none;
		}
	}
	@container (max-width: 109px) and (min-height: 156px) {
		.desktop-cover__layout {
			padding-block: clamp(9px, 6cqb, 18px);
		}
		.desktop-cover__identity,
		.desktop-cover__summary {
			align-items: center;
			text-align: center;
		}
		.desktop-cover__art {
			inset-inline: 0;
			width: min(73cqi, 73px);
			margin-inline: auto;
		}
		.desktop-cover__summary {
			padding-block-start: clamp(6px, 4cqb, 12px);
			border-block-start: 1px solid var(--_edge);
		}
	}
	@container (min-width: 110px) and (min-height: 156px) {
		.desktop-cover__art {
			inset-inline: 0;
			width: min(49cqi, 43cqb, 140px);
			margin-inline: auto;
		}
	}
	@container (min-width: 160px) and (min-height: 156px) {
		.desktop-cover__summary {
			padding: clamp(7px, 5cqi, 12px);
			border: 1px solid var(--_edge);
			border-radius: 10px;
			background: color-mix(in srgb, var(--_ink) 5%, transparent);
		}
		.desktop-cover__summary:has(> :nth-child(2)) {
			display: grid;
			grid-template-columns: repeat(2, minmax(0, 1fr));
			align-items: center;
			gap: 8px;
		}
		.desktop-cover__summary > :deep(:nth-child(2)) {
			padding-inline-start: 8px;
			border-inline-start: 1px solid var(--_edge);
		}
	}
	@container (min-width: 160px) and (max-width: 210px) and (min-height: 156px) {
		.desktop-cover__summary {
			padding-inline: 7px;
		}
		.desktop-cover__summary:has(> :nth-child(2)) {
			gap: 6px;
		}
		.desktop-cover__summary > :deep(:nth-child(2)) {
			padding-inline-start: 6px;
		}
		.desktop-cover__summary :deep([data-desktop-part='cover-field'] > strong) {
			font-size: clamp(12px, 7cqi, 14px);
		}
	}
	@container (max-width: 70px) {
		.desktop-cover {
			--desktop-cover-padding: 4px;
		}
		.desktop-cover__title {
			letter-spacing: -0.02em;
		}
		.desktop-cover__summary :deep([data-desktop-part='cover-field'] > strong) {
			font-size: clamp(10px, 20cqi, 13px);
		}
	}
	@container (min-width: 110px) and (max-height: 130px) {
		.desktop-cover {
			--desktop-cover-padding: clamp(7px, 10cqb, 13px);
		}
		.desktop-cover__art {
			width: min(29cqi, 62cqb, 88px);
		}
		.desktop-cover:not([data-summary]):not([data-single]) .desktop-cover__identity {
			flex-direction: row;
			justify-content: center;
			text-align: start;
		}
		.desktop-cover:not([data-summary]):not([data-single]) .application-tile__icon {
			width: clamp(22px, min(34cqi, 44cqb), 52px);
		}
	}
	@container (max-height: 70px) {
		.desktop-cover:not([data-summary]):not([data-single]) .application-tile__icon {
			width: clamp(16px, 40cqb, 28px);
			border-radius: 7px;
		}
		.desktop-cover[data-single] .application-tile__icon {
			height: clamp(28px, 56cqb, 42px);
			border-radius: 23%;
		}
		.desktop-cover[data-single] .desktop-cover__identity {
			gap: 2px;
		}
		.desktop-cover__layout {
			gap: 3px;
		}
	}
	@container (max-height: 64px) {
		.desktop-cover {
			--desktop-cover-padding: 4px;
		}
		.desktop-cover__layout {
			justify-content: center;
		}
		.desktop-cover__summary,
		.desktop-cover__art {
			display: none;
		}
		.desktop-cover:not([data-single]) .desktop-cover__title {
			-webkit-line-clamp: 1;
		}
		.desktop-cover[data-summary] .desktop-cover__identity {
			align-items: center;
			justify-content: center;
		}
	}
</style>
