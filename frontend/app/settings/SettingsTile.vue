<script setup lang="ts">
	import { computed } from 'vue';
	import { Monitor, Moon, Settings, Sun } from '@lucide/vue';
	import { useI18n } from 'vue-i18n';
	import { useUiThemes } from '../../ui/ui-theme-api.js';
	import { DesktopTileCover, type DesktopTileProps } from '../../shell/desktop/desktop-api.js';

	const { size, theme } = defineProps<DesktopTileProps & { theme: 'system' | 'light' | 'dark' }>();
	const { t, locale } = useI18n({ useScope: 'global' });
	const themes = useUiThemes();
	const displayTheme = computed(
		() => themes.themes.value.find((item) => item.id === themes.state.value.activeThemeId)?.mode ?? theme,
	);
	const themeIcons = { system: Monitor, light: Sun, dark: Moon };
	const showTheme = computed(() => size.rows > 1 || size.columns > 2);
	const showLanguage = computed(() => size.columns > 1);
</script>

<template>
	<DesktopTileCover
		class="settings-tile"
		:data-theme="displayTheme"
		:data-portrait="size.rows > size.columns || undefined"
		:data-unframed-art="(size.rows > 1 && size.rows >= size.columns) || undefined"
		:size="size"
		:label="t('settings.title')"
		:icon="Settings"
		:art="themeIcons[displayTheme]"
		color="var(--_settings-tile-accent)"
		@open="open"
	>
		<template #summary>
			<span v-if="showTheme" data-desktop-part="cover-field">
				<span>{{ t('settings.appearance.theme') }}</span>
				<strong>{{ t('settings.appearance.' + displayTheme) }}</strong>
			</span>
			<span v-if="showLanguage" data-desktop-part="cover-field">
				<span>{{ t('language') }}</span>
				<strong>{{ t(`settings.localeNames.${locale}`) }}</strong>
			</span>
		</template>
	</DesktopTileCover>
</template>

<style scoped>
	.settings-tile {
		--_settings-tile-accent: light-dark(#4f5a66, #778491);
		--desktop-cover-text: var(--ui-settings-tile-text, light-dark(#2b343d, #e8ebf0));
		--desktop-cover-muted: var(--ui-settings-tile-muted, light-dark(#505b67, #b3bdc8));
		--desktop-cover-art: var(--ui-settings-tile-art, light-dark(#798491, #8a97a5));
		--desktop-cover-background: var(--ui-settings-tile-background, light-dark(#e6e8eb, #292e34));
	}
	.settings-tile[data-theme='system'] {
		--desktop-cover-text: var(
			--ui-settings-system-text,
			var(--ui-settings-tile-text, light-dark(#2b343d, #e8ebf0))
		);
		--desktop-cover-muted: var(
			--ui-settings-system-muted,
			var(--ui-settings-tile-muted, light-dark(#505b67, #b3bdc8))
		);
		--desktop-cover-art: var(--ui-settings-system-art, var(--ui-settings-tile-art, light-dark(#7c8690, #8996a2)));
		--desktop-cover-background: var(
			--ui-settings-system-background,
			var(--ui-settings-tile-background, light-dark(#e9ebed, #2d3238))
		);
	}
	.settings-tile :deep([data-desktop-part='cover-summary']) {
		padding: 0;
		border: 0;
		border-radius: 0;
		background: transparent;
	}
	.settings-tile
		:deep(
			[data-desktop-part='cover-summary'] [data-desktop-part='cover-field'] + [data-desktop-part='cover-field']
		) {
		padding-inline-start: 0;
		border-inline-start: 0;
	}
	.settings-tile[data-unframed-art] :deep([data-desktop-part='cover-art']) {
		border: 0;
		background: transparent;
	}
	.settings-tile[data-portrait] :deep([data-desktop-part='cover-art']) {
		inset-block-start: 53%;
		inset-inline: auto max(3px, 5cqi);
		width: min(60cqi, 28cqb, 130px);
		margin-inline: 0;
	}
	@container (max-width: 109px) and (min-height: 65px) {
		.settings-tile[data-summary] :deep([data-desktop-part='cover-identity']),
		.settings-tile[data-summary] :deep([data-desktop-part='cover-summary']) {
			align-items: flex-start;
			justify-content: flex-start;
			text-align: start;
		}
	}
	@container (min-width: 71px) and (max-width: 109px) and (min-height: 65px) {
		.settings-tile[data-summary] :deep([data-desktop-part='cover-identity']) {
			flex-direction: row;
			align-items: center;
		}
	}
</style>
