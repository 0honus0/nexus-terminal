import { expect, it } from 'vitest';
import { nextTick, ref } from 'vue';
import { UiThemes } from '../../frontend/ui/theme/ui-theme-api.js';

const pluginId = '@test/theme';
const themeId = JSON.stringify([pluginId, 'night']);
const night = { id: 'night', label: 'Night', mode: 'dark' as const, tokens: { '--ui-primary': '#123456' } };

it('应用预览和保存的主题，撤销后恢复宿主原有变量和配色', async () => {
	const root = document.createElement('div');
	const selected = ref('');
	root.style.setProperty('--ui-primary', 'teal', 'important');
	root.dataset.uiThemeMode = 'light';
	const themes = new UiThemes(root, selected, ref('en'));
	try {
		const unregister = themes.registerTheme(pluginId, night);
		themes.previewTheme(themeId);
		await nextTick();
		expect(root.style.getPropertyValue('--ui-primary')).toBe('#123456');
		expect(root.dataset.uiThemeMode).toBe('dark');
		expect(selected.value).toBe('');

		themes.cancelPreview();
		await nextTick();
		expect(root.style.getPropertyValue('--ui-primary')).toBe('teal');
		expect(root.style.getPropertyPriority('--ui-primary')).toBe('important');
		expect(root.dataset.uiThemeMode).toBe('light');

		await themes.selectTheme(themeId);
		expect(selected.value).toBe(themeId);
		unregister();
		await nextTick();
		expect(themes.state.value.activeThemeId).toBe('');
		expect(selected.value).toBe(themeId);
		themes.registerTheme(pluginId, night);
		await nextTick();
		expect(root.style.getPropertyValue('--ui-primary')).toBe('#123456');
	} finally {
		themes.close();
	}
	expect(root.style.getPropertyValue('--ui-primary')).toBe('teal');
	expect(root.dataset.uiThemeMode).toBe('light');
});

it('登记后保留主题快照，宿主在覆盖期间改写的变量继续生效', async () => {
	const root = document.createElement('div');
	const themes = new UiThemes(root, ref(themeId), ref('en'));
	const tokens = { ...night.tokens };
	try {
		themes.registerTheme(pluginId, { ...night, tokens });
		tokens['--ui-primary'] = '#fff';
		await nextTick();
		expect(root.style.getPropertyValue('--ui-primary')).toBe('#123456');
		root.style.setProperty('--ui-primary', 'coral');
	} finally {
		themes.close();
	}
	expect(root.style.getPropertyValue('--ui-primary')).toBe('coral');
	expect(() => themes.registerTheme(pluginId, night)).toThrow('UI_THEME_NOT_INSTALLED');
});

it('根据宿主语言更新主题名称并保留当前主题选择', () => {
	const locale = ref('en');
	const themes = new UiThemes(document.createElement('div'), ref(themeId), locale);
	try {
		const labels = new Map([
			['en', 'Night'],
			['zh', '夜间'],
		]);
		themes.registerTheme(pluginId, {
			...night,

			label: (language = 'en') => labels.get(language) ?? 'Night',
		});
		expect(themes.themes.value[0]?.label).toBe('Night');
		locale.value = 'zh';
		expect(themes.themes.value[0]?.label).toBe('夜间');
		expect(themes.state.value.activeThemeId).toBe(themeId);
	} finally {
		themes.close();
	}
});

it('预览主题停用时恢复已保存主题的变量和模式', async () => {
	const root = document.createElement('div');
	const selected = ref(themeId);
	const themes = new UiThemes(root, selected, ref('en'));
	try {
		themes.registerTheme(pluginId, night);
		const previewId = JSON.stringify([pluginId, 'day']);
		const remove = themes.registerTheme(pluginId, {
			id: 'day',
			label: 'Day',
			mode: 'light',
			tokens: { '--ui-primary': 'orange', '--ui-secondary': 'gold' },
		});
		themes.previewTheme(previewId);
		await nextTick();
		expect(themes.state.value.activeThemeId).toBe(previewId);
		expect(root.style.getPropertyValue('--ui-secondary')).toBe('gold');
		remove();
		await nextTick();
		expect(themes.state.value).toEqual({ selectedThemeId: themeId, activeThemeId: themeId, previewThemeId: null });
		expect(root.style.getPropertyValue('--ui-primary')).toBe('#123456');
		expect(root.style.getPropertyValue('--ui-secondary')).toBe('');
		expect(root.dataset.uiThemeMode).toBe('dark');
	} finally {
		themes.close();
	}
});

it('关闭时清除预览并防止旧实例覆盖宿主主题选择', async () => {
	const selected = ref(themeId);
	const themes = new UiThemes(document.createElement('div'), selected, ref('en'));
	themes.registerTheme(pluginId, night);
	themes.previewTheme(themeId);
	themes.close();
	expect(themes.state.value.previewThemeId).toBeNull();
	await expect(themes.selectTheme('')).rejects.toThrow('UI_THEME_NOT_INSTALLED');
	expect(selected.value).toBe(themeId);
});
