import { computed, inject, provide, shallowRef, watch, type InjectionKey, type Ref } from 'vue';

export type DismissLayer = () => boolean;

const dismissLayersKey: InjectionKey<(dismiss: DismissLayer) => () => void> = Symbol('dismiss-layers');

const overlayCountKey: InjectionKey<Ref<number>> = Symbol('overlay-count');

/** 桌面和窗口共享浮层可见性，各自保留返回栈。普通详情页不拦截浮层的键盘操作。 */
export function useOverlayVisibility() {
	const count = inject(overlayCountKey, undefined) ?? shallowRef(0);
	provide(overlayCountKey, count);
	return computed(() => count.value > 0);
}

export function provideDismissLayers() {
	const layers = shallowRef<readonly DismissLayer[]>([]);
	provide(dismissLayersKey, (dismiss) => {
		layers.value = [...layers.value, dismiss];
		return () => (layers.value = layers.value.filter((layer) => layer !== dismiss));
	});
	return layers;
}

export function useDismissLayer(open: () => boolean, dismiss: DismissLayer, kind: 'view' | 'overlay' = 'view'): void {
	const register = inject(dismissLayersKey, undefined);
	const count = kind === 'overlay' ? inject(overlayCountKey, undefined) : undefined;
	if (!register && !count) return;
	watch(
		open,
		(visible, _, onCleanup) => {
			if (!visible) return;
			const remove = register?.(dismiss);
			if (count) count.value++;
			onCleanup(() => {
				remove?.();
				if (count) count.value--;
			});
		},
		{ immediate: true, flush: 'sync' },
	);
}
