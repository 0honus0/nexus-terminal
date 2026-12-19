import { computed, shallowRef } from 'vue';
import type { z } from 'zod';
import type { StateClient } from '../../platform/state/state-api.js';
import type { LogApi } from '../../platform/log/log-api.js';
import type { DesktopLayoutSnapshot } from '../../shell/layout/desktop-layout-types.js';
import {
	settingsBase,
	SettingsSnapshotSchema,
	settingsLayoutPath,
	settingsPinsPath,
	type DockPinsChangeSchema,
	DesktopLayoutSnapshotSchema,
} from './settings-http-types.js';
import {
	SettingsTopic,
	defaultSettings,
	type SettingsPatchSchema,
	type SettingsPreferences,
	type SettingsSnapshot,
} from './settings-types.js';

type Patch = z.infer<typeof SettingsPatchSchema>;

type PinChange = z.infer<typeof DockPinsChangeSchema>;

function applyChange(current: SettingsPreferences, change: Patch | PinChange): SettingsPreferences {
	if (!('pinned' in change)) return { ...current, ...change };
	const pins = new Set(current.dockPins);
	for (const key of change.keys) {
		if (change.pinned) pins.add(key);
		else pins.delete(key);
	}
	return { ...current, dockPins: [...pins] };
}

// 保存、回读和首次初始化各有独立期限，单个迟到回执不能占住整个会话的写队列。
const settingsRequestTimeout = 5_000;

/** 登录会话共用偏好。界面关闭只释放本地预览，已经提交的保存由会话继续处理。 */
export class SettingsPreferencesApi {
	readonly #confirmed;
	readonly #patches = shallowRef<readonly (Patch | PinChange)[]>([]);
	readonly #log: Pick<LogApi, 'report'>;
	#scope: AbortController | undefined;
	#unsubscribe: (() => void) | undefined;
	#task = Promise.resolve();
	#initializing: Promise<void> | undefined;
	readonly initialized = computed(() => this.#confirmed.value.revision > 0);
	readonly pins = computed(() => this.value.value.dockPins ?? []);
	readonly value = computed<SettingsPreferences>(() =>
		this.#patches.value.reduce<SettingsPreferences>(applyChange, this.#confirmed.value.preferences),
	);

	constructor({ locale, log }: { locale: 'en' | 'zh'; log: Pick<LogApi, 'report'> }) {
		this.#confirmed = shallowRef<SettingsSnapshot>({ revision: 0, preferences: { ...defaultSettings, locale } });
		this.#log = log;
	}

	connect(state?: Pick<StateClient, 'subscribe'>): void {
		// 状态连接重建时保留当前登录会话和已提交的保存。
		this.#unsubscribe?.();
		const scope = (this.#scope ??= new AbortController());
		this.#unsubscribe = state?.subscribe(SettingsTopic, SettingsSnapshotSchema, {
			updated: (snapshot) => this.#accept(snapshot, scope.signal),

			unconfirmed: () => {
				if (!scope.signal.aborted) void this.#refresh(scope.signal).catch(() => undefined);
			},
		});
		void this.#refresh(scope.signal).catch(() => undefined);
	}

	disconnect(): void {
		this.#scope?.abort();
		this.#scope = undefined;
		this.#unsubscribe?.();
		this.#unsubscribe = undefined;
		this.#task = Promise.resolve();
		this.#initializing = undefined;
		this.#patches.value = [];
		// 登录页允许临时调整语言，不能把上一登录会话的修订号当作本次服务端确认。
		const preferences = { ...this.#confirmed.value.preferences };
		// 上次登录的入口不能用于新会话的展示或卸载清理。
		delete preferences.dockPins;
		this.#confirmed.value = { revision: 0, preferences };
	}

	update(input: Patch): void {
		this.#enqueue({ ...input });
	}

	setPins(keys: string[], pinned: boolean): void {
		if (keys.length) this.#enqueue({ keys: [...new Set(keys)], pinned });
	}

	async readLayout(): Promise<DesktopLayoutSnapshot> {
		const response = await fetch(settingsLayoutPath, { signal: this.#layoutSignal() });
		if (!response.ok) {
			await response.body?.cancel();
			throw new Error('DESKTOP_STORAGE_UNAVAILABLE');
		}
		return DesktopLayoutSnapshotSchema.parse(await response.json());
	}

	async saveLayout(input: DesktopLayoutSnapshot) {
		const response = await fetch(settingsLayoutPath, {
			method: 'PUT',
			headers: { 'content-type': 'application/json' },
			signal: this.#layoutSignal(),
			body: JSON.stringify(input),
		});
		if (!response.ok && response.status !== 409) {
			await response.body?.cancel();
			throw new Error('DESKTOP_STORAGE_UNAVAILABLE');
		}
		return {
			conflict: response.status === 409,
			snapshot: DesktopLayoutSnapshotSchema.parse(await response.json()),
		};
	}

	#layoutSignal(): AbortSignal {
		if (!this.#scope) throw new Error('DESKTOP_STORAGE_UNAVAILABLE');
		return AbortSignal.any([this.#scope.signal, AbortSignal.timeout(settingsRequestTimeout)]);
	}

	#enqueue(patch: Patch | PinChange): void {
		const signal = this.#scope?.signal;
		if (!signal) {
			const snapshot = this.#confirmed.value;
			this.#confirmed.value = { ...snapshot, preferences: applyChange(snapshot.preferences, patch) };
			return;
		}
		this.#patches.value = [...this.#patches.value, patch];
		this.#task = this.#task.then(async () => {
			let patchSent = false;
			try {
				signal.throwIfAborted();
				if (this.#confirmed.value.revision === 0 && !('locale' in patch)) {
					await this.#initializeLocale(signal);
					signal.throwIfAborted();
				}
				patchSent = true;
				const response = await fetch('pinned' in patch ? settingsPinsPath : settingsBase, {
					method: 'PATCH',
					signal: AbortSignal.any([signal, AbortSignal.timeout(settingsRequestTimeout)]),
					headers: { 'content-type': 'application/json' },
					body: JSON.stringify(patch),
				});
				if (!response.ok) {
					await response.body?.cancel();
					throw new Error('SETTINGS_SAVE_FAILED');
				}
				this.#accept(SettingsSnapshotSchema.parse(await response.json()), signal);
			} catch {
				if (signal.aborted) return;
				// 读取核对已提交的结果，避免在响应丢失时重放写入。
				if (patchSent) await this.#read(signal).catch(() => undefined);
				if (
					!signal.aborted &&
					('pinned' in patch
						? patch.keys.some(
								(key) =>
									(this.#confirmed.value.preferences.dockPins?.includes(key) ?? false) !==
									patch.pinned,
							)
						: Object.entries(patch).some(
								([key, value]) => this.#confirmed.value.preferences[key as keyof Patch] !== value,
							))
				)
					this.#log.report({
						source: 'settings',
						level: 'error',
						code: 'SETTINGS_SAVE_FAILED',
						userVisible: true,
					});
			} finally {
				if (!signal.aborted) this.#patches.value = this.#patches.value.filter((pending) => pending !== patch);
			}
		});
	}

	async #refresh(signal: AbortSignal): Promise<void> {
		await this.#read(signal);
		signal.throwIfAborted();
		if (this.#confirmed.value.revision === 0) await this.#initializeLocale(signal);
	}

	async #read(signal: AbortSignal): Promise<void> {
		signal.throwIfAborted();
		const response = await fetch(settingsBase, {
			signal: AbortSignal.any([signal, AbortSignal.timeout(settingsRequestTimeout)]),
		});
		if (!response.ok) {
			await response.body?.cancel();
			throw new Error('SETTINGS_READ_FAILED');
		}
		const snapshot = SettingsSnapshotSchema.parse(await response.json());
		signal.throwIfAborted();
		this.#accept(snapshot, signal);
	}

	// 本地修订号为零也可能只是首读尚未完成。只有 POST 会在服务端确认首次登录。
	#initializeLocale(signal: AbortSignal): Promise<void> {
		return (this.#initializing ??= fetch(settingsBase, {
			method: 'POST',
			signal: AbortSignal.any([signal, AbortSignal.timeout(settingsRequestTimeout)]),
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify({ locale: this.#confirmed.value.preferences.locale }),
		})
			.then(async (response) => {
				if (!response.ok) {
					await response.body?.cancel();
					throw new Error('SETTINGS_SAVE_FAILED');
				}
				this.#accept(SettingsSnapshotSchema.parse(await response.json()), signal);
				if (this.#confirmed.value.revision === 0) throw new Error('SETTINGS_SAVE_FAILED');
			})
			.catch(async (cause: unknown) => {
				// POST 可能已经提交。仅用订阅或只读核对确认初始化，不能重发 POST 或丢弃等待中的 PATCH。
				signal.throwIfAborted();
				if (this.#confirmed.value.revision === 0) await this.#read(signal).catch(() => undefined);
				if (this.#confirmed.value.revision === 0) throw cause;
			})
			.finally(() => {
				if (!signal.aborted) this.#initializing = undefined;
			}));
	}

	#accept(next: SettingsSnapshot, signal: AbortSignal): void {
		if (signal.aborted || next.revision <= this.#confirmed.value.revision) return;
		this.#confirmed.value = next;
	}
}
