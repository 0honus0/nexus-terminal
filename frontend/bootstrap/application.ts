import { effectScope, ref, type EffectScope } from 'vue';
import { Applications } from '../desktop/applications/applications-api.js';
import { WindowLauncher } from '../desktop/window/window-launcher-api.js';
import { type AppContext, hostVersion } from './context.js';
import type { AppModule, BuiltinContext } from '../hostapi/app-api.js';
import { AppLifecycle } from '../infra/lifecycle/page-lifecycle-api.js';
import { AuthApi } from '../system/auth/auth-api.js';
import { createHostI18n } from '../system/i18n/i18n-api.js';
import { LogApi, LogWriter } from '../system/log/log-api.js';
import { SettingsPreferencesApi } from '../system/preferences/settings-preferences-api.js';
import { SessionCoordinator } from './session.js';

export class Application {
	readonly #controller = new AbortController();
	readonly #modules = new Map<
		string,
		{ module: AppModule; context: BuiltinContext; scope: EffectScope; active: boolean }
	>();
	readonly #session: SessionCoordinator;
	readonly #applications: Applications<BuiltinContext>;
	readonly context: AppContext;
	#starting?: Promise<void>;
	#started?: Promise<void>;
	#closing?: Promise<void>;

	constructor() {
		const { signal } = this.#controller;
		const log = new LogApi(new LogWriter());
		const auth = new AuthApi(signal, log);
		const lifecycle = new AppLifecycle(window, signal);
		const windows = new WindowLauncher();
		const i18n = createHostI18n(navigator.languages);
		const preferences = new SettingsPreferencesApi({
			locale: i18n.global.locale.value === 'zh' ? 'zh' : 'en',
			log,
		});
		this.#session = new SessionCoordinator({ signal, log, auth, lifecycle, windows });
		this.#applications = new Applications(log);
		this.context = {
			signal,
			log,
			auth,
			windows,
			preferences,
			i18n,
			session: this.#session,
			plugins: this.#session.plugins,
			applications: this.#applications,
			previewSpeed: ref<number>(),
		};
	}

	use(module: AppModule): this {
		const ctx = this.context;
		ctx.signal.throwIfAborted();
		if (this.#started) throw new Error('APP_ALREADY_STARTED');
		if (!module.id.trim()) throw new Error('APP_MODULE_ID_REQUIRED');
		if (this.#modules.has(module.id)) throw new Error('APP_MODULE_DUPLICATE: ' + module.id);
		const scope = effectScope(true);
		try {
			const id = module.id;
			const linked = this.#session.plugins.link({ id, version: hostVersion });
			ctx.log.useHostMessages(linked.signal);
			const context: BuiltinContext = {
				...linked,
				host: {
					auth: ctx.auth,
					preferences: ctx.preferences,
					i18n: ctx.i18n,
					previewSpeed: ctx.previewSpeed,
					history: ctx.log.history,
					session: {
						signingOut: ctx.session.signingOut,

						logout: () => ctx.session.logout(),
					},
					plugins: {
						registerInventory: (provider) => this.#session.plugins.registerInventory(provider),

						get statuses() {
							return ctx.plugins.statuses;
						},

						contributions: ctx.plugins.contributions,
					},
				},
			};
			this.#modules.set(id, { module, context, scope, active: false });
			if (module.desktop) this.#applications.register(id, module.desktop, context);
			if (module.messages)
				for (const language of ['en', 'zh'] as const)
					ctx.i18n.global.mergeLocaleMessage(language, module.messages[language]);
			scope.run(() => module.register?.(context));
		} catch (cause) {
			void this.close().catch(() => this.#reportClose());
			throw cause;
		}
		return this;
	}

	start(): Promise<void> {
		this.context.signal.throwIfAborted();
		if (!this.#started) {
			// Store the pending start before any hook can close the application.
			this.#starting = Promise.resolve().then(() => this.#start());
			this.#started = this.#starting.catch(async (cause: unknown) => {
				await this.close().catch(() => this.#reportClose());
				throw cause;
			});
		}
		return this.#started;
	}

	async #start() {
		for (const entry of this.#modules.values()) {
			this.context.signal.throwIfAborted();
			const task = entry.scope.run(() => entry.module.start?.(entry.context));
			if (task) await task;
			entry.active = true;
			this.context.signal.throwIfAborted();
			this.#session.plugins.activateLinked(entry.module.id);
		}
		this.context.signal.throwIfAborted();
		await this.#session.start((signal) => this.#enter(signal));
		this.context.signal.throwIfAborted();
	}

	#enter(signal: AbortSignal) {
		for (const { module, context } of this.#modules.values()) {
			if (!module.onSession || signal.aborted) continue;
			const scope = effectScope(true);
			const controller = new AbortController();

			const report = (code: string) =>
				this.context.log.report({ source: 'app', level: 'error', code, pluginId: module.id });

			const release = () => {
				signal.removeEventListener('abort', release);
				controller.abort();
				try {
					scope.stop();
				} catch {
					report('APP_MODULE_RELEASE_FAILED');
				}
			};

			const fail = () => {
				if (controller.signal.aborted) return;
				report('APP_MODULE_SESSION_FAILED');
				release();
			};

			signal.addEventListener('abort', release, { once: true });
			try {
				const task = scope.run(() => module.onSession?.(context, controller.signal));
				if (task) void task.catch(fail);
			} catch {
				fail();
			}
		}
	}

	#reportClose() {
		this.context.log.report({ source: 'app', level: 'error', code: 'APP_CLOSE_FAILED' });
	}

	close(): Promise<void> {
		return (this.#closing ??= this.#close());
	}

	async #close() {
		this.#controller.abort();
		const closing = Promise.allSettled([this.#session.close(), this.#starting]);
		const failures: unknown[] = [];
		const [session] = await closing;
		if (session.status === 'rejected') failures.push(session.reason);
		for (const { module, context, scope, active } of [...this.#modules.values()].reverse()) {
			try {
				if (active) await module.stop?.(context);
			} catch (cause) {
				failures.push(cause);
			}
			try {
				scope.stop();
			} catch (cause) {
				failures.push(cause);
			}
		}
		this.#modules.clear();
		if (failures.length) throw new AggregateError(failures, 'APP_CLOSE_FAILED');
	}
}
