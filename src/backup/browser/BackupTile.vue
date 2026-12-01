<script setup lang="ts">
	import { Archive, ArrowDownToLine, RotateCcw } from '@lucide/vue';
	import { useI18n } from 'vue-i18n';
	import { DesktopTileCover, type DesktopTileProps } from '../../desktop/browser/desktop-api.js';

	defineProps<DesktopTileProps>();
	const { t } = useI18n({ useScope: 'global' });
</script>

<template>
	<DesktopTileCover
		class="backup-tile"
		:size="size"
		:label="t('backup.title')"
		:short-label="t('backup.tile.save')"
		:icon="Archive"
		:art="Archive"
		color="var(--ui-app-steel)"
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
		--desktop-cover-text: var(--ui-backup-tile-text, light-dark(#354f76, #e1eafa));
		--desktop-cover-muted: var(--ui-backup-tile-text, light-dark(#48607f, #b8cbe3));
		--desktop-cover-art: var(--ui-backup-tile-art, light-dark(#6487b3, #88a6ce));
		--desktop-cover-background: var(--ui-backup-tile-background, light-dark(#e2ebf8, #253449));
	}
	.backup-tile__action {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		color: var(--desktop-cover-muted);
		font-size: clamp(10px, 6cqi, 14px);
		font-weight: 590;
		line-height: 1.2;
	}
	.backup-tile__action > svg {
		flex: none;
		width: 1em;
		height: 1em;
	}
	@container (max-width: 109px) or ((max-width: 219px) and (min-height: 156px)) {
		.backup-tile__action > svg {
			display: none;
		}
	}
</style>
