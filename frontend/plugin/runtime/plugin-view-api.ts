import type { PluginScopeApi } from './plugin-api.js';

export interface PluginViewCloseEvent {
	readonly signal: AbortSignal;
	readonly defaultPrevented: boolean;
	preventDefault(): void;
}

/** 关闭检查属于本次挂载。停用插件或退出会话时，宿主可以直接撤销视图。 */
export interface PluginViewApi extends PluginScopeApi {
	onBeforeClose(check: (event: PluginViewCloseEvent) => void | Promise<void>): () => void;
	requestClose(): Promise<boolean>;
}
