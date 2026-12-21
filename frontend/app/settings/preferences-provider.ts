import type { PluginHttpClientApi } from '../../plugin/services/plugin-http-client-api.js';
import { DesktopLayoutSnapshotSchema, type DesktopLayoutSnapshot } from '../../system/layout/desktop-layout-types.js';
import type { PreferencesProvider } from '../../system/preferences/settings-preferences-api.js';
import { SettingsSnapshotSchema, type SettingsPreferences } from '../../system/preferences/settings-types.js';

function json(method: string, body: unknown, signal: AbortSignal): RequestInit {
	return { method, headers: { 'content-type': 'application/json' }, signal, body: JSON.stringify(body) };
}

export class SettingsProvider implements PreferencesProvider {
	constructor(private readonly http: PluginHttpClientApi) {}

	read(signal: AbortSignal) {
		return this.http.json('/preferences', SettingsSnapshotSchema, { signal });
	}

	initialize(locale: SettingsPreferences['locale'], signal: AbortSignal) {
		return this.http.json('/preferences', SettingsSnapshotSchema, json('POST', { locale }, signal));
	}

	update(change: Parameters<PreferencesProvider['update']>[0], signal: AbortSignal) {
		return this.http.json(
			'pinned' in change ? '/pins' : '/preferences',
			SettingsSnapshotSchema,
			json('PATCH', change, signal),
		);
	}

	readLayout(signal: AbortSignal) {
		return this.http.json('/layout', DesktopLayoutSnapshotSchema, { signal });
	}

	async saveLayout(input: DesktopLayoutSnapshot, signal: AbortSignal) {
		// A conflict returns the current server snapshot for the layout merge.
		const response = await this.http.request('/layout', json('PUT', input, signal));
		if (!response.ok && response.status !== 409) {
			await response.body?.cancel();
			throw new Error('DESKTOP_STORAGE_UNAVAILABLE');
		}
		const snapshot = DesktopLayoutSnapshotSchema.parse(await response.json());
		signal.throwIfAborted();
		return { conflict: response.status === 409, snapshot };
	}
}
