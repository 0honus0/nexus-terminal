import { afterAll, expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import { computed, h, nextTick, ref } from 'vue';
import { createI18n } from 'vue-i18n';
import { authMessages, type AuthApi } from '../../../frontend/platform/auth/auth-api.js';
import { appMessages } from '../../../frontend/bootstrap/app-messages.js';
import { UiThemes, provideUiThemes } from '../../../frontend/ui/theme/ui-theme-api.js';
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
		const source = '[role="combobox"][aria-label="Theme source"]';
		expect(wrapper.get(source).text()).toContain('Night');
		expect(themes.state.value.activeThemeId).toBe(id);
		expect(themes.mode.value).toBe('dark');
		expect(wrapper.get('[data-theme-option="light"]').attributes('aria-pressed')).toBe('true');
		await themes.selectTheme('');
		await nextTick();
		expect(themes.state.value.activeThemeId).not.toBe(id);
		expect(themes.mode.value).toBe('light');
		themes.previewTheme(id);
		await nextTick();
		expect(themes.state.value.activeThemeId).toBe(id);
		expect(themes.mode.value).toBe('dark');
		remove();
		await nextTick();
		expect(themes.state.value.activeThemeId).not.toBe(id);
		expect(themes.mode.value).toBe('light');
		expect(preferences.value.value.theme).toBe('light');
		expect(wrapper.find(source).exists()).toBe(false);
		expect(wrapper.get('.settings-theme-source').text()).toBe('Theme: Built-in');
		preferences.update({ themeId: id });
		await nextTick();
		expect(wrapper.get(source).text()).toContain('Theme unavailable');
	} finally {
		wrapper.unmount();
		themes.close();
	}
});

it('opens one labelled settings region at a time and keeps the disclosure controls focusable', async () => {
	const log = { report: vi.fn() };
	const preferences = new SettingsPreferencesApi({ locale: 'en', log });
	const themes = new UiThemes(document.createElement('div'), ref(''), ref('en'));
	const auth = { state: ref({ account: { username: 'review-fixture' } }) } as unknown as AuthApi;
	const onLogout = vi.fn();
	const i18n = createI18n({
		legacy: false,
		locale: 'en',
		messages: {
			en: { ...appMessages.en, ...authMessages.en },
			zh: { ...appMessages.zh, ...authMessages.zh },
		},
	});
	const host = document.createElement('div');
	document.body.append(host);
	const wrapper = mount(
		{
			setup() {
				provideUiThemes(themes);
				return () => h(SettingsApp, { preferences, log, auth, minimized: false, signingOut: false, onLogout });
			},
		},
		{ attachTo: host, global: { plugins: [i18n] } },
	);
	try {
		const controls = wrapper.findAll('button[data-settings-module]');
		expect(controls.map((control) => control.attributes('data-settings-module'))).toEqual([
			'interface',
			'window',
			'account',
		]);
		expect(controls.map((control) => control.text())).toEqual(['Interface', 'Windows & controls', 'Account']);

		function expectExpanded(active: string | undefined): void {
			for (const control of controls) {
				const expanded = control.attributes('data-settings-module') === active;
				const id = control.attributes('aria-controls');
				expect(id).toBeTruthy();
				const panel = wrapper.get('[role="region"][id="' + id + '"]');
				expect(control.element.id).not.toBe('');
				expect(panel.attributes('aria-labelledby')).toBe(control.element.id);
				expect((control.element as HTMLButtonElement).tabIndex).toBe(0);
				expect(control.attributes('aria-expanded')).toBe(String(expanded));
				expect(panel.isVisible()).toBe(expanded);
			}
		}

		async function activate(module: string): Promise<void> {
			const button = wrapper.get('button[data-settings-module="' + module + '"]').element as HTMLButtonElement;
			button.focus();
			button.click();
			await nextTick();
			expect(document.activeElement).toBe(button);
		}

		expectExpanded('interface');
		expect(wrapper.get('[data-theme-option="light"]').isVisible()).toBe(true);
		await activate('window');
		expectExpanded('window');
		expect(wrapper.find('[data-theme-option="light"]').exists()).toBe(false);
		await activate('account');
		expectExpanded('account');
		expect(wrapper.get('.account-username').text()).toBe('review-fixture');
		expect(wrapper.get('.account-edit').attributes('aria-haspopup')).toBe('dialog');
		i18n.global.locale.value = 'zh';
		await nextTick();
		expect(controls.map((control) => control.text())).toEqual(['界面', '窗口与操作', '账户']);
		expectExpanded('account');
		await wrapper.get('.account-logout').trigger('click');
		expect(onLogout).toHaveBeenCalledTimes(1);
		await activate('account');
		expectExpanded(undefined);
		expect(wrapper.find('.account-edit').exists()).toBe(false);
		await activate('interface');
		expectExpanded('interface');
	} finally {
		wrapper.unmount();
		host.remove();
		themes.close();
	}
});
