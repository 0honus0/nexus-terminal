import { inject, provide, shallowRef, watch, type InjectionKey } from 'vue';

export type DismissLayer = () => boolean;

const dismissLayersKey: InjectionKey<(dismiss: DismissLayer) => () => void> = Symbol('dismiss-layers');

export function provideDismissLayers() {
	const layers = shallowRef<readonly DismissLayer[]>([]);
	provide(dismissLayersKey, (dismiss) => {
		layers.value = [...layers.value, dismiss];
		return () => (layers.value = layers.value.filter((layer) => layer !== dismiss));
	});
	return layers;
}

export function useDismissLayer(open: () => boolean, dismiss: DismissLayer): void {
	const register = inject(dismissLayersKey, undefined);
	if (!register) return;
	watch(
		open,
		(visible, _, onCleanup) => {
			if (visible) onCleanup(register(dismiss));
		},
		{ immediate: true, flush: 'sync' },
	);
}
