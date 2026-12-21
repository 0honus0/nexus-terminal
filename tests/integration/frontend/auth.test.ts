import { register as registerMarketplace } from '../../../frontend/app/marketplace/module-api.js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { markRaw, shallowRef } from 'vue';
import { createI18n } from 'vue-i18n';
import { z } from 'zod';
import { PluginHttpError } from '../../../sdk/browser/index.js';
import type { AuthLoginActionApi, AuthLoginEntry } from '../../../frontend/system/auth/auth-plugin-api.js';
import AuthPage from '../../../frontend/bootstrap/AuthPage.vue';
import { AuthApi, authMessages } from '../../../frontend/system/auth/auth-api.js';
import type { AuthState } from '../../../frontend/system/auth/auth-http-types.js';

const account = { id: 'owner', username: 'fixture' } as const;
const signedIn: AuthState = { initialized: true, account, methods: [] };
const signedOut: AuthState = { ...signedIn, account: null };

function fixture() {
	const signal = new AbortController();
	const log = { report: vi.fn() };
	const auth = new AuthApi(signal.signal, log);
	return { auth, signal, log };
}

afterEach(() => {
	vi.useRealTimers();
	vi.unstubAllGlobals();
});

describe('浏览器认证会话', () => {
	it.each([true, false])(
		'本地表单失败后保留用户名、隐藏并清空密码，且只提交一次 (initialized=%s)',
		async (initialized) => {
			const { auth, signal, log } = fixture();
			const request = Promise.withResolvers<Response>();
			const fetch = vi
				.fn<typeof globalThis.fetch>()
				.mockResolvedValueOnce(Response.json({ ...signedOut, initialized }))
				.mockReturnValueOnce(request.promise);
			vi.stubGlobal('fetch', fetch);
			await auth.refresh();
			const i18n = createI18n({ legacy: false, locale: 'en', messages: authMessages });
			const wrapper = mount(AuthPage, {
				attachTo: document.body,
				props: { auth: markRaw(auth), loginEntries: shallowRef([]), preloginPending: false },
				global: { plugins: [i18n] },
			});
			try {
				const username = wrapper.get<HTMLInputElement>('input[name="username"]');
				const password = wrapper.get<HTMLInputElement>('input[name="password"]');
				const reveal = wrapper.get('.auth-password-toggle');
				expect(password.attributes('autocomplete')).toBe(initialized ? 'current-password' : 'new-password');
				await username.setValue('fixture');
				await password.setValue('example');
				await reveal.trigger('click');
				expect(password.attributes('type')).toBe('text');
				expect(reveal.attributes('aria-pressed')).toBe('true');
				i18n.global.locale.value = 'zh';
				await flushPromises();
				expect(reveal.attributes('aria-label')).toBe('隐藏密码');
				expect(password.element.value).toBe('example');
				await Promise.all([wrapper.get('form').trigger('submit'), wrapper.get('form').trigger('submit')]);
				expect(fetch).toHaveBeenCalledTimes(2);
				expect(fetch.mock.calls[1][0]).toBe(initialized ? '/api/auth/login' : '/api/auth/initialize');
				expect(wrapper.get('button[type="submit"]').attributes('aria-busy')).toBe('true');
				expect(password.attributes('type')).toBe('password');
				request.resolve(
					Response.json(
						{ type: 'about:blank', status: 401, code: 'AUTH_INVALID_CREDENTIALS' },
						{ status: 401 },
					),
				);
				await flushPromises();
				expect(password.element.value).toBe('');
				expect(username.element.value).toBe('fixture');
				expect(password.element.disabled).toBe(false);
				expect(document.activeElement).toBe(password.element);
				expect(log.report).toHaveBeenCalledExactlyOnceWith(
					expect.objectContaining({ code: 'AUTH_INVALID_CREDENTIALS', userVisible: true }),
				);
			} finally {
				wrapper.unmount();
				signal.abort();
			}
		},
	);

	it('服务端撤销会话后丢弃迟到的已登录状态', async () => {
		const late = Promise.withResolvers<Response>();
		const fetch = vi
			.fn<typeof globalThis.fetch>()
			.mockResolvedValueOnce(Response.json(signedIn))
			.mockReturnValueOnce(late.promise)
			.mockResolvedValueOnce(Response.json(signedOut));
		vi.stubGlobal('fetch', fetch);
		const { auth, signal } = fixture();
		try {
			await auth.refresh();
			const pending = auth.refresh();
			expect(auth.checking.value).toBe(true);
			await auth.reconcileSession(signal.signal);
			late.resolve(Response.json(signedIn));
			await pending;
			expect(auth.state.value).toEqual(signedOut);
			expect(auth.checking.value).toBe(false);
		} finally {
			signal.abort();
		}
	});

	it('保留短暂查询失败的会话，恢复后再发布服务端状态', async () => {
		vi.stubGlobal(
			'fetch',
			vi
				.fn<typeof globalThis.fetch>()
				.mockResolvedValueOnce(Response.json(signedIn))
				.mockRejectedValueOnce(new TypeError('connection interrupted'))
				.mockResolvedValueOnce(Response.json(signedOut)),
		);
		const { auth, signal } = fixture();
		try {
			await auth.refresh();
			await expect(auth.reconcileSession(signal.signal)).rejects.toThrow('connection interrupted');
			expect(auth.state.value).toEqual(signedIn);
			await auth.reconcileSession(signal.signal);
			expect(auth.state.value).toEqual(signedOut);
		} finally {
			signal.abort();
		}
	});

	it('登录响应中断时核对服务端会话，不重放认证请求', async () => {
		const fetch = vi
			.fn<typeof globalThis.fetch>()
			.mockResolvedValueOnce(Response.json(signedOut))
			.mockRejectedValueOnce(new TypeError('connection interrupted'))
			.mockResolvedValueOnce(Response.json(signedIn));
		vi.stubGlobal('fetch', fetch);
		const { auth, signal } = fixture();
		try {
			await auth.refresh();
			await expect(
				auth.signIn({ username: account.username, password: 'fixture password' }, signal.signal),
			).resolves.toBeUndefined();
			expect(auth.state.value).toEqual(signedIn);
			expect(fetch.mock.calls.map(([, options]) => options?.method ?? 'GET')).toEqual(['GET', 'POST', 'GET']);
		} finally {
			signal.abort();
		}
	});

	it.each([signedOut, { ...signedIn, account: { ...account, username: 'another' } }])(
		'登录回执丢失且会话不匹配时不宣布成功或重发',
		async (state) => {
			const fetch = vi
				.fn<typeof globalThis.fetch>()
				.mockResolvedValueOnce(Response.json(signedOut))
				.mockRejectedValueOnce(new TypeError('connection interrupted'))
				.mockResolvedValueOnce(Response.json(state));
			vi.stubGlobal('fetch', fetch);
			const { auth, signal } = fixture();
			try {
				await auth.refresh();
				await expect(
					auth.signIn({ username: account.username, password: 'fixture' }, signal.signal),
				).rejects.toMatchObject({ code: 'AUTH_LOGIN_UNCONFIRMED' });
				expect(fetch.mock.calls.map(([, options]) => options?.method ?? 'GET')).toEqual(['GET', 'POST', 'GET']);
			} finally {
				signal.abort();
			}
		},
	);

	it('本地登录提交和会话核对各自限时，超时后不重发登录', async () => {
		const { auth, signal } = fixture();
		const fetch = vi
			.fn<typeof globalThis.fetch>()
			.mockResolvedValueOnce(Response.json(signedOut))
			.mockImplementation(
				(_url, init) =>
					new Promise<Response>((_, reject) => {
						init?.signal?.addEventListener('abort', () => reject(init.signal?.reason), { once: true });
					}),
			);
		vi.stubGlobal('fetch', fetch);
		try {
			await auth.refresh();
			const post = new AbortController();
			const check = new AbortController();
			vi.spyOn(AbortSignal, 'timeout').mockReturnValueOnce(post.signal).mockReturnValueOnce(check.signal);
			const rejected = vi.fn();
			const login = auth
				.signIn({ username: account.username, password: 'fixture password' }, signal.signal)
				.catch(rejected);
			const timeout = new DOMException('Request timed out', 'TimeoutError');
			post.abort(timeout);
			await flushPromises();
			expect(fetch.mock.calls.map(([, options]) => options?.method ?? 'GET')).toEqual(['GET', 'POST', 'GET']);
			expect(auth.checking.value).toBe(true);
			check.abort(timeout);
			await flushPromises();
			expect(rejected).toHaveBeenCalledExactlyOnceWith(
				expect.objectContaining({ code: 'AUTH_LOGIN_UNCONFIRMED', cause: timeout }),
			);
			await login;
			expect(auth.checking.value).toBe(false);
			expect(auth.state.value).toEqual(signedOut);
		} finally {
			signal.abort();
		}
	});

	it('插件登录超过交互时限即恢复本地登录，迟到的完成回调无效', async () => {
		vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
		const { auth, signal, log } = fixture();
		const method = {
			id: 'fixture',
			pluginId: 'fixture',
			label: 'Fixture',
			baseURL: '/api/auth/plugins/Zml4dHVyZQ/fixture/',
		};
		const fetch = vi
			.fn<typeof globalThis.fetch>()
			.mockResolvedValueOnce(Response.json({ ...signedOut, methods: [method] }));
		vi.stubGlobal('fetch', fetch);
		await auth.refresh();
		const pending = Promise.withResolvers<void>();
		const start = vi.fn((_action: AuthLoginActionApi) => pending.promise);
		const entry = {
			...method,
			signal: signal.signal,
			start,
		} satisfies AuthLoginEntry;
		const wrapper = mount(AuthPage, {
			props: { auth: markRaw(auth), loginEntries: shallowRef([entry]), preloginPending: false },
			global: { plugins: [createI18n({ legacy: false, locale: 'en', messages: authMessages })] },
		});
		try {
			await wrapper.get('.auth-method').trigger('click');
			const action = start.mock.calls[0]![0];
			await vi.advanceTimersByTimeAsync(300_000);
			expect(action.signal.aborted).toBe(false);
			expect(wrapper.get('form').attributes('aria-busy')).toBe('true');
			await vi.advanceTimersByTimeAsync(60_000);
			expect(action.signal.aborted).toBe(true);
			expect(wrapper.get('form').attributes('aria-busy')).toBe('false');
			expect(wrapper.get('button[type=submit]').attributes('disabled')).toBeUndefined();
			expect(log.report).toHaveBeenCalledExactlyOnceWith(
				expect.objectContaining({ code: 'AUTH_REQUEST_FAILED', userVisible: true }),
			);
			await expect(action.onComplete()).rejects.toMatchObject({ name: 'AbortError' });
			expect(fetch).toHaveBeenCalledTimes(1);
		} finally {
			wrapper.unmount();
			pending.resolve();
			signal.abort();
		}
	});

	it.each([
		['网络中断', () => Promise.reject(new TypeError('connection interrupted'))],
		['会话尚未可见', () => Promise.resolve(Response.json(signedOut))],
	])('插件登录确认遇到%s时重新查询会话', async (_reason, lookup) => {
		vi.useFakeTimers();
		const fetch = vi
			.fn<typeof globalThis.fetch>()
			.mockResolvedValueOnce(Response.json(signedOut))
			.mockImplementationOnce(lookup)
			.mockResolvedValueOnce(Response.json(signedIn));
		vi.stubGlobal('fetch', fetch);
		const { auth, signal } = fixture();
		try {
			await auth.refresh();
			const login = auth
				.runPluginLogin('/api/auth/plugins/Zml4dHVyZQ/fixture/', signal.signal, (action) => action.onComplete())
				.catch((cause: unknown) => cause);
			await vi.advanceTimersByTimeAsync(1000);
			expect(await login).toBeUndefined();
			expect(auth.state.value).toEqual(signedIn);
			expect(fetch.mock.calls.map(([path]) => path)).toEqual(Array(3).fill('/api/auth/state'));
		} finally {
			signal.abort();
		}
	});

	it('取消插件登录立即结束等待，并停止确认查询', async () => {
		vi.useFakeTimers();
		const fetch = vi.fn<typeof globalThis.fetch>().mockRejectedValueOnce(new TypeError('connection interrupted'));
		vi.stubGlobal('fetch', fetch);
		const { auth, signal } = fixture();
		const view = new AbortController();
		const reason = new DOMException('Login cancelled', 'AbortError');
		const cancelled = vi.fn();
		const login = auth
			.runPluginLogin('/api/auth/plugins/Zml4dHVyZQ/fixture/', view.signal, (action) => action.onComplete())
			.catch(cancelled);
		try {
			await vi.advanceTimersByTimeAsync(0);
			view.abort(reason);
			await vi.advanceTimersByTimeAsync(0);
			expect(cancelled).toHaveBeenCalledExactlyOnceWith(reason);
		} finally {
			signal.abort();
			await vi.advanceTimersByTimeAsync(1000);
			await login;
		}
		expect(fetch).toHaveBeenCalledTimes(1);
	});

	it('取消旧视图读取后不交付迟到的账户状态', async () => {
		const late = Promise.withResolvers<Response>();
		vi.stubGlobal('fetch', vi.fn<typeof globalThis.fetch>().mockReturnValue(late.promise));
		const { auth, signal } = fixture();
		const view = new AbortController();
		try {
			const pending = auth.refresh(view.signal);
			view.abort();
			late.resolve(Response.json(signedIn));
			await expect(pending).rejects.toMatchObject({ name: 'AbortError' });
			expect(auth.state.value).toBeUndefined();
			expect(auth.checking.value).toBe(false);
		} finally {
			signal.abort();
		}
	});

	it('并发改密不会共享上次的成功结果，原请求结束后可重新提交', async () => {
		const saving = Promise.withResolvers<Response>();
		const fetch = vi
			.fn<typeof globalThis.fetch>()
			.mockReturnValueOnce(saving.promise)
			.mockResolvedValueOnce(Response.json(signedIn))
			.mockResolvedValueOnce(new Response(null, { status: 204 }))
			.mockResolvedValueOnce(Response.json(signedIn));
		vi.stubGlobal('fetch', fetch);
		const { auth, signal, log } = fixture();
		const input = { currentPassword: 'first password', newPassword: 'second password' };
		const first = auth.changePassword({ currentPassword: 'initial password', newPassword: input.currentPassword });
		try {
			const second = auth.changePassword(input).catch((cause: unknown) => auth.reportFailure(cause));
			await flushPromises();
			expect(log.report).toHaveBeenCalledExactlyOnceWith(
				expect.objectContaining({ code: 'AUTH_BUSY', userVisible: true }),
			);
			await second;
			expect(fetch).toHaveBeenCalledTimes(1);
			saving.resolve(new Response(null, { status: 204 }));
			await first;
			await auth.changePassword(input);
			expect(fetch.mock.calls.map(([, options]) => options?.method ?? 'GET')).toEqual([
				'POST',
				'GET',
				'POST',
				'GET',
			]);
			expect(fetch.mock.calls[2]?.[1]?.body).toBe(JSON.stringify(input));
		} finally {
			saving.resolve(new Response(null, { status: 204 }));
			await first;
			signal.abort();
		}
	});

	it('取消会话核对时不等待独立的改密请求结束', async () => {
		const saving = Promise.withResolvers<Response>();
		const fetch = vi
			.fn<typeof globalThis.fetch>()
			.mockReturnValueOnce(saving.promise)
			.mockResolvedValueOnce(Response.json(signedIn));
		vi.stubGlobal('fetch', fetch);
		const { auth, signal } = fixture();
		const view = new AbortController();
		const reason = new DOMException('Session check cancelled', 'AbortError');
		const password = auth.changePassword({ currentPassword: 'fixture password', newPassword: 'new password' });
		const cancelled = vi.fn();
		const reconciling = auth.reconcileSession(view.signal).catch(cancelled);
		try {
			view.abort(reason);
			await flushPromises();
			expect(cancelled).toHaveBeenCalledExactlyOnceWith(reason);
			expect(fetch.mock.calls.map(([path]) => path)).toEqual(['/api/auth/password']);
		} finally {
			saving.resolve(new Response(null, { status: 204 }));
			await Promise.all([password, reconciling]);
			signal.abort();
		}
		expect(auth.state.value).toEqual(signedIn);
	});
});

describe('Unconfirmed sign-out receipt', () => {
	it('accepts only the latest signed-out state and does not replay sign-out', async () => {
		const { auth, signal } = fixture();
		const previous = Promise.withResolvers<Response>();
		const network = new TypeError('connection interrupted');
		const fetch = vi
			.fn<typeof globalThis.fetch>()
			.mockResolvedValueOnce(Response.json(signedIn))
			.mockReturnValueOnce(previous.promise)
			.mockRejectedValueOnce(network)
			.mockResolvedValueOnce(Response.json(signedOut));
		vi.stubGlobal('fetch', fetch);
		try {
			await auth.refresh();
			const older = auth.refresh();
			await expect(auth.logout()).resolves.toBeUndefined();
			previous.resolve(Response.json(signedIn));
			await older;
			expect(auth.state.value).toEqual(signedOut);
			expect(fetch.mock.calls.map(([, options]) => options?.method ?? 'GET')).toEqual([
				'GET',
				'GET',
				'POST',
				'GET',
			]);
		} finally {
			signal.abort();
		}
	});

	it.each(['signed-in', 'unknown', 'explicit-error'] as const)('does not infer sign-out from %s', async (result) => {
		const { auth, signal } = fixture();
		const network = new TypeError('connection interrupted');
		const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValueOnce(Response.json(signedIn));
		if (result === 'explicit-error') {
			fetch.mockResolvedValueOnce(
				Response.json({ type: 'about:blank', status: 500, code: 'HTTP_INTERNAL_ERROR' }, { status: 500 }),
			);
		} else {
			fetch.mockRejectedValueOnce(network);
			if (result === 'signed-in') fetch.mockResolvedValueOnce(Response.json(signedIn));
			else fetch.mockRejectedValueOnce(new TypeError('offline'));
		}
		vi.stubGlobal('fetch', fetch);
		try {
			await auth.refresh();
			const resultPromise = auth.logout();
			if (result === 'explicit-error')
				await expect(resultPromise).rejects.toMatchObject({ code: 'HTTP_INTERNAL_ERROR' });
			else await expect(resultPromise).rejects.toBe(network);
			expect(auth.state.value).toEqual(signedIn);
			expect(fetch.mock.calls.map(([, options]) => options?.method ?? 'GET')).toEqual(
				result === 'explicit-error' ? ['GET', 'POST'] : ['GET', 'POST', 'GET'],
			);
		} finally {
			signal.abort();
		}
	});
});

describe('Unconfirmed initial account receipt', () => {
	const setup = { ...signedOut, initialized: false };
	const username = '  fixture-é界  ';
	const initialized = { ...signedIn, account: { ...account, username } };

	it('uses a fresh current-browser session matching the submitted username exactly', async () => {
		const { auth, signal } = fixture();
		const fetch = vi
			.fn<typeof globalThis.fetch>()
			.mockResolvedValueOnce(Response.json(setup))
			.mockRejectedValueOnce(new TypeError('receipt interrupted'))
			.mockResolvedValueOnce(Response.json(initialized));
		vi.stubGlobal('fetch', fetch);
		try {
			await auth.refresh();
			await expect(auth.signIn({ username, password: 'fixture' }, signal.signal)).resolves.toBeUndefined();
			expect(auth.state.value).toEqual(initialized);
			expect(fetch.mock.calls.map(([url]) => url)).toEqual([
				'/api/auth/state',
				'/api/auth/initialize',
				'/api/auth/state',
			]);
		} finally {
			signal.abort();
		}
	});

	it.each([
		['only global initialization changed', signedOut],
		['the confirmed name differs', { ...initialized, account: { ...account, username: username.trim() } }],
		['the state is not initialized', { ...initialized, initialized: false }],
	] as const)('does not infer initial sign-in if %s', async (_name, result) => {
		const { auth, signal } = fixture();
		const fetch = vi
			.fn<typeof globalThis.fetch>()
			.mockResolvedValueOnce(Response.json(setup))
			.mockRejectedValueOnce(new TypeError('receipt interrupted'))
			.mockResolvedValueOnce(Response.json(result));
		vi.stubGlobal('fetch', fetch);
		try {
			await auth.refresh();
			await expect(auth.signIn({ username, password: 'fixture' }, signal.signal)).rejects.toMatchObject({
				code: 'AUTH_LOGIN_UNCONFIRMED',
			});
			expect(fetch.mock.calls.map(([url]) => url)).toEqual([
				'/api/auth/state',
				'/api/auth/initialize',
				'/api/auth/state',
			]);
		} finally {
			signal.abort();
		}
	});

	it('does not mask a definitive already-initialized rejection', async () => {
		const { auth, signal } = fixture();
		const fetch = vi
			.fn<typeof globalThis.fetch>()
			.mockResolvedValueOnce(Response.json(setup))
			.mockResolvedValueOnce(
				Response.json({ type: 'about:blank', status: 409, code: 'AUTH_ALREADY_INITIALIZED' }, { status: 409 }),
			)
			.mockResolvedValueOnce(Response.json(signedOut));
		vi.stubGlobal('fetch', fetch);
		try {
			await auth.refresh();
			await expect(auth.signIn({ username, password: 'fixture' }, signal.signal)).rejects.toMatchObject({
				code: 'AUTH_ALREADY_INITIALIZED',
			});
			expect(auth.state.value).toEqual(signedOut);
			expect(fetch.mock.calls.map(([url]) => url)).toEqual([
				'/api/auth/state',
				'/api/auth/initialize',
				'/api/auth/state',
			]);
		} finally {
			signal.abort();
		}
	});
});

describe('插件登录入口和回跳', () => {
	const method = {
		id: 'example',
		pluginId: '@fixture/auth',
		label: 'Example',
		baseURL: '/api/auth/plugins/QGZpeHR1cmUvYXV0aA/example/',
	};

	function loginEntry(pluginId = method.pluginId) {
		const lifetime = new AbortController();
		const resume = vi.fn(async (_action: AuthLoginActionApi, _query: string) => {});
		const entry = {
			id: method.id,
			label: method.label,
			pluginId,
			signal: lifetime.signal,
			start: vi.fn(),
			resume,
		} satisfies AuthLoginEntry;
		return { entry, lifetime, resume };
	}

	it('登录只允许服务端提供的同源目录和单个步骤', async () => {
		const { auth, signal } = fixture();
		const request = vi.fn();
		vi.stubGlobal('fetch', request);
		const run = vi.fn();
		for (const base of [
			'https://other.example' + method.baseURL,
			location.origin.replace('://', '://test@') + method.baseURL,
			'/api/auth/',
			'/api/auth/plugins/',
			'/api/plugins/abc/test/',
			method.baseURL.slice(0, -1),
			method.baseURL + '?',
			method.baseURL + '#',
			method.baseURL + '../other/',
		]) {
			await expect(auth.runPluginLogin(base, signal.signal, run)).rejects.toMatchObject({
				code: 'AUTH_METHOD_UNAVAILABLE',
			});
		}
		expect(run).not.toHaveBeenCalled();
		await auth.runPluginLogin(method.baseURL, signal.signal, async (action) => {
			expect(action).not.toHaveProperty('baseURL');
			for (const step of [
				'',
				'.',
				'..',
				'/start',
				'../other',
				'%2e%2e',
				'verify?x',
				'verify#',
				'https://other.example/',
			]) {
				await expect(action.http.json(step, z.unknown(), { body: {} })).rejects.toMatchObject({
					code: 'AUTH_METHOD_UNAVAILABLE',
				});
			}
		});
		expect(request).not.toHaveBeenCalled();
	});

	it('登录请求使用同源 POST，校验回执并复用 SDK 错误类型', async () => {
		const { auth, signal } = fixture();
		const request = vi
			.fn<typeof fetch>()
			.mockResolvedValueOnce(Response.json({ value: 'valid' }))
			.mockResolvedValueOnce(Response.json({ value: 42 }))
			.mockResolvedValueOnce(
				Response.json({ type: 'about:blank', status: 409, code: 'EXAMPLE_BUSY' }, { status: 409 }),
			);
		vi.stubGlobal('fetch', request);
		const schema = z.object({ value: z.string() });
		await auth.runPluginLogin(method.baseURL, signal.signal, async ({ http }) => {
			const options = { body: { id: 42 } };
			await expect(http.json('start', schema, options)).resolves.toEqual({ value: 'valid' });
			expect(request).toHaveBeenCalledWith(
				location.origin + method.baseURL + 'start',
				expect.objectContaining({
					method: 'POST',
					credentials: 'same-origin',
					mode: 'same-origin',
					redirect: 'error',
					headers: { 'content-type': 'application/json' },
					body: '{"id":42}',
				}),
			);
			await expect(http.json('start', schema, options)).rejects.toBeInstanceOf(z.ZodError);
			const failure = await http.json('finish', schema, options).catch((error: unknown) => error);
			expect(failure).toBeInstanceOf(PluginHttpError);
			expect(failure).toMatchObject({ status: 409, code: 'EXAMPLE_BUSY' });
		});
	});

	it('单次登录请求在读取正文时超时，不影响本次操作，结束后客户端失效', async () => {
		const { auth, signal } = fixture();
		const deadline = new AbortController();
		const reason = new DOMException('deadline', 'TimeoutError');
		const response = Response.json({});
		vi.spyOn(response, 'json').mockImplementation(async () => {
			deadline.abort(reason);
			return {};
		});
		const request = vi.fn<typeof fetch>().mockResolvedValueOnce(response).mockResolvedValueOnce(Response.json({}));
		vi.stubGlobal('fetch', request);
		let saved!: AuthLoginActionApi;
		await auth.runPluginLogin(method.baseURL, signal.signal, async (action) => {
			saved = action;
			await expect(action.http.json('start', z.unknown(), { body: {}, signal: deadline.signal })).rejects.toBe(
				reason,
			);
			expect(action.signal.aborted).toBe(false);
			await expect(action.http.json('start', z.unknown(), { body: {} })).resolves.toEqual({});
		});
		await expect(saved.http.json('finish', z.unknown(), { body: {} })).rejects.toMatchObject({
			name: 'AbortError',
		});
		expect(request).toHaveBeenCalledTimes(2);
	});

	it('仅为当前可用插件显示入口，回跳使用同一实例和服务端地址', async () => {
		const { auth, signal } = fixture();
		const active = loginEntry();
		const foreign = loginEntry('@fixture/other');
		const stopped = loginEntry();
		stopped.lifetime.abort();
		const loginEntries = shallowRef([foreign.entry, stopped.entry]);
		const fetch = vi.fn().mockResolvedValueOnce(Response.json({ ...signedOut, methods: [method] }));
		vi.stubGlobal('fetch', fetch);
		await auth.refresh();
		const wrapper = mount(AuthPage, {
			props: { auth: markRaw(auth), loginEntries, preloginPending: false },
			global: { plugins: [createI18n({ legacy: false, locale: 'en', messages: authMessages })] },
		});
		try {
			expect(wrapper.find('.auth-method').exists()).toBe(false);
			await expect(auth.resumePluginLogin(method.id, '?opaque', loginEntries)).rejects.toMatchObject({
				code: 'AUTH_METHOD_UNAVAILABLE',
			});
			loginEntries.value = [...loginEntries.value, active.entry];
			await flushPromises();
			expect(wrapper.findAll('.auth-method')).toHaveLength(1);
			await auth.resumePluginLogin(method.id, '?opaque', loginEntries);
			expect(active.resume).toHaveBeenCalledExactlyOnceWith(
				expect.objectContaining({ http: expect.objectContaining({ json: expect.any(Function) }) }),
				'?opaque',
			);
			expect(foreign.resume).not.toHaveBeenCalled();
			expect(stopped.resume).not.toHaveBeenCalled();
			await expect(active.resume.mock.calls[0][0].onComplete()).rejects.toMatchObject({ name: 'AbortError' });
			expect(fetch).toHaveBeenCalledTimes(1);
			loginEntries.value = [active.entry, loginEntry().entry];
			await flushPromises();
			expect(wrapper.find('.auth-method').exists()).toBe(false);
			await expect(auth.resumePluginLogin(method.id, '?opaque', loginEntries)).rejects.toMatchObject({
				code: 'AUTH_METHOD_UNAVAILABLE',
			});
		} finally {
			wrapper.unmount();
			signal.abort();
		}
	});

	it.each(['plugin', 'deadline'] as const)('回跳等待因 %s 失效时中止，忽略迟到结果', async (source) => {
		const { auth, signal } = fixture();
		const { entry, lifetime, resume } = loginEntry();
		const fetch = vi.fn().mockResolvedValueOnce(Response.json({ ...signedOut, methods: [method] }));
		vi.stubGlobal('fetch', fetch);
		await auth.refresh();
		const deadline = new AbortController();
		vi.spyOn(AbortSignal, 'timeout').mockReturnValueOnce(deadline.signal);
		const wait = Promise.withResolvers<void>();
		resume.mockReturnValueOnce(wait.promise);
		try {
			const task = auth.resumePluginLogin(method.id, '?opaque', shallowRef([entry]));
			const action = resume.mock.calls[0][0];
			if (source === 'plugin') lifetime.abort();
			else deadline.abort(new DOMException('Expired', 'TimeoutError'));
			await expect(task).rejects.toMatchObject({ name: source === 'plugin' ? 'AbortError' : 'TimeoutError' });
			expect(action.signal.aborted).toBe(true);
			await expect(action.onComplete()).rejects.toBeDefined();
			expect(fetch).toHaveBeenCalledTimes(1);
		} finally {
			wait.resolve();
			signal.abort();
		}
	});

	it('已登录回跳保留参数至首次插件同步完成，同一会话复用清单，注销取消读取', async () => {
		const { Application } = await import('../../../frontend/bootstrap/application.js');
		const { StateClient } = await import('../../../frontend/system/state/state-api.js');
		vi.spyOn(StateClient.prototype, 'open').mockImplementation(() => {});
		const { PluginFrontendSource } = await import('../../../frontend/plugin/registry/plugin-source-api.js');
		let activated!: () => void;
		vi.spyOn(PluginFrontendSource.prototype, 'connect').mockImplementation((_, synced) => {
			activated = synced;
		});
		const prior = location.href;
		history.replaceState(history.state, '', '/login/example/callback?opaque');
		const app = new Application();
		const reads: AbortSignal[] = [];
		registerMarketplace(app);
		const pending = Promise.withResolvers<Response>();
		let session = signedIn;
		vi.stubGlobal(
			'fetch',
			vi.fn(async (path: string, options: RequestInit) => {
				if (path === '/api/auth/state') return Response.json(session);
				if (path === '/api/auth/logout') {
					session = signedOut;
					return new Response(null, { status: 204 });
				}
				if (path.endsWith('/manager/plugins')) {
					reads.push(options.signal!);
					return pending.promise;
				}
				return Response.json({ items: [] });
			}),
		);
		const resume = vi.spyOn(app.context.auth, 'resumePluginLogin');
		try {
			await app.start();
			expect(app.context.session.resumingLogin).toBe(true);
			expect(location.pathname + location.search).toBe('/login/example/callback?opaque');
			activated();
			expect(app.context.session.resumingLogin).toBe(false);
			expect(location.pathname + location.search).toBe('/');
			expect(resume).not.toHaveBeenCalled();
			const inventory = app.context.plugins.inventory;
			expect(inventory?.loading.value).toBe(true);
			await app.context.auth.refresh();
			expect(app.context.plugins.inventory).toBe(inventory);
			expect(reads).toHaveLength(1);
			app.context.log.report({ source: 'test', level: 'warn', code: 'OLD_SESSION', userVisible: true });
			await app.context.auth.logout();
			expect(app.context.log.history.entries.value.some((entry) => entry.code === 'OLD_SESSION')).toBe(false);
			expect(app.context.log.notices.value.some((entry) => entry.code === 'OLD_SESSION')).toBe(false);
			expect(reads[0].aborted).toBe(true);
			expect(app.context.plugins.inventory).toBeUndefined();
			pending.resolve(Response.json({ revision: 'previous', items: [] }));
			await flushPromises();
			expect(inventory?.installed.value).toBeUndefined();
		} finally {
			pending.resolve(Response.json({ revision: 'previous', items: [] }));
			await app.close();
			history.replaceState(history.state, '', prior);
		}
	});
});
