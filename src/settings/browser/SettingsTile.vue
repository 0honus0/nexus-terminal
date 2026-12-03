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
		color="var(--_settings-tile-accent)"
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
		--_settings-tile-accent: light-dark(#92695e, #a7776a);
		--desktop-cover-text: var(--ui-settings-tile-text, light-dark(#504240, #eee0da));
		--desktop-cover-muted: var(--ui-settings-tile-muted, light-dark(#6c5852, #c2a9a0));
		--desktop-cover-art: var(--ui-settings-tile-art, light-dark(#9d7b6e, #b98e82));
		--desktop-cover-background: var(--ui-settings-tile-background, light-dark(#ece3de, #37302f));
	}
	.settings-tile[data-theme='system'] {
		--desktop-cover-text: var(
			--ui-settings-system-text,
			var(--ui-settings-tile-text, light-dark(#534444, #eee1dc))
		);
		--desktop-cover-muted: var(
			--ui-settings-system-muted,
			var(--ui-settings-tile-muted, light-dark(#715e54, #c4aea5))
		);
		--desktop-cover-art: var(--ui-settings-system-art, var(--ui-settings-tile-art, light-dark(#a18074, #bb9387)));
		--desktop-cover-background: var(
			--ui-settings-system-background,
			var(--ui-settings-tile-background, light-dark(#eee6e0, #39312e))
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
