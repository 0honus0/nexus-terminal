import { PluginSession } from '../plugin/registry/plugin-session-api.js';
import type { WindowLauncher } from '../desktop/window/window-launcher-api.js';
import pTimeout from 'p-timeout';
import { shallowRef, watch, type WatchHandle } from 'vue';
import type { AuthApi } from '../system/auth/auth-api.js';
import type { LogApi } from '../system/log/log-api.js';
import { StateClient } from '../system/state/state-api.js';
import { CodedError } from '../infra/errors/error-api.js';
import type { AppLifecycle } from '../infra/lifecycle/page-lifecycle-api.js';

const loginRedirectRoute = /^\/login\/([a-zA-Z0-9][\w-]*)\/callback$/u;

interface SessionServices {
	signal: AbortSignal;
	log: LogApi;
	auth: AuthApi;
	windows: WindowLauncher;
	lifecycle: AppLifecycle;
}

/** Authentication owns one phase at a time. Socket reconnects keep the
 * current phase, inventory and registered session work. */
export class SessionCoordinator {
	readonly signingOut = shallowRef(false);

	readonly plugins: PluginSession;
	#entered?: (signal: AbortSignal) => void;

	constructor(private readonly services: SessionServices) {
		this.plugins = new PluginSession(
			{
				lifecycle: services.lifecycle,
				log: services.log,

				state: () => this.#state.value,

				windows: services.windows,
			},
			services.signal,
			async () => {
				const { installPluginImports } = await import('./plugin-imports.js');
				services.signal.throwIfAborted();
				installPluginImports();
			},
		);
	}

	async logout() {
		if (this.signingOut.value) return;
		this.signingOut.value = true;
		try {
			await this.services.auth.logout();
		} catch (cause) {
			this.services.auth.reportFailure(cause);
		} finally {
			this.signingOut.value = false;
		}
	}

	#stopAuth: WatchHandle | undefined;
	#phase: AbortController | undefined;
	#sessionCheck: { signal: AbortSignal; task: Promise<void> } | undefined;
	#sessionRetry: ReturnType<typeof setTimeout> | undefined;
	#recoveringState: StateClient | undefined;
	readonly #state = shallowRef<StateClient>();
	readonly #initialReadFailures = shallowRef(0);
	readonly #desktopPluginsReady = shallowRef(false);
	readonly #preloginPending = shallowRef(false);
	readonly #resumingLogin = shallowRef(loginRedirectRoute.test(location.pathname) && !!location.search);

	get state(): Pick<StateClient, 'subscribe'> | undefined {
		return this.#state.value;
	}

	get sessionUnavailable(): boolean {
		return this.services.auth.state.value === undefined && this.#initialReadFailures.value >= 3;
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

	/** 认证状态决定插件清单来源。登录前后的同一修订可以复用加载器与实例。 */
	start(entered: (signal: AbortSignal) => void): Promise<void> {
		this.plugins.requireInventory();
		this.#entered = entered;
		const { signal } = this.services;
		signal.throwIfAborted();
		if (!this.#stopAuth) {
			this.#stopAuth = watch(
				() => {
					const state = this.services.auth.state.value;
					return state && (state.account?.id ?? null);
				},
				(account, previous) => {
					if (account !== undefined) this.#enter(account, previous === 'owner');
				},
				{ immediate: true, flush: 'sync' },
			);
			this.services.lifecycle.onResume(() => {
				if (!this.#recoveringState) this.#state.value?.open();
				return this.#checkSession();
			});
		}
		return this.#checkSession();
	}

	close(): Promise<void> {
		this.#stopAuth?.();
		this.#phase?.abort();
		clearTimeout(this.#sessionRetry);
		this.#state.value?.close();
		return this.plugins.close();
	}

	#enter(account: 'owner' | null, wasAuthenticated: boolean): void {
		this.#phase?.abort();
		this.#phase = new AbortController();
		if (wasAuthenticated && !account) this.services.log.resetSession();
		clearTimeout(this.#sessionRetry);
		this.#recoveringState = undefined;
		this.#state.value?.close();
		this.#state.value = undefined;
		this.#desktopPluginsReady.value = false;
		this.#preloginPending.value = account === null;
		if (wasAuthenticated && this.#resumingLogin.value) this.#finishLoginRedirect(location.pathname);
		if (account) {
			const { signal } = this.#phase;
			// 清单和桌面组件并行读取，首屏继续等到安装数量已知或读取超时。
			this.plugins.enter(signal);
			// 首份清单或入口长时间不可用时，仍进入桌面。状态连接继续正常恢复。
			const deadline = setTimeout(() => {
				if (this.#desktopPluginsReady.value) return;

				this.#finishDesktopStart();
				this.services.log.report({ source: 'app', level: 'warn', code: 'APP_INSTALLED_PLUGINS_FAILED' });
			}, 15_000);
			this.#phase.signal.addEventListener('abort', () => clearTimeout(deadline), { once: true });
			this.#connect();
			this.#entered?.(signal);
		} else void this.#startPrelogin(this.#phase.signal, wasAuthenticated);
	}

	#finishDesktopStart(): void {
		// 已登录时的回跳可能用于绑定账户。先让插件在激活时处理自己的返回参数，
		// 再于首次同步结束、失败或超时时清理路由。此流程不会发起匿名登录。
		if (this.#resumingLogin.value) this.#finishLoginRedirect(location.pathname);
		this.#desktopPluginsReady.value = true;
	}

	#connect(): void {
		let state: StateClient | undefined;
		try {
			const client = new StateClient({
				log: this.services.log,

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
			this.plugins.source.connect(client, () => {
				if (!this.services.signal.aborted && this.#state.value === client) this.#finishDesktopStart();
			});
			this.#state.value = client;
			client.open();
		} catch {
			this.#state.value = undefined;
			state?.close();
			this.#finishDesktopStart();
			this.services.log.report({ source: 'app', level: 'error', code: 'APP_INSTALLED_PLUGINS_FAILED' });
		}
	}

	#checkSession(): Promise<void> {
		const signal = this.#phase?.signal ?? this.services.signal;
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
			await this.services.auth.reconcileSession(AbortSignal.any([signal, AbortSignal.timeout(8000)]));
			if (signal.aborted || !recovering || recovering !== this.#recoveringState) return;
			this.#recoveringState = undefined;
			this.#connect();
		} catch {
			if (signal.aborted) return;
			if (this.services.auth.state.value === undefined && !this.sessionUnavailable)
				this.#initialReadFailures.value++;
			// Mobile browsers can resume the page before the connection is usable.
			this.#sessionRetry = setTimeout(() => void this.#checkSession(), 3000);
		}
	}

	async #startPrelogin(signal: AbortSignal, reset: boolean): Promise<void> {
		// 退出会话先清理旧实例。登录时由会话快照接管，已加载的公开实例继续使用。
		if (reset) await this.plugins.source.reset();
		if (signal.aborted) return;
		if (this.services.auth.hasPluginMethods) this.plugins.prepare();

		let timer: ReturnType<typeof setTimeout> | undefined;
		signal.addEventListener('abort', () => clearTimeout(timer), { once: true });

		// Bound the whole callback wait, including retries while the catalog is offline.
		const redirectDeadline = this.#resumingLogin.value ? AbortSignal.timeout(15_000) : undefined;

		const refresh = async (readAuth: boolean) => {
			const preloginSignal = AbortSignal.any([
				signal,
				this.#resumingLogin.value && redirectDeadline ? redirectDeadline : AbortSignal.timeout(15_000),
			]);
			const prelogin = this.plugins.source.refreshPrelogin(preloginSignal);
			const results = await Promise.allSettled([
				readAuth ? this.#checkSession() : undefined,
				this.#resumingLogin.value
					? pTimeout(prelogin, { milliseconds: Infinity, signal: preloginSignal })
					: prelogin,
			]);
			if (signal.aborted) return;
			this.#preloginPending.value = false;
			if (results.some(({ status }) => status === 'rejected'))
				this.services.log.report({ source: 'app', level: 'warn', code: 'APP_PRELOGIN_REFRESH_FAILED' });
			if (this.#resumingLogin.value) {
				if (results[1]?.status === 'fulfilled') await this.#resumeLogin();
				else if (redirectDeadline?.aborted) {
					this.#finishLoginRedirect(location.pathname);
					this.services.auth.reportFailure(new CodedError('AUTH_METHOD_UNAVAILABLE'));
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
			await this.services.auth.resumePluginLogin(id, search, this.plugins.loginEntries);
		} catch (cause) {
			this.services.auth.reportFailure(cause);
		} finally {
			this.#finishLoginRedirect(pathname);
		}
	}

	#finishLoginRedirect(pathname: string): void {
		if (location.pathname === pathname && loginRedirectRoute.test(pathname))
			history.replaceState(history.state, '', this.services.auth.state.value?.account ? '/' : '/login');
		this.#resumingLogin.value = false;
	}
}
