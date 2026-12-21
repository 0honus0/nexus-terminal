import { toValue, type Component, type MaybeRef, type MaybeRefOrGetter } from 'vue';
import { z } from 'zod';
import type { AuthLoginContribution } from '../../system/auth/auth-plugin-api.js';
import type { UiTheme } from '../../ui/theme/ui-theme-types.js';
import type { PluginWindowApi, PluginWindowLauncherApi } from '../services/plugin-window-api.js';
import type { PluginLifecycleApi } from '../../infra/lifecycle/page-lifecycle-api.js';
import type { PluginHttpClientApi } from '../services/plugin-http-client-api.js';
import type { PluginStateClientApi } from '../services/plugin-state-client-api.js';
import type { TaskOptions, TasksApi } from '../../system/task/task-api.js';
import type { PluginViewApi } from '../services/plugin-view-api.js';
import type { PluginWsClientApi } from '../services/plugin-ws-client-api.js';
import type { PluginBrowserLogApi } from '../services/plugin-log-api.js';

import type { PluginScopeApi } from '../services/plugin-api.js';
import type {
	DeclaredServiceReference,
	SelectedServices,
	ServiceRegistration,
} from '../services/plugin-service-types.js';
import type {
	PluginStatus,
	PluginReadiness,
	PluginReadinessUpdate,
	PluginRuntimeInfo,
} from '../services/plugin-state-types.js';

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

export interface PluginComponentProps {
	readonly context: PluginContextApi;
	/** 每次组件挂载有独立的信号与资源清理，切换应用视图时仍保留插件实例。 */
	readonly view: PluginViewApi;
}

export interface PluginWindowProps extends PluginComponentProps {
	readonly view: PluginWindowApi;
}

export interface PluginComponentContribution {
	/** 在当前插件的同类贡献内唯一。宿主负责附加插件身份。 */
	readonly id: string;
	readonly label: MaybeRefOrGetter<string>;
	readonly component: Component<PluginComponentProps>;
}

export interface PluginApplicationTileProps extends PluginComponentProps {
	readonly size: { readonly columns: number; readonly rows: number };
	open(): void;
}

export interface PluginApplicationTileContribution {
	readonly component: Component<PluginApplicationTileProps>;
	/** 默认在 1×1 显示宿主启动图标。 */
	readonly showAtIconSize?: boolean;
}

export const PageBackgroundSchema = z.union([
	z.enum(['inherit', 'solid']),
	z.strictObject({ custom: z.string().trim().min(1) }).readonly(),
]);

export type PageBackground = z.infer<typeof PageBackgroundSchema>;

export interface PluginApplicationContribution extends Omit<PluginComponentContribution, 'component' | 'label'> {
	/** 函数形式可使用宿主当前语言。未提供语言时返回默认名称。 */
	readonly label: MaybeRef<string> | ((locale?: string) => string);
	readonly component: Component<PluginWindowProps> | Component<PluginComponentProps>;
	/** 提前读取首个窗口所需的模块。与组件加载器共用请求，随插件实例失效。 */
	preload?(): Promise<unknown>;
	/** 应用启动入口与窗口标题共用的图标。 */
	readonly icon?: Component;
	readonly multipleWindows?: boolean;
	readonly tile?: PluginApplicationTileContribution;
	readonly defaultWindowSize?: { readonly width: number; readonly height: number };
	/** 默认跟随桌面壁纸和主题。solid 使用主题底色，custom 接受单个 CSS background 值。 */
	readonly pageBackground?: PageBackground;
	readonly scrollMode?: 'content' | 'window';
	readonly scrollbarGutter?: 'auto' | 'stable';
}

/** 桌面、窗口和管理入口使用同一个贡献名称。 */
export function resolveApplicationLabel(label: PluginApplicationContribution['label'], locale: string): string {
	return typeof label === 'function' ? label(locale) : toValue(label);
}

export interface PluginContributions {
	readonly applications?: readonly PluginApplicationContribution[];
	readonly widgets?: readonly PluginComponentContribution[];
	readonly login?: readonly AuthLoginContribution[];
	readonly themes?: readonly UiTheme[];
}
