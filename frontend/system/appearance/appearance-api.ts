import { usePreferredDark, usePreferredReducedMotion } from '@vueuse/core';
import { computed, onScopeDispose, watch, type Ref } from 'vue';
import {
	DefaultDesktopStyle,
	DefaultWindowThemeColor,
	type SettingsPreferences,
} from '../preferences/settings-types.js';
import { provideUiMotion } from '../../ui/motion/ui-motion-api.js';
import { provideUiThemes, UiThemes } from '../../ui/theme/ui-theme-api.js';

export function useAppearance(
	displayedSettings: Readonly<Ref<SettingsPreferences>>,
	previewSpeed: Readonly<Ref<number | undefined>>,
	locale: Ref<string>,
	selectTheme: (id: string) => void,
) {
	const reducedMotion = usePreferredReducedMotion();
	const motionEnabled = computed(() => displayedSettings.value.motionEffects && reducedMotion.value !== 'reduce');
	const motionSpeed = computed(() => previewSpeed.value ?? displayedSettings.value.animationSpeed);
	provideUiMotion({ enabled: motionEnabled, speed: motionSpeed });
	watch(
		[motionEnabled, motionSpeed],
		([enabled, speed]) => {
			document.documentElement.dataset.uiMotion = enabled ? 'full' : 'reduced';
			document.documentElement.style.setProperty('--ui-motion-speed', String(speed));
		},
		{ immediate: true },
	);
	const dark = usePreferredDark();
	const selectedTheme = computed({
		get: () => displayedSettings.value.themeId,

		set: (themeId) => selectTheme(themeId),
	});
	const baseMode = computed(() => {
		const mode = displayedSettings.value.theme;
		return mode === 'dark' || (mode === 'system' && dark.value) ? 'dark' : 'light';
	});
	const themes = new UiThemes(document.documentElement, selectedTheme, locale, baseMode);
	provideUiThemes(themes);
	onScopeDispose(() => themes.close());
	watch(
		baseMode,
		(mode) => {
			document.documentElement.dataset.uiMode = mode;
		},
		{ immediate: true },
	);

	watch(
		() => displayedSettings.value.desktopStyle,
		(style) => {
			document.documentElement.dataset.uiDesktopStyle = style ?? DefaultDesktopStyle;
		},
		{ immediate: true },
	);

	watch(
		() => displayedSettings.value.wallpaper,
		(wallpaper) => {
			document.documentElement.dataset.uiWallpaper = wallpaper;
		},
		{ immediate: true },
	);

	watch(
		() => displayedSettings.value.windowThemeColor,
		(color) => {
			const meta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
			if (meta) meta.content = color ?? DefaultWindowThemeColor;
		},
		{ immediate: true },
	);
	watch(
		() => displayedSettings.value.dialogTitlebarSize,
		(size) => {
			document.documentElement.dataset.uiDialogTitlebarSize = size;
		},
		{ immediate: true },
	);

	watch(
		() => displayedSettings.value.locale,
		(language) => {
			locale.value = language;
			document.documentElement.lang = language;
		},
		{ immediate: true },
	);

	return { themes, motionEnabled };
}
