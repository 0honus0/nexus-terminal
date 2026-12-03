import { WindowLauncher } from '../../window/browser/window-plugin-api.js';
import pTimeout from 'p-timeout';
import { shallowRef, watch, type WatchHandle } from 'vue';
import { AuthApi } from '../../auth/browser/auth-api.js';
import { LogApi, LogWriter } from '../../log/browser/log-api.js';
import { MarketplaceFrontendSource } from '../../marketplace/browser/marketplace-frontend-api.js';
import { PluginRuntime } from '../../plugin/plugin-api.browser.js';
import { StateClient } from '../../state/browser/state-api.js';
import { CodedError } from '../../utils/error.js';

const loginRedirectRoute = /^\/login\/([a-zA-Z0-9][\w-]*)\/callback$/u;

/** 浏览器本体负责装配。各插件只取得绑定到当前实例的 ctx.app。 */
export class App {
	readonly log = new LogApi(new LogWriter());
	readonly #controller = new AbortController();
	readonly auth = new AuthApi(this.#controller.signal, this.log);
	readonly windows = new WindowLauncher();
	readonly #plugins = new PluginRuntime({
		services: {
			log: this.log,

			state: () => this.#state.value,

			windows: this.windows,
		},
	});
	readonly #source = new MarketplaceFrontendSource({
		log: this.log,

		sync: (targets) => this.#plugins.sync(targets),

		loadEntry: async (href, signal) => {
			await this.#prepareImports();
			signal.throwIfAborted();
			return import(/* @vite-ignore */ href);
		},
	});
	#imports: Promise<void> | undefined;
	#stopAuth: WatchHandle | undefined;
	#phase: AbortController | undefined;
	readonly #state = shallowRef<StateClient>();
	readonly #desktopPluginsReady = shallowRef(false);
	readonly #resumingLogin = shallowRef(loginRedirectRoute.test(location.pathname) && !!location.search);

	get contributions() {
		return this.#plugins.contributions;
	}

	get state(): Pick<StateClient, 'subscribe'> | undefined {
		return this.#state.value;
	}

	get desktopPluginsReady(): boolean {
		return this.#desktopPluginsReady.value;
	}

	get resumingLogin(): boolean {
		return this.#resumingLogin.value;
	}

	get pluginRuntime() {
		return this.#source.runtime;
	}

	/** 认证状态决定插件清单来源。登录前后的同一修订可以复用加载器与实例。 */
	start(): Promise<void> {
		this.#controller.signal.throwIfAborted();
		this.#stopAuth ??= watch(
			() => {
				const state = this.auth.state.value;
				return state && (state.account?.id ?? null);
			},
			(account, previous) => {
				if (account !== undefined) this.#enter(account, previous === 'owner');
			},
			{ immediate: true, flush: 'sync' },
		);
		return this.auth.refresh().catch((cause: unknown) => {
			if (this.#resumingLogin.value) this.#finishLoginRedirect(location.pathname);
			throw cause;
		});
	}

	close(): Promise<void> {
		this.#controller.abort();
		this.#stopAuth?.();
		this.#phase?.abort();
		this.#state.value?.close();
		return this.#plugins.close();
	}

	/** 和登录请求或状态订阅并行，实际入口加载时统一等待共享模块。 */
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
		this.#state.value?.close();
		this.#state.value = undefined;
		this.#desktopPluginsReady.value = false;
		if (account) {
			this.#resumingLogin.value = false;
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

				onSessionExpired: () => void this.#recoverSession(client),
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

	async #recoverSession(client: StateClient): Promise<void> {
		const signal = this.#phase?.signal;
		if (!signal || signal.aborted || this.#state.value !== client) return;
		try {
			await this.auth.reconcileSession(signal);
			if (!signal.aborted && this.#state.value === client && this.auth.state.value?.account) this.#connect();
		} catch {
			if (!signal.aborted && this.#state.value === client) this.auth.expire();
		}
	}

	async #startPrelogin(signal: AbortSignal, reset: boolean): Promise<void> {
		// 退出会话先清理旧实例。登录时由会话快照接管，已加载的公开实例继续使用。
		if (reset) await this.#source.reset();
		if (signal.aborted) return;

		let timer: ReturnType<typeof setTimeout> | undefined;
		signal.addEventListener('abort', () => clearTimeout(timer), { once: true });

		const refresh = async (readAuth: boolean) => {
			const prelogin = this.#source.refreshPrelogin(signal);
			const results = await Promise.allSettled([
				readAuth ? this.auth.refresh(signal) : undefined,
				this.#resumingLogin.value ? pTimeout(prelogin, { milliseconds: 15_000, signal }) : prelogin,
			]);
			if (signal.aborted) return;
			if (results.some(({ status }) => status === 'rejected'))
				this.log.report({ source: 'app', level: 'warn', code: 'APP_PRELOGIN_REFRESH_FAILED' });
			if (this.#resumingLogin.value) await this.#resumeLogin();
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
