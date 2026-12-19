import { useStorage } from '@vueuse/core';
import { watchEffect } from 'vue';
import { z } from 'zod';

export const DesktopStyleSchema = z.enum(['pastel', 'glass', 'ceramic', 'cream']);

export type DesktopStyle = z.infer<typeof DesktopStyleSchema>;

const desktopStyleKey = 'nexus.desktop.style';

/** 桌面视觉风格独立保存在本地，不干扰后端偏好契约，并实时同步到根节点属性。 */
export function useDesktopStyle() {
	const style = useStorage<DesktopStyle>(desktopStyleKey, 'pastel', undefined, {
		flush: 'sync',
		writeDefaults: false,
		serializer: {
			read: (raw) => {
				const parsed = DesktopStyleSchema.safeParse(raw);
				return parsed.success ? parsed.data : 'pastel';
			},

			write: (value) => value,
		},
	});

	watchEffect(() => {
		if (typeof document === 'undefined') return;
		document.documentElement.dataset.uiDesktopStyle = style.value;
	});

	return style;
}
