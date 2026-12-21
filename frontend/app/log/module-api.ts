import type { AppRegistrar } from '../../hostapi/app-api.js';
import { logViewerMessages } from './log-messages-api.js';

export function register(app: AppRegistrar) {
	app.use({
		id: '@nexus-terminal/log',
		messages: { zh: { logViewer: logViewerMessages.zh }, en: { logViewer: logViewerMessages.en } },
		desktop: {
			order: 30,

			load: () => import('./desktop.js'),
		},
	});
}
