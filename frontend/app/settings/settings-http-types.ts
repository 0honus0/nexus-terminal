import { z } from 'zod';
import { DockPinsSchema, SettingsPluginId } from './settings-types.js';

export { SettingsSnapshotSchema } from './settings-types.js';

export const settingsPath = '/preferences';

export const settingsBase = `/api/plugins/${encodeURIComponent(SettingsPluginId)}${settingsPath}`;

export const settingsLayoutPath = settingsBase + '/layout';

export const settingsPinsPath = settingsBase + '/pins';

export { DesktopLayoutSnapshotSchema } from '../../shell/layout/desktop-layout-types.js';

export const DockPinsChangeSchema = z.strictObject({ keys: DockPinsSchema.min(1), pinned: z.boolean() });
