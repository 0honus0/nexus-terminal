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
</style>
