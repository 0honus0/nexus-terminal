<script setup lang="ts">
	import { Archive, ArrowDownToLine, RotateCcw } from '@lucide/vue';
	import { useI18n } from 'vue-i18n';
	import { DesktopTileCover, type DesktopTileProps } from '../../shell/desktop/desktop-api.js';

	defineProps<DesktopTileProps>();
	const { t } = useI18n({ useScope: 'global' });
</script>

<template>
	<DesktopTileCover
		class="backup-tile"
		:data-portrait="size.rows > size.columns || undefined"
		:size="size"
		:label="t('backup.title')"
		:short-label="t('backup.tile.save')"
		:icon="Archive"
		:art="Archive"
		color="var(--_backup-tile-accent)"
		@open="open"
	>
		<template #summary>
			<span class="backup-tile__action">
				<ArrowDownToLine aria-hidden="true" />{{ t('backup.tile.export') }}
			</span>
			<span class="backup-tile__action"> <RotateCcw aria-hidden="true" />{{ t('backup.tile.restore') }} </span>
		</template>
	</DesktopTileCover>
</template>

<style scoped>
	.backup-tile {
		--_backup-tile-accent: light-dark(#8f6848, #9e7759);
		--desktop-cover-text: var(--ui-backup-tile-text, light-dark(#4c3b2c, #f0e6dc));
		--desktop-cover-muted: var(--ui-backup-tile-muted, light-dark(#6e5846, #c4b1a0));
		--desktop-cover-art: var(--ui-backup-tile-art, light-dark(#a88b73, #b4977f));
		--desktop-cover-background: var(--ui-backup-tile-background, light-dark(#f0e7dd, #332b24));
	}
	.backup-tile :deep([data-desktop-part='cover-summary']) {
		padding: 0;
		border: 0;
		background: transparent;
	}
	.backup-tile :deep([data-desktop-part='cover-summary'] .backup-tile__action + .backup-tile__action) {
		padding-inline-start: 0;
		border-inline-start: 0;
	}
	.backup-tile[data-portrait] :deep([data-desktop-part='cover-art']) {
		inset-block-start: 53%;
		inset-inline: auto max(3px, 5cqi);
		inline-size: min(56cqi, 31cqb, 126px);
		margin-inline: 0;
		border: 0;
		background: transparent;
		opacity: 0.3;
	}
	.backup-tile__action {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		min-inline-size: 0;
		max-inline-size: 100%;
		color: var(--desktop-cover-muted);
		font-size: clamp(10px, 6cqi, 14px);
		font-weight: 590;
		line-height: 1.2;
		overflow-wrap: anywhere;
	}
	.backup-tile__action > svg {
		flex: none;
		width: 1em;
		height: 1em;
	}
	@container (width <= 109px) and (height >= 65px) {
		.backup-tile[data-summary] :deep([data-desktop-part='cover-identity']),
		.backup-tile[data-summary] :deep([data-desktop-part='cover-summary']) {
			align-items: start;
			justify-content: start;
			text-align: start;
		}
	}
	@container (71px <= width <= 109px) and (height >= 65px) {
		.backup-tile[data-summary] :deep([data-desktop-part='cover-identity']) {
			flex-direction: row;
			align-items: center;
		}
	}
	@container (max-width: 109px) or ((max-width: 219px) and (min-height: 156px)) {
		.backup-tile__action > svg {
			display: none;
		}
	}
</style>
