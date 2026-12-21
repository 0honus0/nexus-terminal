import type { Ref } from 'vue';
import type { LinkedPluginContext } from '../plugin/runtime/plugin-runtime-api.js';
import type { PluginSession } from '../plugin/registry/plugin-session-api.js';
import type { BindDesktop, DesktopModule } from '../desktop/applications/applications-api.js';
import type { AuthApi } from '../system/auth/auth-api.js';
import type { HostI18n, Messages } from '../system/i18n/i18n-api.js';
import type { LogApi } from '../system/log/log-api.js';
import type { SettingsPreferencesApi } from '../system/preferences/settings-preferences-api.js';

export type { LogHistoryApi, LogRecord } from '../system/log/log-api.js';

export { LogLevelSchema } from '../system/log/log-types.js';

/** Compiled applications share the SDK clients and receive only host-specific extensions here. */
export interface BuiltinContext extends LinkedPluginContext {
	readonly host: {
		readonly auth: AuthApi;
		readonly preferences: SettingsPreferencesApi;
		readonly i18n: HostI18n;
		readonly previewSpeed: Ref<number | undefined>;
		readonly history: LogApi['history'];
		readonly session: { readonly signingOut: Readonly<Ref<boolean>>; logout(): Promise<void> };
		readonly plugins: Pick<PluginSession, 'statuses' | 'contributions' | 'registerInventory'>;
	};
}

export type BindApplication = BindDesktop<BuiltinContext>;

export interface AppModule {
	readonly id: string;
	readonly messages?: Messages;
	readonly desktop?: DesktopModule<BuiltinContext>;
	register?(ctx: BuiltinContext): void;
	start?(ctx: BuiltinContext): void | Promise<void>;
	onSession?(ctx: BuiltinContext, signal: AbortSignal): void | Promise<void>;
	stop?(ctx: BuiltinContext): void | Promise<void>;
}

export interface AppRegistrar {
	use(module: AppModule): void;
}
