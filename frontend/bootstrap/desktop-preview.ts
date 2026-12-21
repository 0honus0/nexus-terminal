import { readStorage, writeStorage } from '../infra/storage/storage-api.js';
import { z } from 'zod';
import { InstalledPluginSchema } from '../plugin/registry/registry-types.js';

const storageKey = 'nexus.desktop.preview';
const DesktopPreviewSchema = z.strictObject({
	count: z.int().nonnegative(),
	plugins: z.array(
		InstalledPluginSchema.pick({ pluginId: true, icon: true, displayName: true, localizedNames: true }),
	),
});

export type DesktopPreview = z.infer<typeof DesktopPreviewSchema>;

export function readDesktopPreview(): DesktopPreview | undefined {
	try {
		const saved = readStorage('localStorage', storageKey);
		return saved == null ? undefined : DesktopPreviewSchema.parse(JSON.parse(saved));
	} catch {
		return undefined;
	}
}

export function saveDesktopPreview(preview: DesktopPreview): void {
	writeStorage('localStorage', storageKey, JSON.stringify(preview));
}
