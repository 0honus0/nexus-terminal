import { createApp } from 'vue';
import { appContextKey } from './context.js';
import { Application } from './application.js';
import { registerModules } from './modules.js';
import AppView from './App.vue';
import './app.css';

const app = new Application();
const vue = createApp(AppView);
const { i18n, auth, log } = app.context;
try {
	registerModules(app);
	vue.provide(appContextKey, app.context);
	vue.use(i18n);
	vue.onUnmount(() => {
		void app.close().catch(() => log.report({ source: 'app', level: 'error', code: 'APP_CLOSE_FAILED' }));
	});
	vue.mount('#app');
	import.meta.hot?.dispose(() => vue.unmount());
	void app.start().catch((cause) => auth.reportFailure(cause));
} catch (cause) {
	void app.close().catch(() => log.report({ source: 'app', level: 'error', code: 'APP_CLOSE_FAILED' }));
	throw cause;
}
