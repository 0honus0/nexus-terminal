import { expect, it } from 'vitest';
import { mount, flushPromises } from '@vue/test-utils';
import { h } from 'vue';
import UiButton from '../../../frontend/ui/components/UiButton.vue';
import UiDropdownMenu from '../../../frontend/ui/components/UiDropdownMenu.vue';

it.each(['disabled', 'empty'] as const)(
	'closes an open menu when it becomes %s and does not reopen on recovery',
	async (reason) => {
		const items = [{ id: 'one', label: 'One' }];
		const wrapper = mount(UiDropdownMenu, {
			props: { items },
			slots: { default: () => h(UiButton, {}, () => 'Menu') },
			attachTo: document.body,
		});
		try {
			const trigger = wrapper.get('button');
			await trigger.trigger('keydown', { key: 'Enter' });
			await flushPromises();
			expect(trigger.attributes('aria-expanded')).toBe('true');
			await wrapper.setProps(reason === 'disabled' ? { disabled: true } : { items: [] });
			await flushPromises();
			expect(trigger.attributes('aria-expanded')).toBe('false');
			expect(document.querySelector('[role="menu"]')).toBeNull();
			await wrapper.setProps({ items, disabled: false });
			await flushPromises();
			expect(trigger.attributes('aria-expanded')).toBe('false');
			await trigger.trigger('keydown', { key: 'Enter' });
			await flushPromises();
			expect(trigger.attributes('aria-expanded')).toBe('true');
		} finally {
			wrapper.unmount();
		}
	},
);

it('moves an open popup into and out of native fullscreen', async () => {
	const target = document.createElement('div');
	document.body.append(target);
	const wrapper = mount(UiDropdownMenu, {
		props: { items: [{ id: 'one', label: 'One' }] },
		slots: { default: '<button>Menu</button>' },
		attachTo: document.body,
	});
	try {
		await wrapper.get('button').trigger('keydown', { key: 'ArrowDown' });
		await flushPromises();
		const menu = document.querySelector('[role=menu]')!;
		expect(menu).not.toBeNull();
		for (const node of [target, null]) {
			Object.defineProperty(document, 'fullscreenElement', { configurable: true, value: node });
			document.dispatchEvent(new Event('fullscreenchange'));
			await flushPromises();
			expect(target.contains(menu)).toBe(!!node);
			expect(menu.isConnected).toBe(true);
		}
	} finally {
		Reflect.deleteProperty(document, 'fullscreenElement');
		wrapper.unmount();
		target.remove();
	}
});
