import { z } from 'zod';
import { MarketplacePluginSchema } from '../../app/marketplace/marketplace-types.js';

const storageKey = 'nexus.desktop.preview';
const DesktopPreviewSchema = z.strictObject({
	count: z.int().nonnegative(),
	plugins: z.array(
		MarketplacePluginSchema.pick({ pluginId: true, icon: true, displayName: true, localizedNames: true }),
	),
});

export type DesktopPreview = z.infer<typeof DesktopPreviewSchema>;

export function readDesktopPreview(): DesktopPreview | undefined {
	try {
		const saved = localStorage.getItem(storageKey);
		return saved === null ? undefined : DesktopPreviewSchema.parse(JSON.parse(saved));
	} catch {
		return undefined;
	}
}

export function saveDesktopPreview(preview: DesktopPreview): void {
	try {
		localStorage.setItem(storageKey, JSON.stringify(preview));
	} catch {
		// 浏览器禁止存储时仍可按正常流程进入桌面。
	}
}
