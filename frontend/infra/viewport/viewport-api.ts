import { useEventListener } from '@vueuse/core';
import { ref } from 'vue';
import { z } from 'zod';

/** 全项目统一的可用空间分档，不表示设备型号、操作系统或输入方式。宽度单位为 CSS 像素。 */
export const LayoutProfileSchema = z.enum(['compact', 'medium', 'wide']);

export type LayoutProfile = z.infer<typeof LayoutProfileSchema>;

const mediumWidth = 640;

export const compactViewportQuery = `(width < ${mediumWidth}px)`;

export function resolveLayoutProfile(width: number): LayoutProfile {
	if (width >= 1200) return 'wide';
	if (width >= mediumWidth) return 'medium';
	return 'compact';
}

/** 仅补偿可视区域被遮挡的部分。浏览器已缩小布局视口或用户正在缩放时不再裁切。 */
export function useVisibleViewport() {
	const visualViewport = window.visualViewport;
	const viewportTop = ref(0);
	const viewportBottom = ref(0);

	function syncVisibleViewport(): void {
		const unzoomed = visualViewport?.scale === 1 && visualViewport.height > 0;
		const top = unzoomed ? Math.max(0, visualViewport.offsetTop) : 0;
		viewportTop.value = top;
		viewportBottom.value = unzoomed ? Math.max(0, window.innerHeight - visualViewport.height - top) : 0;
	}

	useEventListener(visualViewport, ['resize', 'scroll'], syncVisibleViewport);
	useEventListener(window, 'resize', syncVisibleViewport);
	syncVisibleViewport();

	return { viewportTop, viewportBottom };
}
