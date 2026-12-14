import type { PluginContributionList, PluginLoginEntry } from '../../plugin/runtime/plugin-browser-api.js';
import type { AuthState } from './auth-http-types.js';

export interface PluginLoginMethod {
	readonly entry: PluginLoginEntry;
	readonly baseURL: string;
}

/** 登录页和回跳只接受服务端列出且由同一插件当前实例提供的方法。 */
export function pluginLoginMethods(
	session: AuthState | undefined,
	contributions: PluginContributionList['value'],
	pending = false,
): { key: string; button?: PluginLoginMethod }[] {
	if (!session?.initialized) return [];
	return session.methods.flatMap(({ pluginId, id, baseURL }) => {
		if (pluginId === null || session.methods.filter((other) => other.id === id).length !== 1) return [];
		const matches = contributions.filter(
			(entry): entry is PluginLoginEntry =>
				entry.kind === 'login' &&
				entry.id === id &&
				entry.context.self.id === pluginId &&
				!entry.lifetime.signal.aborted,
		);
		const entry = matches.length === 1 ? matches[0] : undefined;
		if (!entry && (!pending || session.account)) return [];
		return [{ key: `${pluginId}:${id}`, button: entry ? { entry, baseURL } : undefined }];
	});
}
