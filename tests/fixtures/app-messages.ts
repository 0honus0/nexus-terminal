import { backupMessages } from '../../frontend/app/backup/backup-messages-api.js';
import { logViewerMessages } from '../../frontend/app/log/log-messages-api.js';
import { marketplaceMessages } from '../../frontend/app/marketplace/marketplace-messages-api.js';
import { settingsMessages } from '../../frontend/app/settings/settings-messages-api.js';

import { shellMessages } from '../../frontend/bootstrap/app-messages.js';

function messages(locale: keyof typeof shellMessages) {
	return {
		...shellMessages[locale],
		backup: backupMessages[locale].backup,
		logViewer: logViewerMessages[locale],
		marketplace: marketplaceMessages[locale].marketplace,
		settings: settingsMessages[locale].settings,
		notices: {
			...shellMessages[locale].notices,
			...backupMessages[locale].notices,
			...marketplaceMessages[locale].notices,
			...settingsMessages[locale].notices,
		},
	};
}

export const appMessages = { en: messages('en'), zh: messages('zh') };
