import type { BuiltinContext } from '../hostapi/app-api.js';
import type { PluginSession } from '../plugin/registry/plugin-session-api.js';
import { inject, type InjectionKey, type Ref } from 'vue';
import type { Applications } from '../desktop/applications/applications-api.js';
import type { WindowLauncher } from '../desktop/window/window-launcher-api.js';
import type { AuthApi } from '../system/auth/auth-api.js';
import type { HostI18n } from '../system/i18n/i18n-api.js';
import type { LogApi } from '../system/log/log-api.js';
import type { SettingsPreferencesApi } from '../system/preferences/settings-preferences-api.js';
import type { StateClient } from '../system/state/state-api.js';

export interface SessionApi {
	readonly state?: Pick<StateClient, 'subscribe'>;
	readonly sessionUnavailable: boolean;
	readonly desktopPluginsReady: boolean;
	readonly preloginPending: boolean;
	readonly resumingLogin: boolean;
	readonly signingOut: Readonly<Ref<boolean>>;
	logout(): Promise<void>;

	retrySession(): void;
}

/** 完整上下文只在装配层提供。 */
export interface AppContext {
	readonly signal: AbortSignal;
	readonly log: LogApi;
	readonly auth: AuthApi;
	readonly session: SessionApi;
	readonly plugins: Pick<PluginSession, 'inventory' | 'statuses' | 'contributions' | 'loginEntries' | 'prepare'>;
	readonly windows: WindowLauncher;
	readonly applications: Pick<Applications<BuiltinContext>, 'preload' | 'bind'>;
	readonly preferences: SettingsPreferencesApi;
	readonly i18n: HostI18n;
	readonly previewSpeed: Ref<number | undefined>;
}

export const appContextKey: InjectionKey<AppContext> = Symbol('AppContext');

export function useAppContext(): AppContext {
	const ctx = inject(appContextKey);
	if (!ctx) throw new Error('APP_CONTEXT_MISSING');
	return ctx;
}

export { version as hostVersion } from '../../package.json';
