import type { PluginWindowLauncherApi } from '../../plugin/runtime/plugin-window-api.js';
import { CodedError } from '../../platform/errors/error-api.js';

/** 浏览器插件先取得作用域绑定，桌面挂载后交付真正的窗口入口。 */
export class WindowLauncher {
	#open: ((key: string) => boolean) | undefined;

	attach(open: (key: string) => boolean): () => void {
		this.#open = open;
		return () => {
			if (this.#open === open) this.#open = undefined;
		};
	}

	bind(pluginId: string, signal: AbortSignal): PluginWindowLauncherApi {
		return new PluginWindowLauncher(pluginId, signal, (key) => this.#open?.(key) ?? false);
	}
}

class PluginWindowLauncher implements PluginWindowLauncherApi {
	readonly #pluginId: string;
	readonly #signal: AbortSignal;
	readonly #open: (key: string) => boolean;

	constructor(pluginId: string, signal: AbortSignal, open: (key: string) => boolean) {
		this.#pluginId = pluginId;
		this.#signal = signal;
		this.#open = open;
		Object.freeze(this);
	}

	readonly open = (applicationId: string): void => {
		this.#signal.throwIfAborted();
		if (!this.#open(`${this.#pluginId}:applications:${applicationId}`))
			throw new CodedError('PLUGIN_APPLICATION_UNAVAILABLE');
	};
}
