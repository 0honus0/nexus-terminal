<script setup lang="ts">
	import { computed } from 'vue';
	import { Monitor, Moon, Settings, Sun } from '@lucide/vue';
	import { useI18n } from 'vue-i18n';
	import { DesktopTileCover, type DesktopTileProps } from '../../desktop/browser/desktop-api.js';

	const { size, theme } = defineProps<DesktopTileProps & { theme: 'system' | 'light' | 'dark' }>();
	const { t, locale } = useI18n({ useScope: 'global' });
	const themeIcons = { system: Monitor, light: Sun, dark: Moon };
	const showTheme = computed(() => size.rows > 1 || size.columns > 2);
	const showLanguage = computed(() => size.columns > 1);
</script>

<template>
	<DesktopTileCover
		class="settings-tile"
		:data-theme="theme"
		:data-portrait="size.rows > size.columns || undefined"
		:data-unframed-art="(size.rows > 1 && size.rows >= size.columns) || undefined"
		:size="size"
		:label="t('settings')"
		:icon="Settings"
		:art="themeIcons[theme]"
		color="var(--ui-app-blue)"
		@open="open"
	>
		<template #summary>
			<span v-if="showTheme" class="desktop-cover__field">
				<span>{{ t('desktop.appearance.theme') }}</span>
				<strong>{{ t('desktop.appearance.' + theme) }}</strong>
			</span>
			<span v-if="showLanguage" class="desktop-cover__field">
				<span>{{ t('language') }}</span>
				<strong>{{ t(`localeNames.${locale}`) }}</strong>
			</span>
		</template>
	</DesktopTileCover>
</template>

<style scoped>
	.settings-tile {
		--desktop-cover-text: var(--ui-settings-tile-text, light-dark(#51442e, #f2dfb8));
		--desktop-cover-muted: var(--ui-settings-tile-muted, light-dark(#756341, #d1b88a));
		--desktop-cover-art: var(--ui-settings-tile-art, light-dark(#a77424, #d1a354));
		--desktop-cover-background: var(--ui-settings-tile-background, light-dark(#f5e7c9, #392e25));
	}
	.settings-tile[data-theme='system'] {
		--desktop-cover-text: var(
			--ui-settings-system-text,
			var(--ui-settings-tile-text, light-dark(#514361, #e9e1f2))
		);
		--desktop-cover-muted: var(
			--ui-settings-system-muted,
			var(--ui-settings-tile-muted, light-dark(#71617f, #b7aac5))
		);
		--desktop-cover-art: var(--ui-settings-system-art, var(--ui-settings-tile-art, light-dark(#856fa0, #a891c6)));
		--desktop-cover-background: var(
			--ui-settings-system-background,
			var(--ui-settings-tile-background, light-dark(#e9e3f1, #302b3b))
		);
	}
	.settings-tile :deep(.desktop-cover__summary) {
		padding: 0;
		border: 0;
		border-radius: 0;
		background: transparent;
	}
	.settings-tile :deep(.desktop-cover__summary > :nth-child(2)) {
		padding-inline-start: 0;
		border-inline-start: 0;
	}
	.settings-tile[data-unframed-art] :deep(.desktop-cover__art) {
		border: 0;
		background: transparent;
	}
	.settings-tile[data-portrait] :deep(.desktop-cover__art) {
		inset-block-start: 53%;
		inset-inline: auto max(3px, 5cqi);
		width: min(60cqi, 28cqb, 130px);
		margin-inline: 0;
	}
	@container (max-width: 109px) and (min-height: 65px) {
		.settings-tile[data-summary] :deep(.desktop-cover__identity),
		.settings-tile[data-summary] :deep(.desktop-cover__summary) {
			align-items: flex-start;
			justify-content: flex-start;
			text-align: start;
		}
	}
	@container (min-width: 71px) and (max-width: 109px) and (min-height: 65px) {
		.settings-tile[data-summary] :deep(.desktop-cover__identity) {
			flex-direction: row;
			align-items: center;
		}
	}
</style>
