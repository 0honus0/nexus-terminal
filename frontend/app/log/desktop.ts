import { h } from 'vue';
import type { BindApplication } from '../../hostapi/app-api.js';
import { Logs } from '@lucide/vue';
import LogApp from './LogApp.vue';
import LogTile from './LogTile.vue';

const bind: BindApplication = (_, register, { host: ctx }) => {
	const { t } = ctx.i18n.global;

	register({
		label: () => t('logViewer.title'),

		description: () => t('logViewer.description'),

		icon: Logs,
		scrollMode: 'content',
		color: 'var(--ui-app-cyan)',

		tile({ size, open }) {
			return h(LogTile, { size, open, history: ctx.history });
		},

		window({ minimized }) {
			return h(LogApp, { minimized, history: ctx.history });
		},
	});
};

export default bind;
