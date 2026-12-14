import { computed, ref, shallowReadonly, shallowRef } from 'vue';
import { promiseTimeout } from '@vueuse/core';
import pTimeout from 'p-timeout';
import { HttpProblemSchema } from '../http/http-problem-http-types.js';
import type { LogApi } from '../log/log-api.js';
import { CodedError } from '../errors/error-api.js';
import {
	AuthCredentialsSchema,
	AuthStateSchema,
	authInitializePath,
	authLoginPath,
	authLogoutPath,
	authPasswordPath,
	authStatePath,
	type AuthCredentials,
	type AuthChangePassword,
	type AuthState,
} from './auth-http-types.js';
import { pluginLoginMethods } from './auth-methods.js';
import type { PluginContributionList } from '../../plugin/runtime/plugin-browser-api.js';
import type { AuthLoginContribution } from './auth-plugin-api.js';

export { default as AuthPage } from './AuthPage.vue';

export { authMessages } from './auth-messages.js';

const authRequestTimeout = 15_000;

/** 认证事实来自服务端状态。旧查询不能覆盖一次已确认的会话变更。 */
export class AuthApi {
	readonly #state = shallowRef<AuthState>();
	readonly state = shallowReadonly(this.#state);
	readonly #reads = ref(0);
	readonly checking = computed(() => this.#reads.value > 0);
	readonly #signal: AbortSignal;
	readonly #log: Pick<LogApi, 'report'>;
	#revision = 0;
	#published = 0;
	#passwordChange: Promise<void> | undefined;

	constructor(signal: AbortSignal, log: Pick<LogApi, 'report'>) {
		this.#signal = signal;
		this.#log = log;
	}

	async refresh(signal: AbortSignal = this.#signal): Promise<void> {
		const lifetime = AbortSignal.any([signal, this.#signal, AbortSignal.timeout(authRequestTimeout)]);
		lifetime.throwIfAborted();
		const revision = ++this.#revision;
		this.#reads.value++;
		try {
			const response = await this.#request(authStatePath, { signal: lifetime, cache: 'no-store' });
			const state = AuthStateSchema.parse(await response.json());
			lifetime.throwIfAborted();
			if (revision <= this.#published) return;
			this.#published = revision;
			this.#state.value = state;
		} finally {
			this.#reads.value--;
		}
	}

	async signIn(credentials: AuthCredentials, signal: AbortSignal): Promise<void> {
		const state = this.#state.value;
		if (!state) throw new CodedError('AUTH_STATE_READ_FAILED');
		const { success, data } = AuthCredentialsSchema.safeParse(credentials);
		if (!success) throw new CodedError('AUTH_CREDENTIALS_REQUIRED');
		await this.#change(state.initialized ? authLoginPath : authInitializePath, data, signal);
	}

	get hasPluginMethods(): boolean {
		const state = this.#state.value;
		return !!state?.initialized && state.methods.some(({ pluginId }) => pluginId !== null);
	}

	async resumePluginLogin(id: string, query: string, contributions: PluginContributionList): Promise<void> {
		this.#signal.throwIfAborted();
		if (this.#state.value?.account) throw new CodedError('AUTH_METHOD_UNAVAILABLE');
		const match = pluginLoginMethods(this.#state.value, contributions.value).find(
			({ button }) => button?.entry.id === id,
		)?.button;
		if (!match?.entry.resume) throw new CodedError('AUTH_METHOD_UNAVAILABLE');
		const { baseURL, entry } = match;
		const resume = match.entry.resume;
		const attempt = new AbortController();
		const signal = AbortSignal.any([
			this.#signal,
			attempt.signal,
			entry.lifetime.signal,
			AbortSignal.timeout(35_000),
		]);
		try {
			await pTimeout(
				this.runPluginLogin(baseURL, signal, (action) => resume(action, query)),
				{
					milliseconds: Infinity,
					signal,
				},
			);
		} finally {
			// 回跳已返回或失败后，不再接受插件迟到的完成回调。
			attempt.abort();
		}
	}

	async runPluginLogin(baseURL: string, signal: AbortSignal, run: AuthLoginContribution['start']): Promise<void> {
		signal.throwIfAborted();
		const url = URL.parse(baseURL, location.origin);
		if (!url || url.origin !== location.origin || !url.pathname.startsWith('/api/auth/plugins/'))
			throw new CodedError('AUTH_METHOD_UNAVAILABLE');
		await run({
			baseURL,
			signal,

			onComplete: () => this.#confirmPluginSession(signal),
		});
	}

	logout(): Promise<void> {
		return this.#change(authLogoutPath, {}, this.#signal);
	}

	changePassword(input: AuthChangePassword): Promise<void> {
		if (this.#passwordChange) return Promise.reject(new CodedError('AUTH_BUSY'));
		this.#passwordChange = this.#change(authPasswordPath, input, this.#signal).finally(() => {
			this.#passwordChange = undefined;
		});
		return this.#passwordChange;
	}

	async reconcileSession(signal: AbortSignal): Promise<void> {
		const active = AbortSignal.any([signal, this.#signal]);
		active.throwIfAborted();
		if (this.#passwordChange)
			await pTimeout(
				this.#passwordChange.catch(() => undefined),
				{ milliseconds: Infinity, signal: active },
			);
		await this.refresh(active);
	}

	reportFailure(cause: unknown): void {
		if (this.#signal.aborted) return;
		const code = cause instanceof CodedError ? cause.code : 'AUTH_REQUEST_FAILED';
		this.#log.report({ source: 'auth', level: 'error', code, userVisible: true });
	}

	async #confirmPluginSession(signal: AbortSignal): Promise<void> {
		const lifetime = AbortSignal.any([signal, this.#signal]);
		lifetime.throwIfAborted();
		this.#published = ++this.#revision;
		for (let attempt = 0; ; attempt++) {
			try {
				await this.refresh(AbortSignal.any([lifetime, AbortSignal.timeout(4000)]));
				if (this.#state.value?.account) return;
				throw new CodedError('AUTH_STATE_READ_FAILED');
			} catch (cause) {
				lifetime.throwIfAborted();
				if (attempt === 2) throw cause;
			}
			await pTimeout(promiseTimeout(1000), { milliseconds: Infinity, signal: lifetime });
		}
	}

	async #change(path: string, input: object, signal: AbortSignal): Promise<void> {
		const lifetime = AbortSignal.any([signal, this.#signal]);
		lifetime.throwIfAborted();
		try {
			const response = await this.#request(path, {
				method: 'POST',
				// 提交超时后需要以独立时限核对会话，不能取消整个操作。
				signal: AbortSignal.any([lifetime, AbortSignal.timeout(authRequestTimeout)]),
				headers: { 'content-type': 'application/json' },
				body: JSON.stringify(input),
			});
			await response.body?.cancel();
		} catch (cause) {
			// 网络中断时会话可能已写入，核对状态仍由宿主完成。
			if (lifetime.aborted) throw cause;
			if (cause instanceof CodedError && cause.code !== 'AUTH_ALREADY_INITIALIZED') throw cause;
			const initializing = path === authInitializePath;
			if ((path === authLoginPath || (initializing && !(cause instanceof CodedError))) && 'username' in input) {
				// Login and initial setup both establish this browser's session.
				// Only an authoritative read of the submitted account confirms a lost receipt.
				try {
					await this.refresh(lifetime);
				} catch {
					lifetime.throwIfAborted();
					throw new CodedError('AUTH_LOGIN_UNCONFIRMED', { cause });
				}
				lifetime.throwIfAborted();
				const session = this.#state.value;
				if (
					(!initializing || session?.initialized) &&
					session?.account &&
					session.account.username === input.username
				)
					return;
				throw new CodedError('AUTH_LOGIN_UNCONFIRMED', { cause });
			}
			const reconciled = await this.refresh(lifetime).then(
				() => true,
				() => false,
			);
			// A missing receipt is not a failed sign-out once this browser's
			// session has been explicitly confirmed signed out.
			if (path === authLogoutPath && reconciled && !lifetime.aborted && this.#state.value?.account === null)
				return;
			throw cause;
		}
		lifetime.throwIfAborted();
		this.#published = ++this.#revision;
		await this.refresh(lifetime);
	}

	async #request(path: string, options: RequestInit): Promise<Response> {
		const response = await fetch(`/api${path}`, options);
		if (response.ok) return response;
		const problem = HttpProblemSchema.safeParse(await response.json().catch(() => undefined));
		throw new CodedError(problem.success ? problem.data.code : 'AUTH_REQUEST_FAILED');
	}
}
