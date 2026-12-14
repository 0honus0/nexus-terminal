<script setup lang="ts">
	import { Logs } from '@lucide/vue';
	import { computed } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { DesktopTileCover, type DesktopTileProps } from '../../shell/desktop/desktop-api.js';
	import type { LogHistoryApi } from '../../platform/log/log-api.js';

	const { size, history } = defineProps<DesktopTileProps & { history: LogHistoryApi }>();
	const { t, n } = useI18n({ useScope: 'global' });
	const counts = computed(() => {
		const entries = history.entries.value;
		let warn = 0;
		let error = 0;
		for (const { level } of entries) {
			if (level === 'warn') warn++;
			else if (level === 'error' || level === 'fatal') error++;
		}
		return { total: entries.length, warn, error };
	});
</script>

<template>
	<DesktopTileCover
		class="log-tile"
		:data-single-column="size.columns === 1 || undefined"
		:data-portrait="size.rows > size.columns || undefined"
		:data-size="`${size.columns}x${size.rows}`"
		:size="size"
		:label="t('logViewer.title')"
		:icon="Logs"
		:art="Logs"
		color="var(--_log-tile-accent)"
		@open="open"
	>
		<template #summary>
			<span class="log-tile__summary">
				<span class="log-tile__total">
					<strong>{{ n(counts.total) }}</strong>
					<span class="log-tile__label">{{ t('logViewer.tile.total') }}</span>
				</span>
				<span class="log-tile__levels">
					<span class="log-tile__metric" data-level="warn">
						<span class="log-tile__label">{{ t('logViewer.tile.warn') }}</span>
						<strong>{{ n(counts.warn) }}</strong>
					</span>
					<span class="log-tile__metric" data-level="error">
						<span class="log-tile__label">{{ t('logViewer.levels.error') }}</span>
						<strong>{{ n(counts.error) }}</strong>
					</span>
				</span>
			</span>
		</template>
	</DesktopTileCover>
</template>

<style scoped>
	.log-tile {
		--_log-tile-accent: light-dark(#387586, #5c96a8);
		--desktop-cover-text: var(--ui-log-tile-text, light-dark(#27414a, #dcecf1));
		--desktop-cover-muted: var(--ui-log-tile-muted, light-dark(#486670, #a2bac2));
		--desktop-cover-art: var(--ui-log-tile-art, light-dark(#7298a4, #7ea4b1));
		--desktop-cover-background: var(--ui-log-tile-background, light-dark(#dfecf0, #233036));
	}
	.log-tile :deep([data-desktop-part='cover-art']) {
		inset-block-start: 36%;
		inset-inline: auto var(--desktop-cover-padding);
		width: min(34cqi, 43cqb, 118px);
		margin-inline: 0;
		border: 0;
		background: transparent;
		opacity: 0.28;
		--desktop-cover-art-size: 100%;
	}
	.log-tile[data-portrait] :deep([data-desktop-part='cover-art']) {
		inset-block-start: 35%;
		inset-inline-end: 3cqi;
		width: min(60cqi, 29cqb, 130px);
		opacity: 0.24;
	}
	.log-tile[data-size='1x2'] :deep([data-desktop-part='cover-art']) {
		inset-block-start: 41%;
		inset-inline: 3cqi auto;
		opacity: 0.17;
	}
	.log-tile[data-summary] :deep([data-desktop-part='cover-layout']) {
		padding: clamp(4px, 6cqmin, 16px);
		gap: clamp(3px, 4cqb, 10px);
	}
	.log-tile[data-summary] :deep([data-desktop-part='cover-identity']) {
		flex-direction: row;
		align-items: center;
		justify-content: start;
		gap: clamp(3px, 5cqmin, 9px);
	}
	.log-tile[data-summary] :deep([data-desktop-part='cover-icon']) {
		width: clamp(14px, 24cqmin, 42px);
	}
	.log-tile[data-summary] :deep([data-desktop-part='cover-summary']) {
		display: flex;
		flex: 1;
		flex-flow: row nowrap;
		align-items: center;
		min-block-size: 0;
		padding: 0;
		border: 0;
		background: transparent;
	}
	.log-tile__summary {
		--log-total-size: clamp(17px, min(calc((88cqi - 30px) / 1.9), 23cqb), 40px);
		--log-level-size: clamp(12px, min(18cqi, 15cqb), 20px);
		--log-metric-gap: clamp(6px, 8cqi, 12px);
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		align-items: center;
		justify-items: center;
		row-gap: clamp(6px, 5cqb, 14px);
		inline-size: min(100%, 420px);
		margin-inline: auto;
	}
	.log-tile__total,
	.log-tile__metric {
		display: flex;
		align-items: baseline;
		white-space: nowrap;
	}
	.log-tile__total {
		gap: clamp(4px, 5cqi, 8px);
	}
	.log-tile__summary strong {
		font-variant-numeric: tabular-nums;
		line-height: 1.08;
	}
	.log-tile__total strong {
		font-size: var(--log-total-size);
		font-weight: 640;
		letter-spacing: -0.02em;
	}
	.log-tile__label {
		color: var(--desktop-cover-muted);
		font-size: clamp(10px, 4.8cqi, 12px);
		line-height: 1.15;
	}
	.log-tile__levels {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		row-gap: clamp(2px, 2.8cqb, 7px);
		inline-size: max-content;
		max-inline-size: 100%;
	}
	.log-tile__metric {
		justify-content: space-between;
		gap: var(--log-metric-gap);
	}
	.log-tile__metric .log-tile__label {
		color: light-dark(#111, var(--ui-text));
	}
	.log-tile__metric strong {
		min-inline-size: 3ch;
		color: var(--ui-warning);
		font-size: var(--log-level-size);
		font-weight: 620;
		text-align: end;
	}
	.log-tile__metric[data-level='error'] strong {
		color: var(--ui-danger);
	}
	@container (width < 72px) {
		.log-tile__summary {
			--log-total-size: clamp(15px, min(46cqi, 20cqb), 28px);
			--log-metric-gap: 3px;
		}
		.log-tile__total {
			flex-direction: column;
			align-items: center;
			gap: 1px;
		}
	}
	@container (width < 56px) {
		.log-tile[data-summary] :deep([data-desktop-part='cover-layout']) {
			padding-block: 3px;
			gap: 2px;
		}
		.log-tile[data-summary] :deep([data-desktop-part='cover-identity']) {
			flex-direction: column;
			gap: 1px;
		}
		.log-tile__summary {
			--log-total-size: clamp(14px, min(42cqi, 17cqb), 21px);
			row-gap: 2px;
		}
		.log-tile__total {
			gap: 0;
		}
		.log-tile__levels {
			row-gap: 2px;
		}
		.log-tile__metric {
			flex-direction: column-reverse;
			align-items: center;
			gap: 0;
		}
		.log-tile__metric strong {
			min-inline-size: 0;
		}
	}
	@container (width >= 90px) {
		.log-tile:not([data-single-column]) .log-tile__summary {
			--log-total-size: clamp(16px, min(calc((46cqi - 30px) / 1.9), 32cqb), 44px);
			--log-level-size: clamp(11px, min(9cqi, 18cqb), 21px);
			--log-metric-gap: clamp(4px, 4cqi, 12px);
			grid-template-columns: minmax(0, 1.16fr) minmax(0, 1fr);
			column-gap: clamp(4px, 3cqi, 12px);
		}
	}
	@container (90px <= width < 124px) or ((145px <= width < 194px) and (height <= 54px)) {
		.log-tile:not([data-single-column]) .log-tile__summary {
			--log-total-size: clamp(12px, min(calc((82cqi - 46px) / 1.9), 30cqb), 24px);
			--log-metric-gap: 3px;
			grid-template-columns: minmax(0, 0.85fr) minmax(46px, 1.15fr);
			column-gap: 4px;
		}
		.log-tile:not([data-single-column]) .log-tile__total {
			flex-direction: column;
			align-items: center;
			gap: 1px;
		}
	}
	@container (height <= 67px) {
		.log-tile[data-summary] :deep([data-desktop-part='cover-layout']) {
			padding: 3px 4px;
			gap: 2px;
		}
		.log-tile[data-summary] :deep([data-desktop-part='cover-title']) {
			font-size: 10px;
		}
		.log-tile__label {
			font-size: 10px;
		}
	}
	@container (height <= 54px) and (width < 145px) {
		.log-tile[data-summary] :deep([data-desktop-part='cover-icon']) {
			width: 12px;
		}
		.log-tile[data-summary] .log-tile__total {
			row-gap: 0;
		}
	}
	@container (height <= 54px) and (width >= 145px) {
		.log-tile[data-summary] :deep([data-desktop-part='cover-layout']) {
			flex-direction: row;
			align-items: center;
			gap: 6px;
		}
		.log-tile[data-summary] :deep([data-desktop-part='cover-identity']) {
			flex: none;
		}
	}
	@container (height >= 124px) {
		.log-tile[data-size='1x2'] .log-tile__summary {
			row-gap: clamp(8px, min(10cqb, 26cqi), 26px);
		}
	}
	@container (width >= 72px) and (height >= 140px) {
		.log-tile[data-size='1x2'] .log-tile__summary {
			--log-total-size: clamp(17px, min(calc((88cqi - 26px) / 1.9), 25cqb), 44px);
			grid-template-rows: minmax(42px, max-content) auto;
		}
	}
</style>
