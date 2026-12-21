import { h } from 'vue';
import type { BindApplication } from '../../hostapi/app-api.js';
import { Settings } from '@lucide/vue';
import { WindowTitlebarHeights } from '../../system/preferences/settings-types.js';
import SettingsApp from './SettingsApp.vue';
import SettingsTile from './SettingsTile.vue';

const bind: BindApplication = (_, register, { host: ctx, app }) => {
	const { t } = ctx.i18n.global;
	const settings = ctx.preferences.value;

	register({
		label: () => t('settings.title'),

		description: () => t('settings.description'),

		icon: Settings,
		color: 'var(--ui-app-violet)',
		minWidth: 400,
		scrollMode: 'content',

		get size() {
			return { width: 820, height: 524 + WindowTitlebarHeights[settings.value.windowTitlebarSize] };
		},

		tile({ size, open }) {
			return h(SettingsTile, { size, open, theme: settings.value.theme });
		},

		window({ minimized }) {
			return h(SettingsApp, {
				preferences: ctx.preferences,
				auth: ctx.auth,
				log: app.log,
				minimized,
				signingOut: ctx.session.signingOut.value,

				onLogout: () => ctx.session.logout(),

				previewSpeed: ctx.previewSpeed.value,

				'onUpdate:previewSpeed': (value: number | undefined) => {
					ctx.previewSpeed.value = value;
				},
			});
		},
	});
};

export default bind;
