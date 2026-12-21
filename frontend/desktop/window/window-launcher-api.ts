import type { PluginWindowLauncherApi } from '../../plugin/services/plugin-window-api.js';
import { CodedError } from '../../infra/errors/error-api.js';

export function builtinWindowKey(id: string) {
	return `builtin:${id}` as const;
}

/** 浏览器插件先取得作用域绑定，桌面挂载后交付真正的窗口入口。 */
export class WindowLauncher {
	#open: ((key: string) => boolean) | undefined;

	attach(open: (key: string) => boolean): () => void {
		this.#open = open;
		return () => {
			if (this.#open === open) this.#open = undefined;
		};
	}

	bind(pluginId: string, signal: AbortSignal, linked = false): PluginWindowLauncherApi {
		return new PluginWindowLauncher(signal, (requested) => {
			if (linked && requested !== pluginId) return false;
			const key = linked ? builtinWindowKey(pluginId) : `${pluginId}:applications:${requested}`;
			return this.#open?.(key) ?? false;
		});
	}
}

class PluginWindowLauncher implements PluginWindowLauncherApi {
	readonly #signal: AbortSignal;
	readonly #open: (key: string) => boolean;

	constructor(signal: AbortSignal, open: (key: string) => boolean) {
		this.#signal = signal;
		this.#open = open;
		Object.freeze(this);
	}

	readonly open = (applicationId: string): void => {
		this.#signal.throwIfAborted();
		if (!this.#open(applicationId)) throw new CodedError('PLUGIN_APPLICATION_UNAVAILABLE');
	};
}
