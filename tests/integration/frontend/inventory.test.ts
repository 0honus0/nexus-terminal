import { MarketplaceInventory } from '../../../frontend/app/marketplace/inventory-provider.js';
import { MarketplacePluginId } from '../../../frontend/app/marketplace/marketplace-types.js';
import { PluginHttpClient } from '../../../frontend/plugin/services/plugin-http-client-api.js';
import type { PluginStateClientApi } from '../../../frontend/plugin/services/plugin-state-client-api.js';
import { register as registerMarketplace } from '../../../frontend/app/marketplace/module-api.js';
import { PluginInventoryApi } from '../../../frontend/plugin/registry/plugin-inventory-api.js';
import { afterEach, expect, it, vi } from 'vitest';
import { Application } from '../../../frontend/bootstrap/application.js';
import { StateClient } from '../../../frontend/system/state/state-api.js';

afterEach(() => {
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
});

function inventoryFor(
	signal: AbortSignal,
	report = vi.fn(),
	state: PluginStateClientApi = { subscribe: () => () => {} },
) {
	return new PluginInventoryApi(
		signal,
		{ report },
		new MarketplaceInventory(new PluginHttpClient(MarketplacePluginId, signal), state),
	);
}

const installedRecord = {
	pluginId: '@test/plugin',
	version: '1.0.0',
	kind: 'application',
	hasBackend: false,
	dependsOn: {},
	source: { kind: 'local' },
	enabled: true,
	runtime: null,
	issue: null,
};

it('替换首读不延长启动等待，超时后仍可重新读取并保持最后确认的清单', async () => {
	const deadline = new AbortController();
	vi.spyOn(AbortSignal, 'timeout').mockReturnValueOnce(deadline.signal);
	const session = new AbortController();
	const report = vi.fn();
	const inventory = inventoryFor(session.signal, report);
	const stale = Promise.withResolvers<Response>();
	const fetch = vi
		.fn<typeof globalThis.fetch>()
		.mockReturnValueOnce(stale.promise)
		.mockReturnValueOnce(stale.promise)
		.mockResolvedValueOnce(Response.json({ revision: 'initial', items: [installedRecord] }))
		.mockResolvedValueOnce(
			Response.json({ revision: 'initial', items: [installedRecord, { pluginId: 'incomplete' }] }),
		);
	vi.stubGlobal('fetch', fetch);
	const first = inventory.refresh();
	const current = inventory.refresh();
	await first;
	expect(inventory.initialReadSettled.value).toBe(false);
	expect(inventory.loading.value).toBe(true);
	expect(fetch.mock.calls[0][1]?.signal?.aborted).toBe(true);
	deadline.abort();
	await current;
	expect(inventory.initialReadSettled.value).toBe(true);
	expect(inventory.installed.value).toBeUndefined();
	expect(report).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ code: 'REGISTRY_PLUGINS_READ_FAILED' }));
	await inventory.refresh();
	expect(inventory.installed.value).toEqual([installedRecord]);
	await inventory.refresh();
	expect(report).toHaveBeenCalledTimes(2);
	stale.resolve(Response.json({ revision: 'initial', items: [] }));
	await new Promise((resolve) => setTimeout(resolve, 0));
	expect(inventory.installed.value).toEqual([installedRecord]);
	expect(inventory.loading.value).toBe(false);
	session.abort();
});

it('清单根据依赖关系计算停用阻塞', async () => {
	const session = new AbortController();
	const inventory = inventoryFor(session.signal);
	const disabled = { ...installedRecord, enabled: false };
	const dependent = {
		...installedRecord,
		pluginId: '@test/dependent',
		dependsOn: { [installedRecord.pluginId]: '^1.0.0' },
	};
	vi.stubGlobal(
		'fetch',
		vi.fn(async () => Response.json({ revision: 'initial', items: [disabled, dependent] })),
	);
	await inventory.refresh();
	expect(inventory.dependencyBlocks.value.get(dependent.pluginId)).toEqual([
		{ pluginId: installedRecord.pluginId, reason: 'disabled' },
	]);
	session.abort();
});

it('首读期间的变更合并补读，重复修订、重连与退出不会遗留请求', async () => {
	const session = new AbortController();
	const first = Promise.withResolvers<Response>();
	const fetch = vi
		.fn<typeof globalThis.fetch>()
		.mockReturnValueOnce(first.promise)
		.mockResolvedValueOnce(Response.json({ revision: 'enabled', items: [installedRecord] }))
		.mockResolvedValueOnce(Response.json({ revision: 'removed', items: [] }));
	vi.stubGlobal('fetch', fetch);
	let publish!: (value: string) => void;
	const release = vi.fn();
	const client: PluginStateClientApi = {
		subscribe(topic, schema, observer) {
			expect(topic).toBe('marketplace.inventory');
			publish = (value) => observer.updated(schema.parse(value));
			return release;
		},
	};
	const inventory = inventoryFor(session.signal, vi.fn(), client);
	const pending = inventory.refresh();
	inventory.connect();
	publish('initial');
	publish('enabled');
	publish('enabled');
	expect(fetch).toHaveBeenCalledTimes(1);
	first.resolve(Response.json({ revision: 'initial', items: [{ ...installedRecord, enabled: false }] }));
	await pending;
	await vi.waitFor(() => expect(inventory.installed.value).toEqual([installedRecord]));
	inventory.connect();
	expect(release).toHaveBeenCalledTimes(1);
	publish('enabled');
	expect(fetch).toHaveBeenCalledTimes(2);
	publish('removed');
	await vi.waitFor(() => expect(inventory.installed.value).toEqual([]));
	session.abort();
	expect(release).toHaveBeenCalledTimes(2);
	expect(fetch).toHaveBeenCalledTimes(3);
});

it('市场登记的启用通知也能让已激活的后端插件从停用变为可用', async () => {
	const app = new Application();
	registerMarketplace(app);
	const { pluginId, version } = installedRecord;
	let enabled = false;
	const handlers = new Map<string, (data: unknown) => void>();
	vi.spyOn(StateClient.prototype, 'open').mockImplementation(() => {});
	vi.spyOn(StateClient.prototype, 'subscribe').mockImplementation((topic, schema, observer) => {
		handlers.set(topic.name, (data) => observer.updated(schema.parse(data)));
		return () => {
			handlers.delete(topic.name);
		};
	});
	vi.stubGlobal('fetch', async (url: string) =>
		Response.json(
			url === '/api/auth/state'
				? { initialized: true, account: { id: 'owner', username: 'fixture' }, methods: [] }
				: {
						revision: enabled ? 'on' : 'off',
						items: [{ ...installedRecord, kind: 'extension', hasBackend: true, enabled }],
					},
		),
	);
	try {
		await app.start();

		const status = () => app.context.plugins.statuses.get(pluginId);

		await vi.waitFor(() => expect(status()?.status).toBe('disabled'));
		enabled = true;
		handlers.get('plugin.runtime')!([
			{ pluginId, version, runtime: 'running', readiness: { state: 'ready' }, issues: [] },
		]);
		handlers.get('plugin.frontends')!([{ pluginId, version, dependsOn: {}, hasBackend: true, entryURL: null }]);
		handlers.get('marketplace.inventory')!('on');
		await vi.waitFor(() => expect(status()).toMatchObject({ activated: true, status: 'available' }));
	} finally {
		await app.close();
	}
});

it('读取失败后在当前会话重试并在退出时清理计时器', async () => {
	vi.useFakeTimers();
	const controller = new AbortController();
	try {
		let update!: (value: string) => void;

		const fetch = vi
			.fn<typeof globalThis.fetch>()
			.mockRejectedValue(Error('offline'))
			.mockRejectedValueOnce(Error('offline'))
			.mockResolvedValueOnce(Response.json({ revision: 'first', items: [] }));
		vi.stubGlobal('fetch', fetch);
		const inventory = inventoryFor(controller.signal, vi.fn(), {
			subscribe(_, schema, observer) {
				update = (value) => observer.updated(schema.parse(value));
				return () => {};
			},
		});
		inventory.connect();
		update('first');
		await vi.advanceTimersByTimeAsync(3100);
		expect(inventory.installed.value).toEqual([]);
		update('second');
		await vi.advanceTimersByTimeAsync(1);
		controller.abort();
		await vi.advanceTimersByTimeAsync(3500);
		expect(fetch).toHaveBeenCalledTimes(3);
	} finally {
		controller.abort();
		vi.useRealTimers();
	}
});

it('读取期间停用再启用，迟到的停用快照不能覆盖最终清单', async () => {
	const session = new AbortController();
	const pending = Promise.withResolvers<Response>();
	const fetch = vi
		.fn<typeof globalThis.fetch>()
		.mockResolvedValueOnce(Response.json({ revision: 'on', items: [installedRecord] }))
		.mockReturnValueOnce(pending.promise)
		.mockResolvedValueOnce(Response.json({ revision: 'on', items: [installedRecord] }));
	vi.stubGlobal('fetch', fetch);
	let publish!: (value: string) => void;
	const inventory = inventoryFor(session.signal, vi.fn(), {
		subscribe(_, schema, observer) {
			publish = (value) => observer.updated(schema.parse(value));
			return () => {};
		},
	});
	try {
		inventory.connect();
		publish('on');
		await vi.waitFor(() => expect(inventory.installed.value).toEqual([installedRecord]));
		const read = inventory.refresh();
		publish('off');
		publish('on');
		pending.resolve(Response.json({ revision: 'off', items: [{ ...installedRecord, enabled: false }] }));
		await read;
		await vi.waitFor(() => expect(inventory.loading.value).toBe(false));
		expect(inventory.installed.value).toEqual([installedRecord]);
		expect(fetch).toHaveBeenCalledTimes(3);
	} finally {
		session.abort();
	}
});
