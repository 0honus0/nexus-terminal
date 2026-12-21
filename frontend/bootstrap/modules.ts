import type { Application } from './application.js';
import { registerPlugins } from '../plugin/loader/plugin-loader-api.js';
import { authMessages } from '../system/auth/auth-api.js';
import { shellMessages } from './app-messages.js';

export function registerModules(app: Application) {
	for (const messages of [shellMessages, authMessages])
		for (const locale of ['en', 'zh'] as const)
			app.context.i18n.global.mergeLocaleMessage(locale, messages[locale]);
	registerPlugins(app);
}
