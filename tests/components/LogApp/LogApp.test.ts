import { expect, it } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { h, nextTick } from 'vue';
import { createI18n } from 'vue-i18n';
import { LogApi } from '../../../frontend/platform/log/log-api.js';
import { appMessages } from '../../../frontend/bootstrap/app-messages.js';
import { UiSelect } from '../../../frontend/ui/components/ui-components-api.js';
import { provideDismissLayers } from '../../../frontend/ui/interaction/ui-dismiss-layer-api.js';

import LogApp from '../../../frontend/app/log/LogApp.vue';

it('keeps the inline event expanded with its original filters and position when new logs arrive', async () => {
	const log = new LogApi({ write() {} });
	const text = 'x'.repeat(500);
	log.report({ level: 'warn', source: 'test', code: 'TEST_WARNING', params: { message: text } });
	log.report({ level: 'error', source: 'test', code: 'TEST_ERROR' });
	log.report({ level: 'warn', source: 'other', code: 'OTHER_WARNING' });

	const wrapper = mount(
		{
			setup() {
				return () => h(LogApp, { history: log.history, minimized: false });
			},
		},
		{
			attachTo: document.body,
			global: { plugins: [createI18n({ legacy: false, locale: 'en', messages: appMessages })] },
		},
	);
	try {
		const input = wrapper.get<HTMLInputElement>('input[type="search"]');
		const viewport = wrapper.get<HTMLElement>('.log-results [data-ui-scroll-viewport]').element;
		// JSDOM has no layout or scrollTo; record the actual viewport, not its frame.
		viewport.scrollTo = (options?: ScrollToOptions | number, y?: number) => {
			viewport.scrollTop = typeof options === 'number' ? (y ?? 0) : (options?.top ?? 0);
		};
		await input.setValue('TEST');
		wrapper.getComponent(UiSelect).vm.$emit('update:modelValue', 'warn');
		await nextTick();
		expect(wrapper.findAll('.log-row')).toHaveLength(1);
		const button = wrapper.get<HTMLElement>('.log-row summary');
		viewport.scrollTop = 32;
		button.element.focus();
		await button.trigger('click');
		await flushPromises();
		expect(document.querySelector('.log-details pre')?.textContent).toContain(text);
		log.report({ level: 'warn', source: 'test', code: 'TEST_NEW' });
		await nextTick();
		expect(button.element.closest('details')?.open).toBe(true);
		await button.trigger('click');
		expect(button.element.closest('details')?.open).toBe(false);
		expect(input.element.value).toBe('TEST');
		expect(wrapper.getComponent(UiSelect).props().modelValue).toBe('warn');
		expect(wrapper.findAll('.log-row')).toHaveLength(2);
		expect(document.activeElement).toBe(button.element);
		expect(viewport.scrollTop).toBe(32);
	} finally {
		wrapper.unmount();
	}
});

it('keeps plugin event codes distinct from host notices with the same identifier', () => {
	const log = new LogApi({ write() {} });
	const owner = new AbortController();
	log.reportOwned(owner.signal, {
		source: 'custom source',
		pluginId: 'example',
		level: 'info',
		code: 'BACKUP_RESTORED',
	});
	log.releaseOwner(owner.signal);
	log.report({ source: 'backup', pluginId: 'backup', level: 'info', code: 'BACKUP_RESTORED' });
	const wrapper = mount(LogApp, {
		props: { history: log.history, minimized: false },
		global: { plugins: [createI18n({ legacy: false, locale: 'en', messages: appMessages })] },
	});
	try {
		expect(wrapper.findAll('.log-row__message').map((row) => row.text())).toEqual([
			'Restore complete.',
			'BACKUP_RESTORED',
		]);
	} finally {
		wrapper.unmount();
	}
});

it.each([
	['zh', '无法读取插件目录。'],
	['en', 'Could not read the plugin catalog.'],
])('显示宿主插件目录读取错误的本地化提示而非事件代码：%s', (locale, message) => {
	const log = new LogApi({ write() {} });
	log.report({ level: 'warn', source: 'marketplace', code: 'MARKETPLACE_CATALOG_READ_FAILED' });
	const wrapper = mount(LogApp, {
		props: { history: log.history, minimized: false },
		global: { plugins: [createI18n({ legacy: false, locale, messages: appMessages })] },
	});
	try {
		expect(wrapper.get('.log-row__message').text()).toBe(message);
	} finally {
		wrapper.unmount();
	}
});

it('registers the detail before an immediate Back, without waiting for the native toggle task', async () => {
	const log = new LogApi({ write() {} });
	log.report({ level: 'info', source: 'test', code: 'TEST_INFO' });
	let layers!: ReturnType<typeof provideDismissLayers>;
	const wrapper = mount(
		{
			setup() {
				layers = provideDismissLayers();
				return () => h(LogApp, { history: log.history, minimized: false });
			},
		},
		{ global: { plugins: [createI18n({ legacy: false, locale: 'en', messages: appMessages })] } },
	);
	try {
		wrapper.get<HTMLElement>('.log-row summary').element.click();
		await nextTick();
		expect(wrapper.get<HTMLDetailsElement>('details').element.open).toBe(true);
		expect(layers.value.at(-1)?.()).toBe(true);
		await nextTick();
		expect(wrapper.get<HTMLDetailsElement>('details').element.open).toBe(false);
		expect(layers.value).toHaveLength(0);
	} finally {
		wrapper.unmount();
	}
});
