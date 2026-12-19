import { contributionPluginId } from '../../plugin/runtime/plugin-browser-api.js';
import { PluginStatus } from '../../plugin/runtime/plugin-state-types.js';
import type { PluginStatuses } from '../../plugin/runtime/plugin-status-api.js';
import type { DesktopApi } from '../desktop/desktop-api.js';

/** 调用前已确认安装清单。依赖受阻和停用保留偏好，只有确认删除的入口才清除偏好。 */
export function pruneDesktopPlugins(
	desktop: Pick<DesktopApi, 'pruneTiles'>,
	statuses: PluginStatuses,
	keys: ReadonlySet<string>,
): void {
	desktop.pruneTiles((key) => {
		const pluginId = contributionPluginId(key);
		if (!pluginId) return;
		const info = statuses.get(pluginId);
		if (!info) return 'uninstalled';
		if (info.status === PluginStatus.Blocked) return 'disabled';
		if (keys.has(key)) return;
		if (info.status === PluginStatus.Disabled) return 'disabled';
		if (info.activated) return 'uninstalled';
	});
}
