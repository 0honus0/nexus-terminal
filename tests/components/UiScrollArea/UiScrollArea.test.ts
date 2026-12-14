import { expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import { h } from 'vue';
import UiScrollArea from '../../../frontend/ui/components/UiScrollArea.vue';

it('preserves the existing element, focus target and native scroll listener with asChild', () => {
	const onScroll = vi.fn();
	const wrapper = mount(UiScrollArea, {
		props: { asChild: true, gutter: 'stable' },
		attrs: { class: 'existing-list', onScroll },
		slots: { default: () => h('section', { tabindex: 0, 'aria-label': 'Entries' }, 'Content') },
		attachTo: document.body,
	});
	expect(wrapper.element.tagName).toBe('SECTION');
	expect(wrapper.element.children).toHaveLength(0);
	expect(wrapper.attributes('aria-label')).toBe('Entries');
	expect(wrapper.classes()).toContain('existing-list');
	const scrollTo = vi.fn();
	Object.defineProperty(wrapper.element, 'scrollTo', { value: scrollTo });
	wrapper.vm.focus({ preventScroll: true });
	wrapper.vm.scrollTop();
	expect(scrollTo).toHaveBeenCalledExactlyOnceWith({ top: 0 });
	expect(document.activeElement).toBe(wrapper.element);
	wrapper.element.dispatchEvent(new Event('scroll'));
	expect(onScroll).toHaveBeenCalledOnce();
	wrapper.unmount();
});

it.each(['auto', 'hidden'] as const)('targets the actual scroll node with scrollbar=%s', (scrollbar) => {
	const wrapper = mount(UiScrollArea, {
		attachTo: document.body,
		props: { scrollbar, contentClass: 'window-content' },
		attrs: { tabindex: 0 },
	});
	try {
		expect(wrapper.find('.window-content[data-ui-scroll-content]').exists()).toBe(scrollbar === 'auto');
		const viewport = scrollbar === 'auto' ? wrapper.get('[data-ui-scroll-viewport]').element : wrapper.element;
		const scrollTo = vi.fn();
		Object.defineProperty(viewport, 'scrollTo', { value: scrollTo });
		wrapper.vm.focus();
		expect(document.activeElement).toBe(viewport);
		wrapper.vm.scrollTop();
		expect(scrollTo).toHaveBeenCalledExactlyOnceWith({ top: 0 });
	} finally {
		wrapper.unmount();
	}
});
