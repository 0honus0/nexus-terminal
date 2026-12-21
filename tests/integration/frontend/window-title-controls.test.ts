import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { markRaw, nextTick, shallowRef } from 'vue';
import { createI18n } from 'vue-i18n';
import { PluginScope } from '../../../frontend/plugin/runtime/plugin-api.js';
import { appMessages } from '../../../frontend/bootstrap/app-messages.js';
import { WindowChrome } from '../../../frontend/desktop/window/window-chrome.js';
import type { WindowTab } from '../../../frontend/plugin/runtime/plugin-window-api.js';
import WindowTitleControls from '../../../frontend/desktop/window/WindowTitleControls.vue';

const scroll = vi.fn();
const originalScroll = HTMLElement.prototype.scrollIntoView;

beforeEach(() => {
	HTMLElement.prototype.scrollIntoView = scroll;
});

afterEach(() => {
	HTMLElement.prototype.scrollIntoView = originalScroll;
});

function mountControls(chrome: WindowChrome) {
	return mount(WindowTitleControls, {
		props: { chrome: markRaw(chrome), title: 'Editor', compact: false },
		slots: { default: 'Editor' },
		global: { plugins: [createI18n({ legacy: false, locale: 'en', messages: appMessages })] },
	});
}

it('keeps the registered add action beside the title before the first tab and after the last close', async () => {
	const scope = new PluginScope(() => {});
	const chrome = new WindowChrome(scope, { report: vi.fn() });
	const items = shallowRef<WindowTab[]>([]);
	const addLabel = shallowRef('New file');
	const unregister = chrome.registerTabs({
		items,
		addLabel,

		activeId: () => items.value[0]?.id,

		onSelect: vi.fn(),

		onAdd() {
			items.value = [{ id: 'one', label: 'File', closable: true }];
		},

		onClose() {
			items.value = [];
		},
	});
	const wrapper = mountControls(chrome);
	const add = 'button[aria-label="New file"]';
	try {
		expect(wrapper.text()).toContain('Editor');
		expect(wrapper.find('[role="tablist"]').exists()).toBe(false);
		await wrapper.get(add).trigger('click');
		expect(wrapper.get('[role="tab"]').text()).toBe('File');
		expect(wrapper.findAll(add)).toHaveLength(1);
		await wrapper.get('button[aria-label="Close tab File"]').trigger('click');
		expect(wrapper.text()).toContain('Editor');
		expect(wrapper.find('[role="tablist"]').exists()).toBe(false);
		expect(wrapper.find(add).exists()).toBe(true);
		addLabel.value = '';
		await nextTick();
		expect(wrapper.find('button').exists()).toBe(false);
		addLabel.value = 'New file';
		await nextTick();
		expect(wrapper.find(add).exists()).toBe(true);
		unregister();
		await nextTick();
		expect(wrapper.find('button').exists()).toBe(false);
	} finally {
		wrapper.unmount();
		await scope.close();
	}
});

it('reveals the active tab on selection and count changes, ignoring status and menu updates', async () => {
	const scope = new PluginScope(() => {});
	const chrome = new WindowChrome(scope, { report: vi.fn() });
	const items = shallowRef<WindowTab[]>([
		{ id: 'one', label: 'One' },
		{ id: 'two', label: 'Two' },
	]);
	const activeId = shallowRef('one');
	chrome.registerTabs({ items, activeId, onSelect: vi.fn() });
	const wrapper = mountControls(chrome);
	try {
		items.value = items.value.map((tab) => ({ ...tab, status: { tone: 'warning', label: 'Saving', busy: true } }));
		await flushPromises();
		expect(wrapper.get('[role="tab"]').attributes('aria-description')).toBe('Saving');
		expect(scroll).not.toHaveBeenCalled();
		items.value = items.value.map((tab) => ({ ...tab, menu: [{ id: 'save', label: 'Save' }] }));
		await flushPromises();
		expect(scroll).not.toHaveBeenCalled();
		activeId.value = 'two';
		await nextTick();
		expect(scroll.mock.contexts).toEqual([wrapper.get('.window-tab[data-active="true"]').element]);
		items.value = items.value.slice(1);
		await nextTick();
		expect(scroll).toHaveBeenCalledTimes(2);
	} finally {
		wrapper.unmount();
		await scope.close();
	}
});
