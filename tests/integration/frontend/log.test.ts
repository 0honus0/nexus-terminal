import { watch } from 'vue';
import { PluginBrowserLog } from '../../../frontend/plugin/services/plugin-log-api.js';
import { describe, expect, it, vi } from 'vitest';
import { LogApi } from '../../../frontend/system/log/log-api.js';
import { PluginScope } from '../../../frontend/plugin/services/plugin-api.js';

describe('浏览器日志', () => {
	it('注销清空历史和通知并忽略上一会话的迟到重试', async () => {
		const log = new LogApi({ write: vi.fn() });
		const pending = Promise.withResolvers<void>();
		const owner = new AbortController();
		log.reportOwned(
			owner.signal,
			{ source: 'test', level: 'error', code: 'READ_FAILED', userVisible: true },
			{
				signal: owner.signal,

				run: () => pending.promise,
			},
		);
		const retry = log.retryNotice(log.notices.value[0]!.id);
		log.resetSession();
		pending.reject(new Error('late'));
		await retry;
		expect(log.notices.value).toEqual([]);
		expect(log.history.entries.value).toEqual([]);
	});
	it('保留当前实例最近 500 条记录，输出异常时仍可查询，清空不影响通知', () => {
		const writer = {
			write: vi.fn(() => {
				throw new Error('output unavailable');
			}),
		};
		const log = new LogApi(writer);
		log.report({ source: 'fixture', level: 'warn', code: 'VISIBLE', userVisible: true });
		for (let index = 0; index < 501; index++) {
			log.report({ source: 'fixture', level: 'info', code: 'RETAINED', params: { index } });
		}
		expect(log.history.entries.value).toHaveLength(500);
		expect(log.history.entries.value.at(0)?.params?.index).toBe(1);
		expect(log.history.entries.value.at(-1)?.params?.index).toBe(500);
		expect(new LogApi(writer).history.entries.value).toEqual([]);

		log.history.clear();
		expect(log.history.entries.value).toEqual([]);
		expect(log.notices.value.map(({ code }) => code)).toEqual(['VISIBLE']);
		expect(writer.write).toHaveBeenCalledTimes(502);
		log.dismissNotice(log.notices.value[0]!.id);
		expect(log.notices.value).toEqual([]);
	});

	it('绑定插件来源，脱敏并保存快照，拒绝伪造和已卸载输入', async () => {
		const log = new LogApi({ write: vi.fn() });
		const scope = new PluginScope(() => {});
		const plugin = new PluginBrowserLog(log, '@test/log', scope.signal);
		const { report } = plugin;
		const params = { password: 'secret', rows: 3 };
		report({ level: 'info', code: 'VALID', params });
		params.rows = 4;
		const invalid = { level: 'info', code: 'FORGED', source: 'app', userVisible: true } as const;
		plugin.report(invalid);

		const getter = vi.fn(() => 'IGNORED');
		await scope.close();
		plugin.report({
			level: 'info',

			get code() {
				return getter();
			},
		});
		expect(getter).not.toHaveBeenCalled();
		expect(log.history.entries.value).toHaveLength(1);
		expect(log.history.entries.value[0]).toMatchObject({
			code: 'VALID',
			useHostMessages: false,
			source: '@test/log',
			pluginId: '@test/log',
			params: { password: '[Redacted]', rows: 3 },
		});
		expect(log.notices.value).toEqual([]);
	});

	it('同一个提示码按插件实例隔离，释放旧实例保留新实例通知', async () => {
		const log = new LogApi({ write: vi.fn() });
		const old = new PluginScope(() => {});
		const current = new PluginScope(() => {});
		const first = new PluginBrowserLog(log, '@test/log', old.signal);
		const second = new PluginBrowserLog(log, '@test/log', current.signal);

		first.registerMessages({ en: { SAVED: 'Old {count}' } });
		const unregister = second.registerMessages({ en: { SAVED: 'Initial' } });
		second.registerMessages({ en: { SAVED: 'New {count}' }, zh: { SAVED: '保存了 {count} 项' } });
		unregister();
		first.report({ level: 'info', code: 'SAVED', userVisible: true, params: { count: 1 } });
		second.report({ level: 'info', code: 'SAVED', userVisible: true, params: { count: 2 } });
		const [previous, latest] = log.notices.value;
		expect(log.noticeMessage(previous!, 'en')).toBe('Old {count}');
		expect(log.noticeMessage(latest!, 'zh')).toBe('保存了 {count} 项');
		expect(log.noticeMessage(latest!, 'en')).toBe('New {count}');
		await old.close();
		expect(log.notices.value).toEqual([latest]);
		expect(log.history.entries.value.map(({ code }) => code)).toEqual(['SAVED', 'SAVED']);
		await current.close();
		expect(log.notices.value).toEqual([]);
	});

	it('每条通知只执行一次重试，读取仍失败时提供新的重试', async () => {
		const write = vi.fn();
		const log = new LogApi({ write });
		const scope = new PluginScope(() => {});
		const plugin = new PluginBrowserLog(log, '@test/log', scope.signal);
		const run = vi.fn().mockRejectedValueOnce(new Error('failed again')).mockResolvedValue(undefined);
		plugin.report({
			level: 'error',
			code: 'READ_FAILED',
			userVisible: true,
			retry: { signal: scope.signal, run },
		});
		const id = log.notices.value[0]!.id;
		await Promise.all([log.retryNotice(id), log.retryNotice(id)]);
		expect(run).toHaveBeenCalledTimes(1);
		expect(log.notices.value).toHaveLength(1);
		expect(log.notices.value[0]?.id).not.toBe(id);
		await log.retryNotice(log.notices.value[0]!.id);
		expect(run).toHaveBeenCalledTimes(2);
		expect(log.notices.value).toEqual([]);
		expect(log.history.entries.value.map(({ code }) => code)).toEqual(['READ_FAILED', 'READ_FAILED']);
		expect(log.history.entries.value[0]).not.toHaveProperty('retry');
		expect(write.mock.calls[0]?.[1]).not.toHaveProperty('retry');
		expect(write.mock.calls[0]?.[1]).not.toHaveProperty('useHostMessages');
		await scope.close();
	});

	it('随视图关闭撤下重试，并忽略关闭后到达的读取失败', async () => {
		const log = new LogApi({ write: vi.fn() });
		const scope = new PluginScope(() => {});
		const plugin = new PluginBrowserLog(log, '@test/log', scope.signal);
		const view = new AbortController();
		const result = Promise.withResolvers<void>();
		const run = vi.fn(() => result.promise);
		const retry = { signal: view.signal, run };
		plugin.report({ level: 'error', code: 'READ_A_FAILED', userVisible: true, retry });
		plugin.report({ level: 'error', code: 'READ_B_FAILED', userVisible: true, retry });
		const [running, pending] = log.notices.value;
		const reading = log.retryNotice(running!.id);
		view.abort();
		result.reject(new Error('late failure'));
		await reading;
		await log.retryNotice(pending!.id);
		expect(run).toHaveBeenCalledTimes(1);
		expect(log.notices.value).toEqual([]);
		await scope.close();
	});

	it('可见提示达到上限后撤销旧重试，保留日志历史和当下可用的操作', async () => {
		const log = new LogApi({ write: vi.fn() });
		const owner = new PluginScope(() => {});
		const view = new AbortController();
		const run = vi.fn();
		const plugin = new PluginBrowserLog(log, '@test/log', owner.signal);
		try {
			plugin.report({
				level: 'error',
				code: 'READ_FAILED',
				userVisible: true,
				retry: { signal: view.signal, run },
			});
			const first = log.notices.value[0]!.id;
			for (let index = 0; index < 4; index++)
				plugin.report({ level: 'info', code: 'UPDATED', params: { index }, userVisible: true });
			view.abort();
			await log.retryNotice(first);
			expect(run).not.toHaveBeenCalled();
			expect(log.notices.value.map(({ params }) => params?.index)).toEqual([0, 1, 2, 3]);
			expect(log.history.entries.value.map(({ code }) => code)).toEqual([
				'READ_FAILED',
				...Array(4).fill('UPDATED'),
			]);
		} finally {
			await owner.close();
		}
	});
});

it('同步日志观察器停用插件时保留脱敏记录，不再补发该实例提示', async () => {
	const log = new LogApi({ write: vi.fn() });
	const owner = new PluginScope(() => {});
	const plugin = new PluginBrowserLog(log, '@test/owner', owner.signal);
	const stop = watch(log.history.entries, () => owner.abort(), { flush: 'sync' });
	try {
		plugin.report({ level: 'info', code: 'DONE', params: { token: 'synthetic' }, userVisible: true });
		expect(log.history.entries.value[0]?.params).toEqual({ token: '[Redacted]' });
		expect(log.notices.value).toEqual([]);
	} finally {
		stop();
		await owner.close();
	}
});
