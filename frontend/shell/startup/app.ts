import { WindowLauncher } from '../window/window-plugin-api.js';
import pTimeout from 'p-timeout';
import { shallowRef, watch, type WatchHandle } from 'vue';
import { AuthApi } from '../../platform/auth/auth-api.js';
import { LogApi, LogWriter } from '../../platform/log/log-api.js';
import { MarketplaceFrontendSource, readMarketplaceInstalled } from '../../app/marketplace/marketplace-frontend-api.js';
import type { MarketplacePlugin } from '../../app/marketplace/marketplace-types.js';
import { PluginRuntime } from '../../plugin/runtime/plugin-browser-api.js';
import { StateClient } from '../../platform/state/state-api.js';
import { CodedError } from '../../platform/errors/error-api.js';
import { AppLifecycle } from './app-lifecycle-api.js';

const loginRedirectRoute = /^\/login\/([a-zA-Z0-9][\w-]*)\/callback$/u;

/** 浏览器本体负责装配。各插件只取得绑定到当前实例的 ctx.app。 */
export class App {
	readonly log = new LogApi(new LogWriter());
	readonly #controller = new AbortController();
	readonly #lifecycle = new AppLifecycle(window, this.#controller.signal);
	readonly auth = new AuthApi(this.#controller.signal, this.log);
	readonly windows = new WindowLauncher();
	readonly #plugins = new PluginRuntime({
		services: {
			lifecycle: this.#lifecycle,
			log: this.log,

			state: () => this.#state.value,

			windows: this.windows,
		},
	});
	readonly #source = new MarketplaceFrontendSource({
		log: this.log,

		sync: (targets) => this.#plugins.sync(targets),

		loadEntry: async (href, signal) => {
			const retryDelays = [300, 1200];
			for (let attempt = 0; ; attempt++) {
				try {
					await this.#prepareImports();
					signal.throwIfAborted();
					return await import(/* @vite-ignore */ href);
				} catch (cause) {
					signal.throwIfAborted();
					const delay = retryDelays[attempt];
					if (!(cause instanceof TypeError) || delay === undefined) throw cause;
					const waiting = AbortSignal.any([signal, AbortSignal.timeout(delay)]);
					await new Promise<void>((resolve) =>
						waiting.addEventListener('abort', () => resolve(), { once: true }),
					);
					signal.throwIfAborted();
				}
			}
		},
	});
	#imports: Promise<void> | undefined;
	#stopAuth: WatchHandle | undefined;
	#phase: AbortController | undefined;
	#initialInstalled: Promise<readonly MarketplacePlugin[] | undefined> | undefined;
	#sessionCheck: { signal: AbortSignal; task: Promise<void> } | undefined;
	#sessionRetry: ReturnType<typeof setTimeout> | undefined;
	#recoveringState: StateClient | undefined;
	readonly #state = shallowRef<StateClient>();
	readonly #initialReadFailures = shallowRef(0);
	readonly #desktopPluginsReady = shallowRef(false);
	readonly #preloginPending = shallowRef(false);
	readonly #resumingLogin = shallowRef(loginRedirectRoute.test(location.pathname) && !!location.search);

	get contributions() {
		return this.#plugins.contributions;
	}

	get state(): Pick<StateClient, 'subscribe'> | undefined {
		return this.#state.value;
	}

	get sessionUnavailable(): boolean {
		return this.auth.state.value === undefined && this.#initialReadFailures.value >= 3;
	}

	retrySession(): void {
		// Share the current check and timer with automatic retries and browser resume.
		if (this.sessionUnavailable) void this.#checkSession();
	}

	get desktopPluginsReady(): boolean {
		return this.#desktopPluginsReady.value;
	}

	get preloginPending(): boolean {
		return this.#preloginPending.value;
	}

	get resumingLogin(): boolean {
		return this.#resumingLogin.value;
	}

	get pluginRuntime() {
		return this.#source.runtime;
	}

	get initialInstalled() {
		return this.#initialInstalled;
	}

	/** 认证状态决定插件清单来源。登录前后的同一修订可以复用加载器与实例。 */
	start(): Promise<void> {
		const { signal } = this.#controller;
		signal.throwIfAborted();
		if (!this.#stopAuth) {
			this.#stopAuth = watch(
				() => {
					const state = this.auth.state.value;
					return state && (state.account?.id ?? null);
				},
				(account, previous) => {
					if (account !== undefined) this.#enter(account, previous === 'owner');
				},
				{ immediate: true, flush: 'sync' },
			);
			this.#lifecycle.onResume(() => {
				if (!this.#recoveringState) this.#state.value?.open();
				return this.#checkSession();
			});
		}
		return this.#checkSession();
	}

	close(): Promise<void> {
		this.#controller.abort();
		this.#stopAuth?.();
		this.#phase?.abort();
		clearTimeout(this.#sessionRetry);
		this.#state.value?.close();
		return this.#plugins.close();
	}

	/** 和插件清单、登录请求或状态订阅并行，实际入口加载时统一等待共享模块。 */
	preparePlugins(): void {
		if (!this.#controller.signal.aborted) void this.#prepareImports().catch(() => undefined);
	}

	#prepareImports(): Promise<void> {
		return (this.#imports ??= import('./plugin-imports.js')
			.then(({ installPluginImports }) => {
				this.#controller.signal.throwIfAborted();
				installPluginImports();
			})
			.catch((cause: unknown) => {
				this.#imports = undefined;
				throw cause;
			}));
	}

	#enter(account: 'owner' | null, wasAuthenticated: boolean): void {
		this.#phase?.abort();
		this.#phase = new AbortController();
		this.#initialInstalled = undefined;
		clearTimeout(this.#sessionRetry);
		this.#recoveringState = undefined;
		this.#state.value?.close();
		this.#state.value = undefined;
		this.#desktopPluginsReady.value = false;
		this.#preloginPending.value = account === null;
		if (account) {
			this.#resumingLogin.value = false;
			const { signal } = this.#phase;
			// 清单和桌面组件并行读取，首屏继续等到安装数量已知或读取超时。
			this.#initialInstalled = readMarketplaceInstalled(
				AbortSignal.any([signal, AbortSignal.timeout(5_000)]),
			).catch(() => {
				if (!signal.aborted)
					this.log.report({ source: 'marketplace', level: 'warn', code: 'MARKETPLACE_PLUGINS_READ_FAILED' });
				return undefined;
			});
			// 首份清单或入口长时间不可用时，仍进入桌面。状态连接继续正常恢复。
			const deadline = setTimeout(() => {
				if (this.#desktopPluginsReady.value) return;

				this.#desktopPluginsReady.value = true;
				this.log.report({ source: 'app', level: 'warn', code: 'APP_INSTALLED_PLUGINS_FAILED' });
			}, 15_000);
			this.#phase.signal.addEventListener('abort', () => clearTimeout(deadline), { once: true });
			this.preparePlugins();
			this.#connect();
		} else void this.#startPrelogin(this.#phase.signal, wasAuthenticated);
	}

	#connect(): void {
		let state: StateClient | undefined;
		try {
			const client = new StateClient({
				log: this.log,

				onSessionExpired: () => {
					if (this.#state.value !== client) return;
					this.#recoveringState = client;
					this.#state.value = undefined;
					const pending = this.#sessionCheck?.task;
					if (pending) {
						void pending.then(() => {
							if (this.#recoveringState === client) return this.#checkSession();
						});
					} else void this.#checkSession();
				},
			});
			state = client;
			this.#source.connect(client, () => {
				if (!this.#controller.signal.aborted && this.#state.value === client)
					this.#desktopPluginsReady.value = true;
			});
			this.#state.value = client;
			client.open();
		} catch {
			this.#state.value = undefined;
			state?.close();
			this.#desktopPluginsReady.value = true;
			this.log.report({ source: 'app', level: 'error', code: 'APP_INSTALLED_PLUGINS_FAILED' });
		}
	}

	#checkSession(): Promise<void> {
		const signal = this.#phase?.signal ?? this.#controller.signal;
		if (signal.aborted) return Promise.resolve();
		if (this.#sessionCheck?.signal === signal) return this.#sessionCheck.task;
		clearTimeout(this.#sessionRetry);
		const task = this.#reconcileSession(signal).finally(() => {
			if (this.#sessionCheck?.task === task) this.#sessionCheck = undefined;
		});
		this.#sessionCheck = { signal, task };
		return task;
	}

	async #reconcileSession(signal: AbortSignal): Promise<void> {
		const recovering = this.#recoveringState;
		try {
			await this.auth.reconcileSession(AbortSignal.any([signal, AbortSignal.timeout(8000)]));
			if (signal.aborted || !recovering || recovering !== this.#recoveringState) return;
			this.#recoveringState = undefined;
			this.#connect();
		} catch {
			if (signal.aborted) return;
			if (this.auth.state.value === undefined && !this.sessionUnavailable) this.#initialReadFailures.value++;
			// Mobile browsers can resume the page before the connection is usable.
			this.#sessionRetry = setTimeout(() => void this.#checkSession(), 3000);
		}
	}

	async #startPrelogin(signal: AbortSignal, reset: boolean): Promise<void> {
		// 退出会话先清理旧实例。登录时由会话快照接管，已加载的公开实例继续使用。
		if (reset) await this.#source.reset();
		if (signal.aborted) return;
		const state = this.auth.state.value;
		if (state?.initialized && state.methods.some(({ pluginId }) => pluginId !== null)) this.preparePlugins();

		let timer: ReturnType<typeof setTimeout> | undefined;
		signal.addEventListener('abort', () => clearTimeout(timer), { once: true });

		// Bound the whole callback wait, including retries while the catalog is offline.
		const redirectDeadline = this.#resumingLogin.value ? AbortSignal.timeout(15_000) : undefined;

		const refresh = async (readAuth: boolean) => {
			const preloginSignal = AbortSignal.any([
				signal,
				this.#resumingLogin.value && redirectDeadline ? redirectDeadline : AbortSignal.timeout(15_000),
			]);
			const prelogin = this.#source.refreshPrelogin(preloginSignal);
			const results = await Promise.allSettled([
				readAuth ? this.#checkSession() : undefined,
				this.#resumingLogin.value
					? pTimeout(prelogin, { milliseconds: Infinity, signal: preloginSignal })
					: prelogin,
			]);
			if (signal.aborted) return;
			this.#preloginPending.value = false;
			if (results.some(({ status }) => status === 'rejected'))
				this.log.report({ source: 'app', level: 'warn', code: 'APP_PRELOGIN_REFRESH_FAILED' });
			if (this.#resumingLogin.value) {
				if (results[1]?.status === 'fulfilled') await this.#resumeLogin();
				else if (redirectDeadline?.aborted) {
					this.#finishLoginRedirect(location.pathname);
					this.auth.reportFailure(new CodedError('AUTH_METHOD_UNAVAILABLE'));
				}
			}
			if (signal.aborted) return;
			timer = setTimeout(() => void refresh(true), 3000);
		};

		// 第一次进入登录页已有新读取的会话。撤销会话后仍要重新核对。
		await refresh(reset);
	}

	async #resumeLogin(): Promise<void> {
		const { pathname, search } = location;
		try {
			const id = loginRedirectRoute.exec(pathname)?.[1];
			if (!id || !search) return;
			history.replaceState(history.state, '', pathname);
			const methods = this.auth.state.value?.methods;
			const candidates = this.#plugins.contributions.value.flatMap((entry) => {
				if (entry.kind !== 'login' || entry.id !== id || !entry.resume || entry.lifetime.signal.aborted)
					return [];
				const method = methods?.find(
					({ pluginId, id }) => pluginId === entry.context.self.id && id === entry.id,
				);
				return method ? [{ entry, method, resume: entry.resume }] : [];
			});
			const [candidate] = candidates;
			if (!candidate || candidates.length !== 1) throw new CodedError('AUTH_METHOD_UNAVAILABLE');
			const { entry, method, resume } = candidate;
			const signal = AbortSignal.any([
				this.#controller.signal,
				entry.lifetime.signal,
				AbortSignal.timeout(35_000),
			]);
			await pTimeout(
				this.auth.runPluginLogin(method.baseURL, signal, (action) => resume(action, search)),
				{ milliseconds: Infinity, signal },
			);
		} catch (cause) {
			this.auth.reportFailure(cause);
		} finally {
			this.#finishLoginRedirect(pathname);
		}
	}

	#finishLoginRedirect(pathname: string): void {
		if (location.pathname === pathname && loginRedirectRoute.test(pathname))
			history.replaceState(history.state, '', this.auth.state.value?.account ? '/' : '/login');
		this.#resumingLogin.value = false;
	}
}
