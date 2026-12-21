import { PluginBrowserLog, type PluginLogSink } from '../services/plugin-log-api.js';
import { PluginHttpClient } from '../services/plugin-http-client-api.js';
import type { LogApi } from '../../system/log/log-api.js';
import { PluginStateClient, type StateClientSource } from '../services/plugin-state-client-api.js';
import { Tasks } from '../../system/task/task-api.js';
import type { PluginWindowLauncherApi } from '../services/plugin-window-api.js';
import { PluginWsClient } from '../services/plugin-ws-client-api.js';
import type { PluginAppApi } from '../contributions/plugin-context-api.js';

export interface PluginAppServices {
	readonly lifecycle: PluginAppApi['lifecycle'];
	readonly log: Pick<LogApi, 'report'> & PluginLogSink;
	readonly state: StateClientSource;
	readonly windows: {
		bind(pluginId: string, signal: AbortSignal, linked?: boolean): PluginWindowLauncherApi;
	};
}

/** All clients are scoped to one owner and expire with this instance. */
export class PluginApp implements PluginAppApi {
	readonly http: PluginAppApi['http'];
	readonly state: PluginAppApi['state'];
	readonly ws: PluginAppApi['ws'];
	readonly log: PluginAppApi['log'];
	readonly lifecycle: PluginAppApi['lifecycle'];
	readonly tasks: PluginAppApi['tasks'];
	readonly windows: PluginAppApi['windows'];

	constructor(
		id: string,
		signal: AbortSignal,
		{ lifecycle, log, state, windows }: PluginAppServices,
		linked?: boolean,
	) {
		signal.throwIfAborted();
		this.http = new PluginHttpClient(id, signal);
		this.log = new PluginBrowserLog(log, id, signal);
		this.lifecycle = Object.freeze<PluginAppApi['lifecycle']>({
			state: lifecycle.state,

			onResume: (listener, cancellation) => {
				const active = cancellation ? AbortSignal.any([signal, cancellation]) : signal;
				if (active.aborted) return () => {};
				return lifecycle.onResume(async () => {
					if (active.aborted) return;
					try {
						await listener();
					} catch {
						if (!active.aborted)
							log.report({
								source: 'plugin.runtime',
								level: 'error',
								code: 'PLUGIN_LIFECYCLE_RESUME_FAILED',
								pluginId: id,
							});
					}
				}, active);
			},
		});
		this.state = new PluginStateClient(id, signal, state, log);
		this.tasks = new Tasks(signal, (failure) => {
			const background = failure === 'background';
			// Framework failures use host messages rather than the plugin's own dictionary.
			log.report({
				source: id,
				pluginId: id,
				level: 'error',
				code: background ? 'PLUGIN_BACKGROUND_TASK_FAILED' : 'PLUGIN_TASK_LISTENER_FAILED',
				userVisible: background,
			});
		});
		this.ws = new PluginWsClient(id, signal, log);
		this.windows = windows.bind(id, signal, linked);
		signal.throwIfAborted();

		Object.freeze(this);
	}
}
