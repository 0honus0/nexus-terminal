import { BackupPluginId } from './backup-types.js';
import type { AppRegistrar } from '../../hostapi/app-api.js';
import { backupMessages } from './backup-messages-api.js';

export function register(app: AppRegistrar) {
	app.use({
		id: BackupPluginId,
		messages: backupMessages,
		desktop: {
			order: 40,

			load: () => import('./desktop.js'),
		},
	});
}
