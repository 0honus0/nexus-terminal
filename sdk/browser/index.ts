/// <reference lib="esnext.temporal" preserve="true" />
/// <reference types="web-bluetooth" preserve="true" />

export {
	LogLevelSchema,
	LogParamsSchema,
	type LogLevel,
	type LogParams,
} from '../../frontend/platform/log/log-types.js';

export {
	PluginLogInputSchema,
	type PluginLogApi,
	type PluginLogInput,
} from '../../frontend/plugin/runtime/plugin-log-api.js';

export type {
	PluginBrowserLogApi,
	PluginBrowserLogInput,
	PluginLogMessages,
} from '../../frontend/plugin/runtime/plugin-log-api.js';

export type { PluginScopeApi } from '../../frontend/plugin/runtime/plugin-api.js';

export type { PluginLifecycleApi, PluginLifecycleState } from '../../frontend/platform/lifecycle/page-lifecycle-api.js';

export type { PluginViewApi, PluginViewCloseEvent } from '../../frontend/plugin/runtime/plugin-view-api.js';

export type {
	PluginAppApi,
	PluginTasksApi,
	PluginTaskOptions,
	PluginBackendState,
	PluginContextApi,
	PluginDependencyScopeApi,
	PluginModuleApi,
	PluginSelfApi,
	PluginServicesApi,
	PageBackground,
	PluginApplicationContribution,
	PluginApplicationTileContribution,
	PluginApplicationTileProps,
	PluginComponentContribution,
	PluginComponentProps,
	PluginWindowProps,
	PluginContributions,
} from '../../frontend/plugin/runtime/plugin-context-api.js';

export type {
	AuthLoginActionApi,
	AuthLoginContribution,
	AuthLoginHttpApi,
} from '../../frontend/platform/auth/auth-plugin-api.js';

export {
	PluginStatus,
	type PluginReadiness,
	type PluginReadinessUpdate,
} from '../../frontend/plugin/runtime/plugin-state-types.js';

export type {
	PluginServiceReference,
	PluginServiceSelection,
} from '../../frontend/plugin/runtime/plugin-service-types.js';

export {
	HttpProblemCodeSchema,
	HttpProblemSchema,
	type HttpProblem,
	type HttpProblemCode,
} from '../../frontend/platform/http/http-problem-http-types.js';

export type {
	PluginWindowApi,
	PluginWindowLauncherApi,
	PluginWindowState,
	WindowAction,
	WindowActionsOptions,
	WindowTab,
	WindowTabStatus,
	WindowTabsOptions,
} from '../../frontend/plugin/runtime/plugin-window-api.js';

export { PluginHttpError } from '../../frontend/platform/http/plugin-http-api.js';

export type { PluginHttpClientApi, PluginHttpQueueApi } from '../../frontend/plugin/runtime/plugin-http-client-api.js';

export type {
	PluginStateClientApi,
	PluginStateObserver,
	PluginStateUnconfirmed,
} from '../../frontend/plugin/runtime/plugin-state-client-api.js';

export type { TaskEvent as PluginTaskEvent } from '../../frontend/platform/task/task-api.js';

export type { PluginWsClientApi, PluginWsClientOptions } from '../../frontend/plugin/runtime/plugin-ws-client-api.js';
