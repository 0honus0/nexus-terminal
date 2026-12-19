<script setup lang="ts">
	import { computed } from 'vue';
	import { Store } from '@lucide/vue';
	import { useI18n } from 'vue-i18n';
	import { DesktopTileCover, type DesktopTileProps } from '../../shell/desktop/desktop-api.js';

	const { size, count } = defineProps<DesktopTileProps & { count?: number; loading: boolean }>();
	const { t, n } = useI18n({ useScope: 'global' });
	const amount = computed(() => (count === undefined ? '—' : n(count)));
	const visibleDots = computed(() => Math.min(count ?? 0, 4));
	const dotColors = ['#50a289', '#4b84d8', '#c48b3b', '#8a68cc'] as const;
</script>

<template>
	<DesktopTileCover
		class="marketplace-tile"
		:data-portrait="size.rows > size.columns || undefined"
		:size="size"
		:label="t('marketplace.title')"
		:short-label="t('marketplace.tile.shortTitle')"
		:icon="Store"
		:art="Store"
		:aria-busy="loading"
		color="var(--_marketplace-tile-accent)"
		@open="open"
	>
		<template #summary>
			<span class="marketplace-tile__summary">
				<span class="marketplace-tile__stat">
					<strong :style="{ '--count-characters': amount.length }">{{ amount }}</strong>
					<span class="marketplace-tile__label">{{ t('marketplace.tile.installed') }}</span>
					<span class="marketplace-tile__short-label">{{ t('marketplace.installed') }}</span>
				</span>
				<span v-if="visibleDots > 0" class="marketplace-tile__dots" aria-hidden="true">
					<i v-for="index in visibleDots" :key="index" :style="{ background: dotColors[index - 1] }" />
					<b v-if="(count ?? 0) > 4">+{{ n((count ?? 0) - 4) }}</b>
				</span>
			</span>
		</template>
	</DesktopTileCover>
</template>

<style scoped>
	.marketplace-tile {
		--_marketplace-tile-accent: light-dark(#a14e75, #c0749a);
		--desktop-cover-text: var(--ui-marketplace-tile-text, light-dark(#5b394d, #f5e7f8));
		--desktop-cover-muted: var(--ui-marketplace-tile-muted, light-dark(#7d586e, #cbaecc));
		--desktop-cover-art: var(--ui-marketplace-tile-art, light-dark(#b77699, #d791be));
		--desktop-cover-edge: var(
			--ui-marketplace-tile-edge,
			light-dark(rgba(182, 128, 156, 0.36), rgba(214, 152, 202, 0.26))
		);
		--desktop-cover-background: var(
			--ui-marketplace-tile-background,
			linear-gradient(150deg, light-dark(#faedf3, #3a2a40), light-dark(#f0d8e4, #4b3352))
		);
	}
	.marketplace-tile :deep([data-desktop-part='cover-summary']) {
		padding: 0;
		border: 0;
		border-radius: 0;
		background: transparent;
	}
	.marketplace-tile[data-portrait] :deep([data-desktop-part='cover-art']) {
		inset-block-start: 48%;
		inset-inline: auto -6px;
		width: min(74cqi, 32cqb, 108px);
		margin-inline: 0;
	}
	.marketplace-tile__summary {
		display: grid;
		gap: clamp(5px, 4cqb, 10px);
		min-width: 0;
	}
	.marketplace-tile__stat {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 3px 8px;
		min-width: 0;
		color: var(--desktop-cover-muted);
		font-size: clamp(10px, 6cqi, 13px);
		line-height: 1.2;
	}
	.marketplace-tile__stat strong {
		min-width: 0;
		color: var(--desktop-cover-text);
		font-family: var(--ui-font-numeral);
		font-size: clamp(16px, min(28cqmin, calc(140cqi / max(2, var(--count-characters)))), 46px);
		font-weight: 800;
		line-height: 1;
		font-variant-numeric: tabular-nums;
		overflow-wrap: anywhere;
	}
	.marketplace-tile__dots {
		display: flex;
		align-items: center;
	}
	.marketplace-tile__dots i,
	.marketplace-tile__dots b {
		display: grid;
		place-items: center;
		width: clamp(14px, 12cqmin, 20px);
		height: clamp(14px, 12cqmin, 20px);
		border-radius: clamp(5px, 4cqmin, 7px);
		box-shadow:
			0 0 0 2px color-mix(in srgb, var(--ui-surface) 78%, transparent),
			inset 0 1px 0 rgba(255, 255, 255, 0.45);
	}
	.marketplace-tile__dots b {
		width: auto;
		min-width: clamp(16px, 13cqmin, 22px);
		padding-inline: 5px;
		background: color-mix(in srgb, var(--desktop-cover-art) 28%, var(--ui-tile-chip-bg));
		color: var(--desktop-cover-text);
		font-family: var(--ui-font-numeral);
		font-size: 10px;
		font-weight: 800;
	}
	.marketplace-tile__dots :is(i, b) + :is(i, b) {
		margin-inline-start: -5px;
	}
	.marketplace-tile__short-label {
		display: none;
	}
	@container (max-height: 120px) {
		.marketplace-tile__dots {
			display: none;
		}
	}
	@container (max-width: 109px) {
		.marketplace-tile__stat {
			flex-direction: column;
			align-items: flex-start;
		}
		.marketplace-tile__label {
			display: none;
		}
		.marketplace-tile__short-label {
			display: inline;
		}
	}
	@container (max-width: 109px) and (min-height: 65px) {
		.marketplace-tile[data-summary] :deep([data-desktop-part='cover-identity']) {
			flex-direction: row;
			flex-wrap: wrap;
			justify-content: flex-start;
			align-items: center;
			text-align: start;
		}
		.marketplace-tile[data-summary] :deep([data-desktop-part='cover-summary']) {
			align-items: flex-start;
			text-align: start;
		}
	}
</style>
