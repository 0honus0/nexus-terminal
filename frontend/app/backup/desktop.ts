import { h } from 'vue';
import type { BindApplication } from '../../hostapi/app-api.js';
import { Archive } from '@lucide/vue';
import { WindowTitlebarHeights } from '../../system/preferences/settings-types.js';
import BackupApp from './BackupApp.vue';
import BackupTile from './BackupTile.vue';
import { BackupApi } from './backup-service.js';

const bind: BindApplication = (_, register, { host: ctx, app }) => {
	const { t } = ctx.i18n.global;
	const settings = ctx.preferences.value;
	const api = new BackupApi(app.http);

	register({
		label: () => t('backup.title'),

		description: () => t('backup.description'),

		icon: Archive,
		color: 'var(--ui-app-amber)',

		get size() {
			return { width: 720, height: 486 + WindowTitlebarHeights[settings.value.windowTitlebarSize] };
		},

		tile({ size, open }) {
			return h(BackupTile, { size, open });
		},

		window() {
			return h(BackupApp, { api, log: app.log, state: app.state });
		},
	});
};

export default bind;
