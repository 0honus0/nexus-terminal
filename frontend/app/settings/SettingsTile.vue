<script setup lang="ts">
	import { computed } from 'vue';
	import { Monitor, Moon, Settings, Sun } from '@lucide/vue';
	import { useI18n } from 'vue-i18n';
	import { useUiThemes } from '../../ui/theme/ui-theme-api.js';
	import { DesktopTileCover, type DesktopTileProps } from '../../desktop/home/desktop-api.js';

	const { size, theme } = defineProps<DesktopTileProps & { theme: 'system' | 'light' | 'dark' }>();
	const { t, locale } = useI18n({ useScope: 'global' });
	const themes = useUiThemes();
	const displayTheme = computed(
		() => themes.themes.value.find((item) => item.id === themes.state.value.activeThemeId)?.mode ?? theme,
	);
	const themeIcons = { system: Monitor, light: Sun, dark: Moon };
	const showTheme = computed(() => size.rows > 1 || size.columns >= 2);
	const showLanguage = computed(() => size.columns > 1 && (size.rows > 1 || size.columns > 2));
</script>

<template>
	<DesktopTileCover
		class="settings-tile"
		:data-theme="displayTheme"
		:data-portrait="size.rows > size.columns || undefined"
		:size="size"
		:label="t('settings.title')"
		:icon="Settings"
		:art="Settings"
		color="var(--_settings-tile-accent)"
		@open="open"
	>
		<template #summary>
			<span class="settings-tile__chips">
				<span class="settings-tile__swatches" aria-hidden="true">
					<i :style="{ background: 'var(--ui-primary)' }" />
					<i :style="{ background: 'var(--ui-marketplace-tile-art, var(--ui-app-rose))' }" />
					<i :style="{ background: 'var(--ui-log-tile-art, var(--ui-app-cyan))' }" />
				</span>
				<span v-if="showTheme" class="settings-tile__chip">
					<component :is="themeIcons[displayTheme]" aria-hidden="true" />
					<span>{{ t('settings.appearance.' + displayTheme) }}</span>
				</span>
				<span v-if="showLanguage" class="settings-tile__chip">
					<span>{{ t(`settings.localeNames.${locale}`) }}</span>
				</span>
			</span>
		</template>
	</DesktopTileCover>
</template>

<style scoped>
	.settings-tile {
		--_settings-tile-accent: light-dark(#6c56a8, #9d85df);
		--desktop-cover-text: var(--ui-settings-tile-text, light-dark(#352854, #f0ebfc));
		--desktop-cover-muted: var(--ui-settings-tile-muted, light-dark(#5f5080, #bdb2d8));
		--desktop-cover-art: var(--ui-settings-tile-art, light-dark(#896ec4, #ba9fee));
		--desktop-cover-edge: var(
			--ui-settings-tile-edge,
			light-dark(rgba(142, 122, 196, 0.36), rgba(182, 162, 236, 0.26))
		);
		--desktop-cover-background: var(
			--ui-settings-tile-background,
			linear-gradient(150deg, light-dark(#f3eefc, #2f2845), light-dark(#e5ddf6, #3d3358))
		);
	}
	.settings-tile :deep([data-desktop-part='cover-summary']) {
		padding: 0;
		border: 0;
		border-radius: 0;
		background: transparent;
	}
	.settings-tile[data-portrait] :deep([data-desktop-part='cover-art']) {
		inset-block-start: 48%;
		inset-inline: auto -6px;
		width: min(68cqi, 30cqb, 118px);
		margin-inline: 0;
	}
	.settings-tile__chips {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: clamp(4px, 3cqmin, 7px);
		min-width: 0;
	}
	.settings-tile__swatches {
		display: inline-flex;
		align-items: center;
		flex: none;
	}
	.settings-tile__swatches i {
		display: block;
		width: 13px;
		height: 13px;
		border-radius: 50%;
		box-shadow: 0 0 0 2px color-mix(in srgb, var(--ui-surface) 82%, transparent);
	}
	.settings-tile__swatches i + i {
		margin-inline-start: -4px;
	}
	.settings-tile__chip {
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
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.settings-tile__chip > svg {
		flex: none;
		width: 1.05em;
		height: 1.05em;
		color: var(--desktop-cover-art);
	}
	@container (max-width: 140px) {
		.settings-tile__swatches {
			display: none;
		}
	}
	@container (max-width: 109px) and (min-height: 65px) {
		.settings-tile[data-summary] :deep([data-desktop-part='cover-identity']),
		.settings-tile[data-summary] :deep([data-desktop-part='cover-summary']) {
			align-items: flex-start;
			justify-content: flex-start;
			text-align: start;
		}
		.settings-tile__chip {
			padding: 3px 7px;
		}
		.settings-tile__chip > svg {
			display: none;
		}
	}
	@container (min-width: 71px) and (max-width: 109px) and (min-height: 65px) {
		.settings-tile[data-summary] :deep([data-desktop-part='cover-identity']) {
			flex-direction: row;
			align-items: center;
		}
	}
</style>
