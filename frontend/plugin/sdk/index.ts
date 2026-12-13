/// <reference lib="esnext.temporal" preserve="true" />
/// <reference types="web-bluetooth" preserve="true" />

export {
	LogLevelSchema,
	LogParamsSchema,
	PluginLogInputSchema,
	type LogLevel,
	type LogParams,
	type PluginLogApi,
	type PluginLogInput,
} from '../../platform/log/log-plugin-api.js';

export type { PluginBrowserLogApi, PluginBrowserLogInput, PluginLogMessages } from '../../platform/log/log-api.js';

export type { PluginScopeApi } from '../runtime/plugin-api.js';

export type { PluginLifecycleApi, PluginLifecycleState } from '../../shell/startup/app-lifecycle-api.js';

export type { PluginViewApi, PluginViewCloseEvent } from '../runtime/plugin-view-api.js';

export type {
	PluginAppApi,
	PluginBackendState,
	PluginContextApi,
	PluginDependencyScopeApi,
	PluginModuleApi,
	PluginSelfApi,
	PluginServicesApi,
} from '../runtime/plugin-browser-api.js';

export type {
	PluginApplicationContribution,
	PluginApplicationTileContribution,
	PluginApplicationTileProps,
	PluginComponentContribution,
	PluginComponentProps,
	PluginContributions,
} from '../runtime/plugin-contribution-api.js';

export type { AuthLoginActionApi, AuthLoginContribution } from '../../platform/auth/auth-plugin-api.js';

export type { PluginReadiness, PluginReadinessUpdate } from '../runtime/plugin-state-types.js';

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

export { PluginHttpError, type PluginHttpClientApi } from '../../platform/http/http-plugin-client-api.js';

export type {
	PluginStateClientApi,
	PluginStateObserver,
	PluginStateUnconfirmed,
} from '../../platform/state/state-plugin-client-api.js';

export type { PluginTasksApi, PluginTaskOptions, PluginTaskEvent } from '../../platform/task/task-plugin-api.js';

export type { PluginWsClientApi, PluginWsClientOptions } from '../../platform/ws/ws-plugin-client-api.js';
