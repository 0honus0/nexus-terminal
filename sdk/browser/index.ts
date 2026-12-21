/// <reference lib="esnext.temporal" preserve="true" />
/// <reference types="web-bluetooth" preserve="true" />

export { LogLevelSchema, LogParamsSchema, type LogLevel, type LogParams } from '../../frontend/system/log/log-types.js';

export {
	PluginLogInputSchema,
	type PluginLogApi,
	type PluginLogInput,
} from '../../frontend/plugin/services/plugin-log-api.js';

export type {
	PluginBrowserLogApi,
	PluginBrowserLogInput,
	PluginLogMessages,
} from '../../frontend/plugin/services/plugin-log-api.js';

export type { PluginScopeApi } from '../../frontend/plugin/services/plugin-api.js';

export type { PluginLifecycleApi, PluginLifecycleState } from '../../frontend/infra/lifecycle/page-lifecycle-api.js';

export type { PluginViewApi, PluginViewCloseEvent } from '../../frontend/plugin/services/plugin-view-api.js';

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
} from '../../frontend/plugin/contributions/plugin-context-api.js';

export type {
	AuthLoginActionApi,
	AuthLoginContribution,
	AuthLoginHttpApi,
} from '../../frontend/system/auth/auth-plugin-api.js';

export {
	PluginStatus,
	type PluginReadiness,
	type PluginReadinessUpdate,
} from '../../frontend/plugin/services/plugin-state-types.js';

export type {
	PluginServiceReference,
	PluginServiceSelection,
} from '../../frontend/plugin/services/plugin-service-types.js';

export {
	HttpProblemCodeSchema,
	HttpProblemSchema,
	type HttpProblem,
	type HttpProblemCode,
} from '../../frontend/infra/http/http-problem-http-types.js';

export type {
	PluginWindowApi,
	PluginWindowLauncherApi,
	PluginWindowState,
	WindowAction,
	WindowActionsOptions,
	WindowTab,
	WindowTabStatus,
	WindowTabsOptions,
} from '../../frontend/plugin/services/plugin-window-api.js';

export { PluginHttpError } from '../../frontend/infra/http/plugin-http-api.js';

export type { PluginUploadOptions } from '../../frontend/infra/http/upload-http-types.js';

export type { PluginHttpClientApi, PluginHttpQueueApi } from '../../frontend/plugin/services/plugin-http-client-api.js';

export type {
	PluginStateClientApi,
	PluginStateObserver,
	PluginStateUnconfirmed,
} from '../../frontend/plugin/services/plugin-state-client-api.js';

export type { TaskEvent as PluginTaskEvent } from '../../frontend/system/task/task-api.js';

export type { PluginWsClientApi, PluginWsClientOptions } from '../../frontend/plugin/services/plugin-ws-client-api.js';
