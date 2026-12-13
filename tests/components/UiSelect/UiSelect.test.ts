import { afterAll, expect, it, vi } from 'vitest';
import { mount, flushPromises } from '@vue/test-utils';
import { h } from 'vue';
import UiSelect from '../../../frontend/ui/components/UiSelect.vue';

vi.stubGlobal(
	'ResizeObserver',
	class {
		observe() {}

		unobserve() {}

		disconnect() {}
	},
);
afterAll(() => vi.unstubAllGlobals());

it('switches between adjacent selectors without locking the page or keeping both menus open', async () => {
	const options = [
		{ value: 'all', label: 'All' },
		{ value: 'one', label: 'One' },
	];
	const wrapper = mount(
		{
			render: () =>
				h('div', [
					h(UiSelect, { options, modelValue: 'all' }),
					h(UiSelect, { options, modelValue: 'all', textAlign: 'center', appearance: 'filled' }),
				]),
		},
		{ attachTo: document.body },
	);
	const observedLabels: string[][] = [];
	const observer = new MutationObserver(() =>
		observedLabels.push(wrapper.findAll('.ui-select__value').map((value) => value.text())),
	);
	observer.observe(wrapper.element, { childList: true, characterData: true, subtree: true });
	try {
		const triggers = wrapper.findAll('[data-ui="select"]');
		expect(triggers.map((trigger) => trigger.attributes('data-text-align'))).toEqual(['start', 'center']);
		for (const trigger of triggers)
			Object.defineProperty(trigger.element, 'hasPointerCapture', { value: () => false });
		await triggers[0].trigger('keydown', { key: 'ArrowDown' });
		await flushPromises();
		expect(triggers[0].attributes('aria-expanded')).toBe('true');
		expect(document.querySelector('[role="listbox"]')?.getAttribute('data-text-align')).toBe('start');
		expect(document.body.style.pointerEvents).not.toBe('none');
		expect(document.body.style.overflow).not.toBe('hidden');
		await new Promise((resolve) => setTimeout(resolve, 10));
		triggers[1].element.dispatchEvent(
			new PointerEvent('pointerdown', { bubbles: true, button: 0, pointerType: 'mouse' }),
		);
		await flushPromises();
		expect(triggers[0].attributes('aria-expanded')).toBe('false');
		expect(triggers[1].attributes('aria-expanded')).toBe('true');
		const menus = document.querySelectorAll('[role="listbox"]');
		expect(menus).toHaveLength(1);
		expect(menus[0].getAttribute('data-text-align')).toBe('center');
		expect(menus[0].getAttribute('data-appearance')).toBe('filled');
		expect(menus[0].querySelector('[data-state="checked"] .ui-select-option__indicator')).not.toBeNull();
		expect(observedLabels.length).toBeGreaterThan(0);
		expect(observedLabels.every((labels) => labels.length === 2 && labels.every((label) => label === 'All'))).toBe(
			true,
		);
	} finally {
		observer.disconnect();
		wrapper.unmount();
	}
});

it.each(['disabled', 'empty'] as const)(
	'closes an open selector when it becomes %s and does not reopen on recovery',
	async (reason) => {
		const options = [
			{ value: 'all', label: 'All' },
			{ value: 'one', label: 'One' },
		];
		const wrapper = mount(UiSelect, { props: { options, modelValue: 'all' }, attachTo: document.body });
		try {
			const trigger = wrapper.get('[data-ui="select"]');
			await trigger.trigger('keydown', { key: 'ArrowDown' });
			await flushPromises();
			expect(trigger.attributes('aria-expanded')).toBe('true');
			await wrapper.setProps(reason === 'disabled' ? { disabled: true } : { options: [] });
			await flushPromises();
			expect(trigger.attributes('aria-expanded')).toBe('false');
			expect(document.querySelector('[role="listbox"]')).toBeNull();
			await wrapper.setProps({ options, disabled: false });
			await flushPromises();
			expect(trigger.attributes('aria-expanded')).toBe('false');
			expect(trigger.text()).toBe('All');
			await trigger.trigger('keydown', { key: 'ArrowDown' });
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
	const wrapper = mount(UiSelect, {
		props: { options: [{ value: 'one', label: 'One' }], modelValue: 'one' },
		attachTo: document.body,
	});
	try {
		await wrapper.get('button').trigger('keydown', { key: 'ArrowDown' });
		await flushPromises();
		const menu = document.querySelector('[role=listbox]')!;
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
