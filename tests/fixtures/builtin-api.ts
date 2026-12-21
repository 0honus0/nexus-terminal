import { BackupPluginId } from '../../frontend/app/backup/backup-types.js';
import { SettingsPluginId } from '../../frontend/app/settings/settings-http-types.js';
import {
	MarketplacePluginId,
	MarketplaceCleanupTopic as cleanup,
	MarketplaceInventoryTopic as inventory,
	MarketplaceOperationsTopic as operations,
} from '../../frontend/app/marketplace/marketplace-types.js';

// Browser fixtures observe wire paths and topics, outside the scoped SDK.
export const backupBase = `/api/plugins/${encodeURIComponent(BackupPluginId)}`;

const settingsRoot = `/api/plugins/${encodeURIComponent(SettingsPluginId)}`;

export const settingsBase = settingsRoot + '/preferences';

export const settingsLayoutPath = settingsRoot + '/layout';

export const settingsPinsPath = settingsRoot + '/pins';

export const SettingsTopic = { pluginId: SettingsPluginId, name: 'preferences' };

export const installedPluginsPath = `/api/plugins/${encodeURIComponent(MarketplacePluginId)}/manager/plugins`;

export const MarketplaceInventoryTopic = { pluginId: MarketplacePluginId, name: inventory };

export const MarketplaceCleanupTopic = { pluginId: MarketplacePluginId, name: cleanup };

export const MarketplaceOperationsTopic = { pluginId: MarketplacePluginId, name: operations };
