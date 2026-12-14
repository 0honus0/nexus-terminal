import { createSharedComposable, useEventListener, useScreenSafeArea } from '@vueuse/core';
import { computed, onScopeDispose, shallowRef, watch, type Ref } from 'vue';
import { useDismissLayer } from './ui-dismiss-layer-api.js';

/** 所有传送层跟随原生全屏节点，切换时原地移动，保留选项与表单。 */
export const useOverlayTarget = createSharedComposable(() => {
	const target = shallowRef<HTMLElement>();

	function update() {
		const element = document.fullscreenElement;
		target.value = element instanceof HTMLElement ? element : undefined;
	}

	update();
	useEventListener(document, 'fullscreenchange', update);
	return target;
});

const useCollisionPadding = createSharedComposable(() => {
	const insets = useScreenSafeArea();

	function edge(value: string) {
		return Math.max(12, Number.parseFloat(value) || 0);
	}

	return computed(() => ({
		top: edge(insets.top.value),
		right: edge(insets.right.value),
		bottom: edge(insets.bottom.value),
		left: edge(insets.left.value),
	}));
});

interface TransientOverlay {
	dismiss(): void;
}
let active: TransientOverlay | undefined;

/** 本体共享 UI 实例内仅保留一个临时弹层；模态弹窗仍由 Reka 维护嵌套与焦点栈。 */
export function dismissTransientOverlay() {
	active?.dismiss();
}

export function useTransientOverlay(open: Ref<boolean>, disabled?: Readonly<Ref<boolean>>) {
	let restoreFocus = true;
	const overlay: TransientOverlay = {
		dismiss() {
			restoreFocus = false;
			open.value = false;
		},
	};
	watch(
		[open, () => disabled?.value ?? false],
		([value, unavailable]) => {
			if (value && unavailable) {
				overlay.dismiss();
				return;
			}
			if (value) {
				if (active !== overlay) active?.dismiss();
				restoreFocus = true;
				active = overlay;
			} else if (active === overlay) active = undefined;
		},
		{ immediate: true, flush: 'sync' },
	);
	useDismissLayer(
		() => open.value && !disabled?.value,
		() => {
			open.value = false;
			return true;
		},
		'overlay',
	);
	onScopeDispose(() => {
		if (active === overlay) active = undefined;
	});
	return {
		target: useOverlayTarget(),
		collisionPadding: useCollisionPadding(),

		interactOutside() {
			restoreFocus = false;
		},

		closeAutoFocus(event: Event) {
			if (!restoreFocus) event.preventDefault();
		},

		/** 先收起菜单并把焦点交回触发器，再执行动作；新弹窗接管焦点后，旧菜单不能抢回。 */
		select(trigger: HTMLElement | SVGElement | null | undefined, action: () => void) {
			overlay.dismiss();
			trigger?.focus({ preventScroll: true });
			action();
		},
	};
}
