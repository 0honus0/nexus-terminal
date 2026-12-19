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
		--_backup-tile-accent: light-dark(#8f6848, #ae825f);
		--desktop-cover-text: var(--ui-backup-tile-text, light-dark(#4a3829, #f4e9df));
		--desktop-cover-muted: var(--ui-backup-tile-muted, light-dark(#755e4a, #c9b4a3));
		--desktop-cover-art: var(--ui-backup-tile-art, light-dark(#a98466, #cfa584));
		--desktop-cover-edge: var(
			--ui-backup-tile-edge,
			light-dark(rgba(176, 144, 114, 0.36), rgba(206, 168, 138, 0.25))
		);
		--desktop-cover-background: var(
			--ui-backup-tile-background,
			linear-gradient(150deg, light-dark(#f8f1e9, #362c25), light-dark(#ecdfd2, #463930))
		);
	}
	.backup-tile :deep([data-desktop-part='cover-summary']) {
		gap: clamp(5px, 3.2cqmin, 8px);
		padding: 0;
		border: 0;
		background: transparent;
	}
	.backup-tile :deep([data-desktop-part='cover-summary'] .backup-tile__action + .backup-tile__action) {
		padding-inline-start: clamp(7px, 4.5cqmin, 11px);
		border-inline-start: 0;
	}
	.backup-tile[data-portrait] :deep([data-desktop-part='cover-art']) {
		inset-block-start: 48%;
		inset-inline: auto -6px;
		inline-size: min(64cqi, 31cqb, 122px);
		margin-inline: 0;
	}
	.backup-tile__action {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		min-inline-size: 0;
		max-inline-size: 100%;
		padding: clamp(3px, 2.6cqmin, 5px) clamp(7px, 4.5cqmin, 11px);
		border-radius: 999px;
		background: var(--ui-tile-chip-bg, color-mix(in srgb, var(--desktop-cover-text) 8%, transparent));
		box-shadow:
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.72)),
			inset 0 0 0 1px color-mix(in srgb, var(--desktop-cover-edge) 70%, transparent);
		color: var(--desktop-cover-text);
		font-size: clamp(10px, 5.4cqi, 12px);
		font-weight: 540;
		line-height: 1.25;
		overflow-wrap: anywhere;
	}
	.backup-tile__action > svg {
		flex: none;
		width: 1em;
		height: 1em;
		color: var(--desktop-cover-art);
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
