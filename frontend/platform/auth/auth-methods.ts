import type { AuthLoginEntry } from './auth-plugin-api.js';
import type { AuthState } from './auth-http-types.js';

export interface PluginLoginMethod {
	readonly entry: AuthLoginEntry;
	readonly baseURL: string;
}

/** 登录页和回跳只接受服务端列出且由同一插件当前实例提供的方法。 */
export function pluginLoginMethods(
	session: AuthState | undefined,
	entries: readonly AuthLoginEntry[],
	pending = false,
): { key: string; button?: PluginLoginMethod }[] {
	if (!session?.initialized) return [];
	return session.methods.flatMap(({ pluginId, id, baseURL }) => {
		if (pluginId === null || session.methods.filter((other) => other.id === id).length !== 1) return [];
		const matches = entries.filter(
			(entry) => entry.id === id && entry.pluginId === pluginId && !entry.signal.aborted,
		);
		const entry = matches.length === 1 ? matches[0] : undefined;
		if (!entry && (!pending || session.account)) return [];
		return [{ key: `${pluginId}:${id}`, button: entry ? { entry, baseURL } : undefined }];
	});
}
