import { effectScope, nextTick, shallowRef } from 'vue';
import {
	MarketplaceInventoryApi,
	useMarketplaceInventoryUpdates,
} from '../../../frontend/app/marketplace/marketplace-inventory-api.js';
import { afterEach, expect, it, vi } from 'vitest';
import { MarketplaceDesktopApi } from '../../../frontend/app/marketplace/marketplace-desktop-api.js';
import {
	MarketplaceCleanupTopic,
	MarketplaceOperationsTopic,
	type MarketplaceOperation,
} from '../../../frontend/app/marketplace/marketplace-types.js';
import type { StateClient } from '../../../frontend/platform/state/state-api.js';

const clearData = { action: 'clear-data', pluginId: '@test/plugin' } as const;
const queued: MarketplaceOperation = {
	id: '00000000-0000-4000-8000-000000000001',
	change: clearData,
	state: 'queued',
	createdAt: '2026-12-08T00:00:00.000Z',
	committed: false,
};
const succeeded: MarketplaceOperation = {
	...queued,
	state: 'succeeded',
	committed: true,
	finishedAt: '2026-12-08T00:00:01.000Z',
};

const official = {
	id: '00000000-0000-4000-8000-000000000002',
	label: 'Official',
	url: 'https://catalog.example/plugins.json',
	official: true,
};

function catalog(version: string) {
	return [
		{
			id: '@test/plugin',
			versions: [
				{
					package: {
						name: '@test/plugin',
						version,
						type: 'module',
						peerDependencies: { 'nexus-terminal': '>=0.0.1' },
						nexus: { kind: 'extension', entry: { frontend: './browser.js' } },
					},
					distributions: [],
					repositoryId: official.id,
				},
			],
		},
	];
}

afterEach(() => vi.unstubAllGlobals());

it.each([204, 502])('publishes the cached catalog before a refresh with status %s completes', async (status) => {
	const started = Promise.withResolvers<void>();
	const refresh = Promise.withResolvers<Response>();
	const cached = catalog('1.0.0');
	const updated = catalog('1.1.0');
	let reads = 0;
	vi.stubGlobal(
		'fetch',
		vi.fn<typeof fetch>(async (path) => {
			if (String(path).endsWith('/repositories')) return Response.json({ items: [official] });
			if (String(path).endsWith('/refresh')) {
				started.resolve();
				return refresh.promise;
			}
			expect(String(path)).toMatch(/\/plugins$/u);
			return Response.json({ items: reads++ === 0 ? cached : updated });
		}),
	);
	const view = new AbortController();
	const api = new MarketplaceDesktopApi(view.signal, { report: vi.fn() });
	const reading = api.refreshCatalog(true, view.signal);
	await started.promise;
	try {
		expect(api.catalog.value).toEqual(cached);
		expect(reads).toBe(1);
	} finally {
		refresh.resolve(new Response(null, { status }));
		if (status === 204) await reading;
		else await expect(reading).rejects.toMatchObject({ code: 'MARKETPLACE_REQUEST_FAILED' });
	}
	expect(api.catalog.value).toEqual(status === 204 ? updated : cached);
	expect(reads).toBe(status === 204 ? 2 : 1);
});

it('discards a stale catalog read when the repository view starts a newer read', async () => {
	const pending = Promise.withResolvers<Response>();
	let reads = 0;
	vi.stubGlobal(
		'fetch',
		vi.fn<typeof fetch>(async (path) => {
			if (String(path).endsWith('/repositories')) return Response.json({ items: [] });
			return reads++ === 0 ? pending.promise : Response.json({ items: catalog('1.1.0') });
		}),
	);
	const scope = new AbortController();
	const oldView = new AbortController();
	const api = new MarketplaceDesktopApi(scope.signal, { report: vi.fn() });
	const obsolete = api.refreshCatalog(true, oldView.signal);
	oldView.abort();
	await api.refreshCatalog(false, scope.signal);
	pending.resolve(Response.json({ items: catalog('1.0.0') }));
	await expect(obsolete).rejects.toMatchObject({ name: 'AbortError' });
	expect(api.catalog.value).toEqual(catalog('1.1.0'));
});

it('读取响应体期间视图被关闭，丢弃迟到的管理数据', async () => {
	const body = Promise.withResolvers<unknown>();
	const reading = Promise.withResolvers<void>();
	vi.stubGlobal(
		'fetch',
		vi.fn().mockResolvedValue({
			ok: true,

			json() {
				reading.resolve();
				return body.promise;
			},
		}),
	);
	const view = new AbortController();
	const api = new MarketplaceDesktopApi(new AbortController().signal, { report: vi.fn() });
	const pending = api.readRetained(view.signal);
	await reading.promise;
	view.abort();
	body.resolve({ items: [] });
	await expect(pending).rejects.toMatchObject({ name: 'AbortError' });
});

it.each([false, true])(
	'keeps the more recent operations read whichever response arrives first (%s)',
	async (newFirst) => {
		const old = Promise.withResolvers<Response>();
		const newer = Promise.withResolvers<Response>();
		vi.stubGlobal('fetch', vi.fn().mockReturnValueOnce(old.promise).mockReturnValueOnce(newer.promise));
		const api = new MarketplaceDesktopApi(new AbortController().signal, { report: vi.fn() });
		const first = api.readOperations();
		const second = api.readOperations();
		const olderResult = Response.json({ items: [queued] });
		const newerResult = Response.json({ items: [succeeded] });
		if (newFirst) {
			newer.resolve(newerResult);
			await second;
			old.resolve(olderResult);
		} else {
			old.resolve(olderResult);
			await first;
			newer.resolve(newerResult);
		}
		await Promise.all([first, second]);
		expect(api.operations.value).toEqual([succeeded]);
	},
);

it('keeps a terminal update received over the state connection while an older HTTP read is pending', async () => {
	const pending = Promise.withResolvers<Response>();
	vi.stubGlobal(
		'fetch',
		vi.fn(() => pending.promise),
	);
	const api = new MarketplaceDesktopApi(new AbortController().signal, { report: vi.fn() });
	let publish!: (operations: MarketplaceOperation[]) => void;
	const state: Pick<StateClient, 'subscribe'> = {
		subscribe(topic, schema, observer) {
			if (topic.name !== MarketplaceOperationsTopic.name) return () => {};
			publish = (operations) => observer.updated(schema.parse(operations));
			return () => {};
		},
	};
	const release = api.connect(state);
	try {
		const reading = api.readOperations();
		publish([succeeded]);
		pending.resolve(Response.json({ items: [queued] }));
		await expect(reading).resolves.toEqual([succeeded]);
	} finally {
		release();
	}
});

it.each(['before the response fails', 'during reconciliation'] as const)(
	'uses the accepted operation announced over WS %s',
	async (timing) => {
		const accepted = Promise.withResolvers<string>();
		const read = Promise.withResolvers<void>();
		const response = Promise.withResolvers<Response>();
		const post = Promise.withResolvers<Response>();
		const fetch = vi.fn<typeof globalThis.fetch>((_path, options) => {
			if (options?.method === 'POST') {
				accepted.resolve(JSON.parse(String(options.body)).observationId);
				return post.promise;
			}
			read.resolve();
			return response.promise;
		});
		vi.stubGlobal('fetch', fetch);
		const report = vi.fn();
		const api = new MarketplaceDesktopApi(new AbortController().signal, { report });
		let publish!: (operations: MarketplaceOperation[]) => void;
		const release = api.connect({
			subscribe(topic, schema, observer) {
				if (topic.name !== MarketplaceOperationsTopic.name) return () => {};
				publish = (operations) => observer.updated(schema.parse(operations));
				return () => {};
			},
		});
		try {
			const submitted = api.submit(clearData);
			const settled = submitted.catch((error: unknown) => error);
			const operation = { ...succeeded, observationId: await accepted.promise };
			if (timing === 'before the response fails') publish([operation]);
			post.reject(new TypeError('submission response lost'));
			if (timing === 'during reconciliation') {
				await read.promise;
				publish([operation]);
			}
			response.resolve(new Response(null, { status: 503 }));
			expect(await settled).toEqual(operation);
			expect(fetch).toHaveBeenCalledTimes(timing === 'during reconciliation' ? 2 : 1);
			expect(report).toHaveBeenCalledExactlyOnceWith(
				expect.objectContaining({ code: 'MARKETPLACE_OPERATION_SUCCEEDED' }),
			);
		} finally {
			release();
		}
	},
);

it('清理状态优先使用较新的主题快照，退出时取消两个订阅', async () => {
	const pending = Promise.withResolvers<Response>();
	vi.stubGlobal(
		'fetch',
		vi.fn(() => pending.promise),
	);
	const scope = new AbortController();
	const api = new MarketplaceDesktopApi(scope.signal, { report: vi.fn() });
	const released = vi.fn();
	let publish!: (restartRequired: boolean) => void;
	const release = api.connect({
		subscribe(topic, schema, observer) {
			if (topic.name === MarketplaceCleanupTopic.name)
				publish = (restartRequired) => observer.updated(schema.parse({ restartRequired }));
			return () => released(topic.name);
		},
	});
	try {
		const reading = api.readCleanup(scope.signal);
		publish(true);
		pending.resolve(Response.json({ restartRequired: false }));
		await reading;
		expect(api.restartRequired).toBe(true);
		publish(false);
		expect(api.restartRequired).toBe(false);
	} finally {
		release();
	}
	expect(released).toHaveBeenCalledWith(MarketplaceCleanupTopic.name);
	expect(released).toHaveBeenCalledWith(MarketplaceOperationsTopic.name);
});

it('确认安装只提交预览目标、摘要和操作标识', async () => {
	const target = {
		kind: 'repository',
		pluginId: clearData.pluginId,
		version: '1.0.0',
		repositoryId: official.id,
	} as const;
	const revision = 'a'.repeat(64);
	const step = {
		source: target,
		package: catalog(target.version)[0].versions[0].package,
		action: 'install',
		enabled: true,
	};
	const change = { action: 'install', pluginId: target.pluginId, target, revision };
	const send = vi.fn<typeof fetch>(async (path, options) => {
		if (String(path).endsWith('/install-plan'))
			return Response.json({ target, revision, steps: [step], blockers: [] });
		expect(String(path)).toMatch(/\/manager\/install$/u);
		const body = JSON.parse(String(options?.body));
		expect(body).toEqual({ target, revision, observationId: expect.any(String) });
		return Response.json({ ...queued, change, observationId: body.observationId }, { status: 202 });
	});
	vi.stubGlobal('fetch', send);
	const scope = new AbortController();
	const api = new MarketplaceDesktopApi(scope.signal, { report: vi.fn() });
	const plan = await api.previewInstall(target, scope.signal);
	const op = await api.submit({ action: 'install', plan });
	expect(op.change).toEqual(change);
	expect(send).toHaveBeenCalledTimes(2);
});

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
	const inventory = new MarketplaceInventoryApi(session.signal, { report });
	const stale = Promise.withResolvers<Response>();
	const fetch = vi
		.fn<typeof globalThis.fetch>()
		.mockReturnValueOnce(stale.promise)
		.mockReturnValueOnce(stale.promise)
		.mockResolvedValueOnce(Response.json({ items: [installedRecord] }))
		.mockResolvedValueOnce(Response.json({ items: [installedRecord, { pluginId: 'incomplete' }] }));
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
	expect(report).toHaveBeenCalledExactlyOnceWith(
		expect.objectContaining({ code: 'MARKETPLACE_PLUGINS_READ_FAILED' }),
	);
	await inventory.refresh();
	expect(inventory.installed.value).toEqual([installedRecord]);
	await inventory.refresh();
	expect(report).toHaveBeenCalledTimes(2);
	stale.resolve(Response.json({ items: [] }));
	await new Promise((resolve) => setTimeout(resolve, 0));
	expect(inventory.installed.value).toEqual([installedRecord]);
	expect(inventory.loading.value).toBe(false);
	session.abort();
});

it('只在提交、首次到达终态及对应贡献撤销时更新清单，桌面关闭停止监听', async () => {
	const session = new AbortController();
	const inventory = new MarketplaceInventoryApi(session.signal, { report: vi.fn() });
	const disabled = { ...installedRecord, enabled: false };
	const dependent = {
		...installedRecord,
		pluginId: '@test/dependent',
		dependsOn: { [installedRecord.pluginId]: '^1.0.0' },
	};
	vi.stubGlobal(
		'fetch',
		vi.fn(async () => Response.json({ items: [disabled, dependent] })),
	);
	await inventory.refresh();
	expect(inventory.blockedPlugins.value).toEqual(new Set([dependent.pluginId]));
	expect(inventory.dependencyBlocks.value.get(dependent.pluginId)).toEqual([
		{ pluginId: installedRecord.pluginId, reason: 'disabled' },
	]);
	const refresh = vi.spyOn(inventory, 'refresh').mockResolvedValue(undefined);
	const scope = effectScope();
	const operations = shallowRef<readonly MarketplaceOperation[]>([queued]);
	const contributions = shallowRef(new Set([installedRecord.pluginId, dependent.pluginId]));
	const running: MarketplaceOperation = {
		...queued,
		state: 'running',
		committed: true,
		change: {
			action: 'set-enabled',
			enabled: false,
			impactRevision: 'a'.repeat(64),
			pluginId: installedRecord.pluginId,
		},
	};
	const complete = { ...succeeded, change: running.change };
	try {
		scope.run(() => useMarketplaceInventoryUpdates(inventory, operations, contributions, shallowRef(true)));
		operations.value = [running];
		await nextTick();
		expect(refresh).toHaveBeenCalledTimes(1);
		operations.value = [{ ...running }];
		await nextTick();
		expect(refresh).toHaveBeenCalledTimes(1);
		operations.value = [complete];
		await nextTick();
		expect(refresh).toHaveBeenCalledTimes(2);
		operations.value = [{ ...complete }];
		contributions.value = new Set([installedRecord.pluginId]);
		await nextTick();
		expect(refresh).toHaveBeenCalledTimes(2);
		contributions.value = new Set();
		await nextTick();
		expect(refresh).toHaveBeenCalledTimes(3);
		scope.stop();
		operations.value = [{ ...complete, state: 'failed' }];
		await nextTick();
		expect(refresh).toHaveBeenCalledTimes(3);
	} finally {
		scope.stop();
		session.abort();
	}
});
