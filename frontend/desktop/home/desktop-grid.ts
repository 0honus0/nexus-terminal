import type { LayoutProfile } from '../../platform/viewport/viewport-api.js';

export const desktopRows = 6;

export interface LayoutProfileMetrics {
	readonly columns: number;
	readonly maxWidth: number;
	readonly paddingInline: number;
	readonly margin: number;
	readonly minContentHeight: number;
	readonly maxContentHeight: number;
	readonly aspect: number;
}

/** 桌面网格按公共视口分档选取参数，不决定分档边界。 */
export const LayoutProfiles = {
	compact: {
		columns: 4,
		maxWidth: 420,
		paddingInline: 20,
		margin: 7,
		minContentHeight: 68,
		maxContentHeight: 88,
		aspect: 1.08,
	},
	medium: {
		columns: 6,
		maxWidth: 840,
		paddingInline: 24,
		margin: 8,
		minContentHeight: 84,
		maxContentHeight: 104,
		aspect: 0.98,
	},
	wide: {
		columns: 12,
		maxWidth: 1600,
		paddingInline: 32,
		margin: 8,
		minContentHeight: 84,
		maxContentHeight: 104,
		aspect: 0.98,
	},
} as const satisfies Record<LayoutProfile, LayoutProfileMetrics>;
