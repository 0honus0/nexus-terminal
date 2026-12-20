/// <reference lib="esnext.temporal" preserve="true" />
/// <reference types="web-bluetooth" preserve="true" />

export { LogLevelSchema, LogParamsSchema, type LogLevel, type LogParams } from '../../platform/log/log-types.js';

export { PluginLogInputSchema, type PluginLogApi, type PluginLogInput } from '../runtime/plugin-log-api.js';

export type { PluginBrowserLogApi, PluginBrowserLogInput, PluginLogMessages } from '../runtime/plugin-log-api.js';

export type { PluginScopeApi } from '../runtime/plugin-api.js';

export type { PluginLifecycleApi, PluginLifecycleState } from '../../shell/startup/app-lifecycle-api.js';

export type { PluginViewApi, PluginViewCloseEvent } from '../runtime/plugin-view-api.js';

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
} from '../runtime/plugin-browser-api.js';

export type {
	PageBackground,
	PluginApplicationContribution,
	PluginApplicationTileContribution,
	PluginApplicationTileProps,
	PluginComponentContribution,
	PluginComponentProps,
	PluginContributions,
} from '../runtime/plugin-contribution-api.js';

export type {
	AuthLoginActionApi,
	AuthLoginContribution,
	AuthLoginHttpApi,
} from '../../platform/auth/auth-plugin-api.js';

export { PluginStatus, type PluginReadiness, type PluginReadinessUpdate } from '../runtime/plugin-state-types.js';

export type { PluginServiceReference, PluginServiceSelection } from '../runtime/plugin-service-types.js';

export {
	HttpProblemCodeSchema,
	HttpProblemSchema,
	type HttpProblem,
	type HttpProblemCode,
} from '../../platform/http/http-problem-http-types.js';

export type {
	PluginWindowApi,
	PluginWindowLauncherApi,
	PluginWindowProps,
	PluginWindowState,
	WindowAction,
	WindowActionsOptions,
	WindowTab,
	WindowTabStatus,
	WindowTabsOptions,
} from '../../shell/window/window-plugin-api.js';

export { PluginHttpError } from '../../platform/http/plugin-http-api.js';

export type { PluginHttpClientApi, PluginHttpQueueApi } from '../runtime/plugin-http-client-api.js';

export type {
	PluginStateClientApi,
	PluginStateObserver,
	PluginStateUnconfirmed,
} from '../runtime/plugin-state-client-api.js';

export type { TaskEvent as PluginTaskEvent } from '../../platform/task/task-api.js';

export type { PluginWsClientApi, PluginWsClientOptions } from '../runtime/plugin-ws-client-api.js';
