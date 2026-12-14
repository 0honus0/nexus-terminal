<script setup lang="ts">
	import { computed } from 'vue';
	import { Store } from '@lucide/vue';
	import { useI18n } from 'vue-i18n';
	import { DesktopTileCover, type DesktopTileProps } from '../../shell/desktop/desktop-api.js';

	const { size, count } = defineProps<DesktopTileProps & { count?: number; loading: boolean }>();
	const { t, n } = useI18n({ useScope: 'global' });
	const amount = computed(() => (count === undefined ? '—' : n(count)));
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
			<span class="marketplace-tile__stat">
				<strong :style="{ '--count-characters': amount.length }">{{ amount }}</strong>
				<span class="marketplace-tile__label">{{ t('marketplace.tile.installed') }}</span>
				<span class="marketplace-tile__short-label">{{ t('marketplace.installed') }}</span>
			</span>
		</template>
	</DesktopTileCover>
</template>

<style scoped>
	.marketplace-tile {
		--_marketplace-tile-accent: light-dark(#a14e75, #b0678a);
		--desktop-cover-text: var(--ui-marketplace-tile-text, light-dark(#634658, #e6dcee));
		--desktop-cover-muted: var(--ui-marketplace-tile-muted, light-dark(#77566a, #b8a9c3));
		--desktop-cover-art: var(--ui-marketplace-tile-art, light-dark(#a97a94, #b291c8));
		--desktop-cover-background: var(--ui-marketplace-tile-background, light-dark(#f0dfe6, #352b3e));
	}
	.marketplace-tile :deep([data-desktop-part='cover-summary']) {
		padding: 0;
		border: 0;
		border-radius: 0;
		background: transparent;
	}
	.marketplace-tile[data-portrait] :deep([data-desktop-part='cover-art']) {
		inset-block-start: 55%;
		inset-inline: auto max(2px, 4cqi);
		width: min(68cqi, 28cqb, 110px);
		margin-inline: 0;
		border: 0;
		background: transparent;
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
		font-size: clamp(14px, min(26cqmin, calc(140cqi / max(2, var(--count-characters)))), 46px);
		font-weight: 640;
		line-height: 1.12;
		font-variant-numeric: tabular-nums;
		overflow-wrap: anywhere;
	}
	.marketplace-tile__short-label {
		display: none;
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
