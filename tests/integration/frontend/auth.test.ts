import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushPromises } from '@vue/test-utils';
import { AuthApi } from '../../../src/auth/browser/auth-api.js';
import type { AuthState } from '../../../src/auth/auth-http-types.js';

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
			).rejects.toThrow('connection interrupted');
			expect(auth.state.value).toEqual(signedIn);
			expect(fetch.mock.calls.map(([, options]) => options?.method ?? 'GET')).toEqual(['GET', 'POST', 'GET']);
		} finally {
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
				.runPluginLogin('/api/auth/plugins/fixture/', signal.signal, (action) => action.onComplete())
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
			.runPluginLogin('/api/auth/plugins/fixture/', view.signal, (action) => action.onComplete())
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
