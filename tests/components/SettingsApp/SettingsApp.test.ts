import { afterAll, expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import { computed, h, nextTick, ref } from 'vue';
import { createI18n } from 'vue-i18n';
import { authMessages, type AuthApi } from '../../../frontend/platform/auth/auth-api.js';
import { appMessages } from '../../../frontend/shell/startup/app-messages.js';
import { UiThemes, provideUiThemes } from '../../../frontend/ui/ui-theme-api.js';
import SettingsApp from '../../../frontend/app/settings/SettingsApp.vue';
import { SettingsPreferencesApi } from '../../../frontend/app/settings/settings-preferences-api.js';

vi.stubGlobal(
	'ResizeObserver',
	class {
		observe() {}

		unobserve() {}

		disconnect() {}
	},
);
afterAll(() => vi.unstubAllGlobals());

it('keeps the built-in preference separate from an active or previewed theme', async () => {
	const log = { report: vi.fn() };
	const preferences = new SettingsPreferencesApi({ locale: 'en', log });
	preferences.update({ theme: 'light' });
	const selected = computed({
		get: () => preferences.value.value.themeId,

		set: (themeId: string) => preferences.update({ themeId }),
	});
	const themes = new UiThemes(document.createElement('div'), selected, ref('en'));
	const remove = themes.registerTheme('example', { id: 'night', label: 'Night', mode: 'dark', tokens: {} });
	const id = themes.themes.value[0]!.id;
	await themes.selectTheme(id);
	const wrapper = mount(
		{
			setup() {
				provideUiThemes(themes);
				return () =>
					h(SettingsApp, {
						preferences,
						log,
						auth: { state: ref() } as unknown as AuthApi,
						minimized: false,
						signingOut: false,
					});
			},
		},
		{
			global: {
				plugins: [
					createI18n({
						legacy: false,
						locale: 'en',
						messages: { en: { ...appMessages.en, ...authMessages.en } },
					}),
				],
			},
		},
	);
	try {
		expect(themes.state.value.activeThemeId).toBe(id);
		expect(wrapper.get('[data-theme-option="light"]').attributes('aria-pressed')).toBe('true');
		await themes.selectTheme('');
		await nextTick();
		expect(themes.state.value.activeThemeId).not.toBe(id);
		themes.previewTheme(id);
		await nextTick();
		expect(themes.state.value.activeThemeId).toBe(id);
		remove();
		await nextTick();
		expect(themes.state.value.activeThemeId).not.toBe(id);
		expect(preferences.value.value.theme).toBe('light');
	} finally {
		wrapper.unmount();
		themes.close();
	}
});
