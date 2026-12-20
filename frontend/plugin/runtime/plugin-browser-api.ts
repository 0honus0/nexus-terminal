import type { PluginWindowLauncherApi } from '../../shell/window/window-plugin-api.js';
import type { PluginLifecycleApi } from '../../shell/startup/app-lifecycle-api.js';
import type { PluginHttpClientApi } from './plugin-http-client-api.js';
import type { PluginStateClientApi } from './plugin-state-client-api.js';
import type { TaskOptions, TasksApi } from '../../platform/task/task-api.js';
import type { PluginViewApi } from './plugin-view-api.js';
import type { PluginWsClientApi } from './plugin-ws-client-api.js';
import type { PluginBrowserLogApi } from './plugin-log-api.js';
import type { PluginContributions } from './plugin-contribution-api.js';
import type { PluginScopeApi } from './plugin-api.js';
import type { DeclaredServiceReference, SelectedServices, ServiceRegistration } from './plugin-service-types.js';
import type { PluginStatus, PluginReadiness, PluginReadinessUpdate, PluginRuntimeInfo } from './plugin-state-types.js';

export { PluginScope } from './plugin-api.js';

export { buildPluginDependencyGraph } from './plugin-dependencies.js';

export { resolveApplicationLabel } from './plugin-contribution-api.js';

export { resolvePluginIcon, resolvePluginIconAppearance, type PluginIconAppearance } from './plugin-icons.js';

export { PluginRuntime, type BrowserPluginTarget } from './plugin-runtime-api.js';

export { contributionPluginId } from './plugin-contributions.js';

export type { PluginComponentEntry, PluginContributionList, PluginThemeEntry } from './plugin-contributions.js';

export type PluginTasksApi = TasksApi<PluginViewApi>;

export type PluginTaskOptions = TaskOptions<PluginViewApi>;

/** 浏览器宿主为插件实例装配的能力。 */
export interface PluginAppApi {
	readonly http: PluginHttpClientApi;
	readonly lifecycle: PluginLifecycleApi;
	readonly log: PluginBrowserLogApi;
	readonly state: PluginStateClientApi;
	readonly tasks: PluginTasksApi;
	readonly ws: PluginWsClientApi;
	readonly windows: PluginWindowLauncherApi;
}

/** 插件通过 Browser SDK 按包名和服务名扩充此接口。 */
export interface PluginServicesApi {}

export type PluginBackendState = Pick<PluginRuntimeInfo, 'runtime' | 'readiness'>;

export interface PluginSelfApi {
	readonly id: string;
	/** 仅当前实例可读，随激活、依赖和就绪信息更新。 */
	readonly status: PluginStatus;
	readonly backend: PluginBackendState | null;
	readonly readiness: {
		readonly value: PluginReadiness;
		set(update: PluginReadinessUpdate): void;
	};
}

interface PluginServiceScopeApi extends PluginScopeApi {
	provide(...registration: ServiceRegistration<PluginServicesApi>): () => void;
}

export interface PluginDependencyScopeApi<Services = Record<string, unknown>> extends PluginServiceScopeApi {
	readonly plugin: Readonly<Services>;
}

type Cleanup = Parameters<PluginScopeApi['onDispose']>[0];

/** 浏览器插件运行时交给 activate 的上下文。 */
export interface PluginContextApi extends PluginServiceScopeApi {
	readonly app: PluginAppApi;
	readonly self: PluginSelfApi;

	/** 激活期间声明贡献。入口执行成功后由宿主发布，停用时自动撤销。 */
	contribute(contributions: PluginContributions): void;

	/** 选取 dependsOn 或 optionalServices 声明的服务。整组可用时绑定，任一撤销时释放该作用域。 */
	use<const Selection extends Readonly<Record<string, DeclaredServiceReference<PluginServicesApi>>>>(
		services: Selection,
		setup: (
			scope: PluginDependencyScopeApi<SelectedServices<PluginServicesApi, Selection>>,
		) => void | Cleanup | Promise<void | Cleanup>,
	): () => void;
}

/** 浏览器插件入口。每次启用注入新作用域并重新执行 activate。 */
export interface PluginModuleApi {
	/** 可选的入口样式 URL。运行时负责挂载，并在激活失败或停用时移除。 */
	readonly stylesheet?: string;
	activate(context: PluginContextApi): void | Promise<void>;

	/** 仅对成功激活的实例执行。调用时对应的信号已取消。 */
	deactivate?(context: PluginContextApi): void | Promise<void>;
}
