<script setup lang="ts">
	import { useElementSize, useEventListener } from '@vueuse/core';
	import { ref, watch } from 'vue';
	import type { LogApi } from '../../platform/log/log-api.js';
	import { useVisibleViewport, type LayoutProfile } from '../../platform/viewport/viewport-api.js';
	import { useOverlayVisibility } from '../../ui/interaction/ui-dismiss-layer-api.js';
	import type { WindowApi } from './window-manager.js';
	import WindowFrame from './WindowFrame.vue';

	const { windows, log, escapeAction, profile } = defineProps<{
		windows: WindowApi;
		profile: LayoutProfile;
		log: Pick<LogApi, 'report'>;
		escapeAction: 'minimize' | 'close';
	}>();
	const layer = ref<HTMLElement>();
	const overlayOpen = useOverlayVisibility();
	const { width, height } = useElementSize(layer);
	watch(
		[width, height, () => profile],
		([w, h, current], [, , previous]) => {
			// 分档可能先于 ResizeObserver 更新。恢复该档的窗口时使用当前布局的实际可用尺寸。
			if (current !== previous && layer.value) {
				windows.resize(layer.value.clientWidth, layer.value.clientHeight, current);
				return;
			}
			windows.resize(w, h, current);
		},
		{ flush: 'post' },
	);
	const { viewportTop, viewportBottom } = useVisibleViewport();

	useEventListener('keydown', (event) => {
		const active = windows.active.value;
		if (!active || event.defaultPrevented || event.key !== 'Escape') return;
		// 浮层自行处理 Escape。普通视图的返回仍由当前窗口分派。
		if (overlayOpen.value) return;
		if (
			!(event.target instanceof HTMLElement) ||
			event.target.closest<HTMLElement>('[data-window-id]')?.dataset.windowId !== String(active.id)
		)
			return;
		event.preventDefault();
		const dismiss = active.dismissLayers?.value.at(-1);
		if (dismiss) dismiss();
		else if (profile === 'compact' && active.maximized) active.maximized = false;
		else if (escapeAction === 'minimize') active.minimized = true;
		else windows.requestClose(active);
	});
</script>

<template>
	<div
		ref="layer"
		class="window-layer"
		:style="{ '--visible-viewport-top': viewportTop + 'px', '--visible-viewport-bottom': viewportBottom + 'px' }"
	>
		<WindowFrame
			v-for="item in windows.items.value"
			:key="item.id"
			:item="item"
			:windows="windows"
			:log="log"
			:blocked="windows.isBlocked(item.application)"
		>
			<template #blocked><slot name="blocked" :application="item.application" /></template>
			<slot :application="item.application" :minimized="item.minimized" />
		</WindowFrame>
	</div>
</template>

<style scoped>
	.window-layer {
		position: fixed;
		inset: env(safe-area-inset-top) env(safe-area-inset-right) env(safe-area-inset-bottom) env(safe-area-inset-left);
		z-index: 20;
		pointer-events: none;
	}
	@media (max-width: 699px) {
		.window-layer {
			inset: var(--visible-viewport-top) 0 var(--visible-viewport-bottom);
		}
	}
</style>
