import { onScopeDispose } from 'vue';
import { SettingsPluginId, SettingsSnapshotSchema } from './settings-http-types.js';
import { SettingsProvider } from './preferences-provider.js';
import type { AppRegistrar } from '../../hostapi/app-api.js';
import { settingsMessages } from './settings-messages-api.js';

export function register(app: AppRegistrar) {
	app.use({
		id: SettingsPluginId,
		messages: settingsMessages,
		desktop: {
			order: 20,

			load: () => import('./desktop.js'),
		},

		register(ctx) {
			ctx.host.preferences.register(new SettingsProvider(ctx.app.http));
		},

		onSession({ host, app }, signal) {
			onScopeDispose(() => host.preferences.disconnect());
			host.preferences.connect((observer) =>
				app.state.subscribe('preferences', SettingsSnapshotSchema, observer, signal),
			);
		},
	});
}
