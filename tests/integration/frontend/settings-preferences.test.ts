import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushPromises } from '@vue/test-utils';
import type { PluginStateObserver } from '../../../frontend/plugin/sdk/index.js';
import { SettingsPreferencesApi } from '../../../frontend/app/settings/settings-preferences-api.js';
import { settingsPinsPath } from '../../../frontend/app/settings/settings-http-types.js';
import { defaultSettings, type SettingsSnapshot } from '../../../frontend/app/settings/settings-types.js';

function snapshot(revision: number, theme: SettingsSnapshot['preferences']['theme']): SettingsSnapshot {
	return { revision, preferences: { ...defaultSettings, theme } };
}

function session() {
	const log = { report: vi.fn() };
	const preferences = new SettingsPreferencesApi({ locale: 'en', log });
	return { preferences, log };
}

afterEach(() => vi.unstubAllGlobals());

describe('浏览器偏好', () => {
	it('状态订阅较新时忽略迟到的读取，断开后也拒绝旧会话的更新', async () => {
		const entered = Promise.withResolvers<void>();
		const read = Promise.withResolvers<Response>();
		const parsed = Promise.withResolvers<void>();
		const fetch = vi.fn<typeof globalThis.fetch>(() => {
			entered.resolve();
			return read.promise;
		});
		vi.stubGlobal('fetch', fetch);
		const { preferences } = session();
		let observer: PluginStateObserver<SettingsSnapshot> | undefined;
		const unsubscribe = vi.fn();
		preferences.connect({
			subscribe(_topic, _schema, next) {
				observer = next as PluginStateObserver<SettingsSnapshot>;
				return unsubscribe;
			},
		});
		await entered.promise;
		expect(observer).toBeDefined();
		observer!.updated(snapshot(3, 'dark'));
		const response = Response.json(snapshot(2, 'light'));
		const json = response.json.bind(response);
		response.json = async () => {
			const value = await json();
			parsed.resolve();
			return value;
		};
		read.resolve(response);
		await parsed.promise;
		await Promise.resolve();
		expect(preferences.value.value.theme).toBe('dark');
		preferences.disconnect();
		observer!.updated(snapshot(4, 'light'));
		expect(preferences.value.value.theme).toBe('dark');
		expect(unsubscribe).toHaveBeenCalledOnce();
	});

	it.each([true, false])('固定请求响应丢失后按回读结果确认，保留其他设备的变动（已提交 %s）', async (committed) => {
		const { preferences, log } = session();
		const pending = Promise.withResolvers<Response>();
		const initial = snapshot(1, 'system');
		const current = snapshot(2, 'dark');
		current.preferences.dockPins = committed ? ['remote', 'local'] : ['remote'];
		const request = vi
			.fn<typeof globalThis.fetch>()
			.mockResolvedValueOnce(Response.json(initial))
			.mockReturnValueOnce(pending.promise)
			.mockResolvedValueOnce(Response.json(current));
		vi.stubGlobal('fetch', request);
		try {
			preferences.connect();
			await flushPromises();
			preferences.setPins(['local', 'local'], true);
			expect(preferences.pins.value).toEqual(['local']);
			await flushPromises();
			expect(request.mock.calls[1]?.[0]).toBe(settingsPinsPath);
			expect(JSON.parse(String(request.mock.calls[1]?.[1]?.body))).toEqual({ keys: ['local'], pinned: true });
			pending.reject(new Error('connection lost'));
			await flushPromises();
			expect(request.mock.calls.map(([, options]) => options?.method ?? 'GET')).toEqual(['GET', 'PATCH', 'GET']);
			expect(preferences.pins.value).toEqual(current.preferences.dockPins);
			expect(preferences.value.value.theme).toBe('dark');
			expect(log.report).toHaveBeenCalledTimes(committed ? 0 : 1);
		} finally {
			preferences.disconnect();
		}
	});

	it('重新登录时在接收本次偏好前不展示上次会话的工具栏项', async () => {
		const first = snapshot(1, 'dark');
		first.preferences.dockPins = ['first'];
		const next = Promise.withResolvers<Response>();
		vi.stubGlobal(
			'fetch',
			vi
				.fn<typeof globalThis.fetch>()
				.mockResolvedValueOnce(Response.json(first))
				.mockReturnValueOnce(next.promise),
		);
		const { preferences } = session();
		preferences.connect();
		await flushPromises();
		expect(preferences.pins.value).toEqual(['first']);
		preferences.disconnect();
		preferences.connect();
		expect(preferences.pins.value).toEqual([]);
		next.resolve(Response.json(snapshot(2, 'system')));
		await flushPromises();
		expect(preferences.pins.value).toEqual([]);
		preferences.disconnect();
	});

	it('首次登录持久化浏览器语言，并接收恢复后的语言', async () => {
		let current = snapshot(0, 'system');
		const initialized = Promise.withResolvers<void>();
		const fetch = vi.fn<typeof globalThis.fetch>(async (_input, options) => {
			if (options?.method === 'POST') {
				expect(JSON.parse(String(options.body))).toEqual({ locale: 'zh' });
				current = { revision: 1, preferences: { ...defaultSettings, locale: 'zh' } };
				initialized.resolve();
			}
			return Response.json(current);
		});
		vi.stubGlobal('fetch', fetch);
		const preferences = new SettingsPreferencesApi({ locale: 'zh', log: { report: vi.fn() } });
		let observer!: PluginStateObserver<SettingsSnapshot>;
		preferences.connect({
			subscribe(_topic, _schema, next) {
				observer = next as PluginStateObserver<SettingsSnapshot>;
				return () => {};
			},
		});
		try {
			await initialized.promise;
			await vi.waitFor(() => expect(preferences.value.value.locale).toBe('zh'));
			observer.updated({ revision: 2, preferences: { ...defaultSettings, locale: 'en' } });
			expect(preferences.value.value.locale).toBe('en');
			await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
			expect(fetch.mock.calls.map(([, options]) => options?.method ?? 'GET')).toEqual(['GET', 'POST']);
		} finally {
			preferences.disconnect();
		}
	});

	it.each([0, 5])('初次读取挂起时先修改主题，语言遵循服务端初始化规则（版本 %s）', async (revision) => {
		const read = Promise.withResolvers<Response>();
		const first = snapshot(revision, 'system');
		let current = first;
		const patch = vi.fn();
		vi.stubGlobal('fetch', async (_url: string, options?: RequestInit) => {
			if (!options?.method) return read.promise;
			const values = JSON.parse(String(options.body));
			if (options.method === 'PATCH') patch(values);
			if (current.revision === 0 || options.method === 'PATCH') {
				current = { revision: current.revision + 1, preferences: { ...current.preferences, ...values } };
			}
			return Response.json(current);
		});
		const preferences = new SettingsPreferencesApi({ locale: 'zh', log: { report: vi.fn() } });
		try {
			preferences.connect();
			preferences.update({ theme: 'dark' });
			await flushPromises();
			expect(patch).toHaveBeenCalledExactlyOnceWith({ theme: 'dark' });
			read.resolve(Response.json(first));
			await flushPromises();
			const expected = { theme: 'dark', locale: revision ? 'en' : 'zh' };
			expect(current.preferences).toMatchObject(expected);
			expect(preferences.value.value).toMatchObject(expected);
		} finally {
			read.resolve(Response.json(first));
			preferences.disconnect();
		}
	});

	it('迟到的首次语言初始化响应不会覆盖已经恢复的偏好', async () => {
		const entered = Promise.withResolvers<void>();
		const initialize = Promise.withResolvers<Response>();
		vi.stubGlobal(
			'fetch',
			vi.fn<typeof globalThis.fetch>(async (_input, options) => {
				if (options?.method === 'POST') {
					entered.resolve();
					return initialize.promise;
				}
				return Response.json(snapshot(0, 'system'));
			}),
		);
		const preferences = new SettingsPreferencesApi({ locale: 'zh', log: { report: vi.fn() } });
		let observer!: PluginStateObserver<SettingsSnapshot>;
		preferences.connect({
			subscribe(_topic, _schema, next) {
				observer = next as PluginStateObserver<SettingsSnapshot>;
				return () => {};
			},
		});
		try {
			await entered.promise;
			observer.updated(snapshot(3, 'dark'));
			initialize.resolve(Response.json({ revision: 1, preferences: { ...defaultSettings, locale: 'zh' } }));
			await new Promise((resolve) => setTimeout(resolve, 0));
			expect(preferences.value.value.locale).toBe('en');
			expect(preferences.value.value.theme).toBe('dark');
		} finally {
			preferences.disconnect();
		}
	});

	it('首次初始化和紧随其后的修改共用一次 POST，注销时不再发出旧会话的 PATCH', async () => {
		const started = Promise.withResolvers<void>();
		const init = Promise.withResolvers<Response>();
		const fetch = vi.fn<typeof globalThis.fetch>(async (_url, options) => {
			if (options?.method === 'POST') {
				started.resolve();
				return init.promise;
			}
			return Response.json(snapshot(0, 'system'));
		});
		vi.stubGlobal('fetch', fetch);
		const { preferences } = session();
		preferences.connect();
		await started.promise;
		preferences.update({ theme: 'dark' });
		await flushPromises();
		preferences.disconnect();
		init.resolve(Response.json(snapshot(1, 'system')));
		await flushPromises();
		expect(fetch.mock.calls.map(([, options]) => options?.method ?? 'GET')).toEqual(['GET', 'POST']);
		expect(preferences.value.value.theme).toBe('system');
	});

	it('保存响应丢失时读取已提交结果，避免重放写入和错误通知', async () => {
		let current = snapshot(1, 'system');
		const verified = Promise.withResolvers<void>();
		const fetch = vi.fn<typeof globalThis.fetch>(async (_input, options) => {
			if (options?.method === 'PATCH') {
				current = snapshot(2, 'dark');
				throw new TypeError('connection interrupted');
			}
			const response = Response.json(current);
			if (current.revision === 2) {
				const json = response.json.bind(response);
				response.json = async () => {
					const value = await json();
					verified.resolve();
					return value;
				};
			}
			return response;
		});
		vi.stubGlobal('fetch', fetch);
		const { preferences, log } = session();
		preferences.connect();
		await flushPromises();
		preferences.update({ theme: 'dark' });
		expect(preferences.value.value.theme).toBe('dark');
		await verified.promise;
		await Promise.resolve();
		await Promise.resolve();
		expect(fetch.mock.calls.map(([, options]) => options?.method ?? 'GET')).toEqual(['GET', 'PATCH', 'GET']);
		expect(preferences.value.value.theme).toBe('dark');
		expect(log.report).not.toHaveBeenCalled();
		preferences.disconnect();
		expect(preferences.value.value.theme).toBe('dark');
	});

	it('确认写入的 HTTP 回执一直挂起时，到期核对并继续本会话的下一项修改', async () => {
		const deadlines: AbortController[] = [];
		vi.spyOn(AbortSignal, 'timeout').mockImplementation(() => {
			const controller = new AbortController();
			deadlines.push(controller);
			return controller.signal;
		});
		let current = snapshot(1, 'system');
		const requests: string[] = [];
		let observer!: PluginStateObserver<SettingsSnapshot>;
		vi.stubGlobal('fetch', async (_url: string, options?: RequestInit) => {
			if (options?.method !== 'PATCH') {
				requests.push('GET');
				return Response.json(current);
			}
			const { theme } = JSON.parse(String(options.body));
			requests.push(theme);
			current = snapshot(current.revision + 1, theme);
			observer.updated(current);
			if (theme === 'dark') {
				return new Promise<Response>((_resolve, reject) => {
					options.signal!.addEventListener('abort', () => reject(options.signal!.reason), { once: true });
				});
			}
			return Response.json(current);
		});
		const { preferences, log } = session();
		try {
			preferences.connect({
				subscribe(_topic, _schema, next) {
					observer = next as PluginStateObserver<SettingsSnapshot>;
					return () => {};
				},
			});
			await flushPromises();
			preferences.update({ theme: 'dark' });
			preferences.update({ theme: 'light' });
			await flushPromises();
			expect(requests).toEqual(['GET', 'dark']);
			expect(preferences.value.value.theme).toBe('light');
			deadlines.at(-1)?.abort();
			await flushPromises();
			expect(requests).toEqual(['GET', 'dark', 'GET', 'light']);
			expect(current.preferences.theme).toBe('light');
			expect(log.report).not.toHaveBeenCalled();
		} finally {
			preferences.disconnect();
		}
	});

	it.each(['read', 'subscription', 'subscriptionDuringRead'] as const)(
		'首次语言写入回执丢失，%s 确认后才依序发送尚未发出的偏好',
		async (source) => {
			const initialize = Promise.withResolvers<Response>();
			const started = Promise.withResolvers<void>();
			const requests: string[] = [];
			let observer!: PluginStateObserver<SettingsSnapshot>;
			let current = snapshot(0, 'system');
			vi.stubGlobal('fetch', async (_url: string, options?: RequestInit) => {
				const method = options?.method ?? 'GET';
				requests.push(method);
				if (method === 'POST') {
					started.resolve();
					return initialize.promise;
				}
				if (method === 'PATCH') {
					const patch = JSON.parse(String(options?.body));
					requests.push(JSON.stringify(patch));
					current = { revision: current.revision + 1, preferences: { ...current.preferences, ...patch } };
				} else if (current.revision && source === 'subscriptionDuringRead') {
					observer.updated(current);
					return new Response(null, { status: 503 });
				}
				return Response.json(current);
			});
			const { preferences, log } = session();
			try {
				preferences.connect({
					subscribe(_topic, _schema, next) {
						observer = next as PluginStateObserver<SettingsSnapshot>;
						return () => {};
					},
				});
				await started.promise;
				preferences.update({ theme: 'dark' });
				preferences.update({ wallpaper: 'grid' });
				await flushPromises();
				expect(requests).toEqual(['GET', 'POST']);
				current = { revision: 1, preferences: { ...defaultSettings, locale: 'zh' } };
				if (source === 'subscription') observer.updated(current);
				initialize.reject(new TypeError('lost reply'));
				await flushPromises();
				expect(requests).toEqual([
					'GET',
					'POST',
					...(source === 'subscription' ? [] : ['GET']),
					'PATCH',
					'{"theme":"dark"}',
					'PATCH',
					'{"wallpaper":"grid"}',
				]);
				expect(current.preferences).toMatchObject({ locale: 'zh', theme: 'dark', wallpaper: 'grid' });
				expect(preferences.value.value).toEqual(current.preferences);
				expect(log.report).not.toHaveBeenCalled();
			} finally {
				preferences.disconnect();
			}
		},
	);

	it.each([200, 503])('首次语言初始化失败且无法确认时不自动重发，也不误发偏好（回读 %s）', async (status) => {
		const init = Promise.withResolvers<Response>();
		const requests: string[] = [];
		vi.stubGlobal('fetch', async (_url: string, options?: RequestInit) => {
			const method = options?.method ?? 'GET';
			requests.push(method);
			if (method === 'POST') return init.promise;
			if (status === 503 && requests.length > 1) return new Response(null, { status: 503 });
			return Response.json(snapshot(0, 'system'));
		});
		const { preferences, log } = session();
		try {
			preferences.connect();
			await flushPromises();
			preferences.update({ theme: 'dark' });
			await flushPromises();
			init.resolve(new Response(null, { status: 503 }));
			await flushPromises();
			expect(requests).toEqual(['GET', 'POST', 'GET']);
			expect(preferences.value.value.theme).toBe('system');
			expect(log.report).toHaveBeenCalledExactlyOnceWith(
				expect.objectContaining({ code: 'SETTINGS_SAVE_FAILED' }),
			);
		} finally {
			preferences.disconnect();
		}
	});

	it('首次语言回读未完成即重新登录，旧队列不得补发，也不影响新会话', async () => {
		const init = Promise.withResolvers<Response>();
		const read = Promise.withResolvers<Response>();
		const requests: string[] = [];
		vi.stubGlobal('fetch', async (_url: string, options?: RequestInit) => {
			const method = options?.method ?? 'GET';
			requests.push(method === 'PATCH' ? String(options?.body) : method);
			if (method === 'POST') return init.promise;
			if (requests.length === 3) return read.promise;
			if (method === 'PATCH') return Response.json(snapshot(2, 'light'));
			return Response.json(snapshot(requests.length === 1 ? 0 : 1, 'system'));
		});
		const { preferences, log } = session();
		try {
			preferences.connect();
			await flushPromises();
			preferences.update({ theme: 'dark' });
			await flushPromises();
			init.reject(new TypeError('lost reply'));
			await flushPromises();
			expect(requests).toEqual(['GET', 'POST', 'GET']);
			preferences.disconnect();
			preferences.connect();
			await flushPromises();
			preferences.update({ theme: 'light' });
			await flushPromises();
			read.resolve(Response.json(snapshot(9, 'dark')));
			await flushPromises();
			expect(requests).toEqual(['GET', 'POST', 'GET', 'GET', '{"theme":"light"}']);
			expect(preferences.value.value.theme).toBe('light');
			expect(log.report).not.toHaveBeenCalled();
		} finally {
			preferences.disconnect();
		}
	});

	it('退出后修改登录页语言，再登录时重新确认同一版本的服务端偏好', async () => {
		const persisted = {
			revision: 5,
			preferences: { ...defaultSettings, locale: 'zh' as const, theme: 'dark' as const },
		};
		const fetch = vi.fn<typeof globalThis.fetch>(async () => Response.json(persisted));
		vi.stubGlobal('fetch', fetch);
		const { preferences } = session();
		try {
			preferences.connect();
			await vi.waitFor(() => expect(preferences.value.value.locale).toBe('zh'));
			preferences.disconnect();
			preferences.update({ locale: 'en' });
			expect(preferences.value.value.locale).toBe('en');
			preferences.connect();
			await vi.waitFor(() => expect(preferences.value.value.locale).toBe('zh'));
			expect(preferences.value.value.theme).toBe('dark');
			expect(fetch.mock.calls.map(([, options]) => options?.method ?? 'GET')).toEqual(['GET', 'GET']);
		} finally {
			preferences.disconnect();
		}
	});

	it('重新登录后的设置写入不等待旧会话迟迟未返回的保存', async () => {
		const old = Promise.withResolvers<Response>();
		const oldSending = Promise.withResolvers<void>();
		const patch = vi.fn((input: string) => {
			if (JSON.parse(input).theme === 'dark') {
				oldSending.resolve();
				return old.promise;
			}
			return Response.json(snapshot(2, 'light'));
		});
		vi.stubGlobal('fetch', async (_url: string, options?: RequestInit) =>
			options?.method === 'PATCH' ? patch(String(options.body)) : Response.json(snapshot(1, 'system')),
		);
		const { preferences, log } = session();
		try {
			preferences.connect();
			preferences.update({ theme: 'dark' });
			await oldSending.promise;
			preferences.disconnect();
			preferences.connect();
			preferences.update({ theme: 'light' });
			await flushPromises();
			expect(patch).toHaveBeenCalledTimes(2);
			old.resolve(Response.json(snapshot(3, 'dark')));
			await flushPromises();
			expect(preferences.value.value.theme).toBe('light');
			expect(log.report).not.toHaveBeenCalled();
		} finally {
			preferences.disconnect();
			old.resolve(Response.json(snapshot(3, 'dark')));
		}
	});

	it('保存时使用提交当时的偏好值，调用方随后修改对象不会改变请求', async () => {
		const sent = Promise.withResolvers<string>();
		const fetch = vi.fn<typeof globalThis.fetch>(async (_input, options) => {
			if (options?.method === 'PATCH') {
				sent.resolve(String(options.body));
				return Response.json(snapshot(2, 'dark'));
			}
			return Response.json(snapshot(1, 'system'));
		});
		vi.stubGlobal('fetch', fetch);
		const { preferences } = session();
		preferences.connect();
		const patch: { theme: SettingsSnapshot['preferences']['theme'] } = { theme: 'dark' };
		preferences.update(patch);
		patch.theme = 'light';
		expect(JSON.parse(await sent.promise)).toMatchObject({ theme: 'dark' });
		preferences.disconnect();
	});
});
