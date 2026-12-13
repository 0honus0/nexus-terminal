import { useEventListener } from '@vueuse/core';
import { ref } from 'vue';
import { z } from 'zod';

/** 全项目统一的可用空间分档，不表示设备型号、操作系统或输入方式。宽度单位为 CSS 像素。 */
export const LayoutProfileSchema = z.enum(['compact', 'medium', 'wide']);

export type LayoutProfile = z.infer<typeof LayoutProfileSchema>;

export const desktopRows = 6;

export interface LayoutProfileMetrics {
	readonly minWidth: number;
	readonly columns: number;
	readonly maxWidth: number;
	readonly paddingInline: number;
	readonly margin: number;
	readonly minContentHeight: number;
	readonly maxContentHeight: number;
	readonly aspect: number;
}

/** 分档阈值与桌面网格尺度只在此维护；触摸/鼠标按实际 PointerEvent 判断，不从尺寸推断。 */
export const LayoutProfiles = {
	compact: {
		minWidth: 0,
		columns: 4,
		maxWidth: 420,
		paddingInline: 20,
		margin: 7,
		minContentHeight: 68,
		maxContentHeight: 88,
		aspect: 1.08,
	},
	medium: {
		minWidth: 640,
		columns: 6,
		maxWidth: 840,
		paddingInline: 24,
		margin: 8,
		minContentHeight: 84,
		maxContentHeight: 104,
		aspect: 0.98,
	},
	wide: {
		minWidth: 1200,
		columns: 12,
		maxWidth: 1600,
		paddingInline: 32,
		margin: 8,
		minContentHeight: 84,
		maxContentHeight: 104,
		aspect: 0.98,
	},
} as const satisfies Record<LayoutProfile, LayoutProfileMetrics>;

export function resolveLayoutProfile(width: number): LayoutProfile {
	if (width >= LayoutProfiles.wide.minWidth) return 'wide';
	if (width >= LayoutProfiles.medium.minWidth) return 'medium';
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
