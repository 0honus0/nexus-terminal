import assert from 'node:assert/strict';
import { test } from 'node:test';
import ranges from '../../fixtures/manifest-ranges.json' with { type: 'json' };
import { PluginManifestSchema } from '../../../frontend/plugin/runtime/plugin-manifest-types.js';
import { pluginDependencyBlocks } from '../../../frontend/plugin/registry/plugin-dependencies-api.js';
import { PluginStatus } from '../../../frontend/plugin/services/plugin-state-types.js';
import { resolvePluginStatus, pluginStatusForVersion } from '../../../frontend/plugin/runtime/plugin-status-api.js';
import {
	MarketplaceConfirmInstallSchema,
	MarketplacePlanInstallSchema,
} from '../../../frontend/app/marketplace/marketplace-http-types.js';
import { MarketplaceInstallPlanSchema } from '../../../frontend/app/marketplace/marketplace-install-types.js';
import { PluginFrontendsSchema, InstalledPluginSchema } from '../../../frontend/plugin/registry/registry-types.js';
import { MarketplaceOperationSchema } from '../../../frontend/app/marketplace/marketplace-types.js';

const source = {
	kind: 'repository',
	repositoryId: '00000000-0000-4000-8000-000000000001',
	pluginId: '@test/native',
	version: '1.0.0',
};
const entry = { backend: 'native/backend.so' };
const manifest = {
	name: source.pluginId,
	version: source.version,
	type: 'module',
	peerDependencies: { 'nexus-terminal': '>=0.0.1' },
	nexus: { kind: 'extension', entry },
};
const distribution = {
	tarball: 'https://plugins.example/native.tgz',
	integrity: 'sha256-' + Buffer.alloc(32).toString('base64'),
	platform: { os: 'linux', arch: 'amd64', libc: 'glibc', abi: '1' },
};
const install = { package: manifest, source, action: 'install', enabled: true, distribution };

test('市场清单的宿主和插件依赖范围与 Go 目录契约一致', () => {
	for (const [group, cases] of Object.entries(ranges)) {
		for (const range of cases) {
			const peerDependencies = { 'nexus-terminal': range };
			const nexus = { ...manifest.nexus, dependsOn: { provider: range } };
			for (const item of [
				{ ...manifest, peerDependencies },
				{ ...manifest, nexus },
				{
					...manifest,
					nexus: { ...manifest.nexus, entry: { frontend: 'app.js' }, optionalServices: { provider: range } },
				},
			])
				assert.equal(PluginManifestSchema.safeParse(item).success, group === 'accepted', range);
		}
	}
});

test('可选服务仅允许前端按包名声明，市场不将缺席的提供者列为阻塞项', () => {
	const optionalServices = { '@test/panel': '^1.0.0' };
	const nexus = { ...manifest.nexus, entry: { frontend: 'app.js' }, optionalServices };
	assert.ok(accepted({ ...install, package: { ...manifest, nexus }, distribution: undefined }));
	for (const change of [
		{ entry },
		{ dependsOn: optionalServices },
		{ optionalServices: { [manifest.name]: '*' } },
		{ optionalServices: { 'invalid name': '*' } },
		{ optionalServices: { provider: 'invalid' } },
	]) {
		assert.equal(PluginManifestSchema.safeParse({ ...manifest, nexus: { ...nexus, ...change } }).success, false);
	}
	const item = InstalledPluginSchema.parse({
		pluginId: source.pluginId,
		version: source.version,
		dependsOn: {},
		optionalServices,
		hasBackend: false,
		source,
		enabled: true,
		kind: 'application',
		issue: null,
		runtime: null,
	});
	assert.deepEqual(item.optionalServices, optionalServices);
	assert.equal(pluginDependencyBlocks(new Map([[item.pluginId, item]])).size, 0);
});

test('浏览器拒绝宿主不接受的清单字段，并保留合法版本的构建信息', () => {
	const version = '1.0.0-rc.1+build.2';
	assert.equal(PluginManifestSchema.parse({ ...manifest, version }).version, version);
	for (const change of [
		{ version: 'v1.0.0' },
		{ version: ' 1.0.0' },
		{ displayName: ' App' },
		{ nexus: { ...manifest.nexus, icon: 'Not An Icon' } },
		{ nexus: { ...manifest.nexus, i18n: { zh: { displayName: '应用 ' } } } },
	])
		assert.equal(PluginManifestSchema.safeParse({ ...manifest, ...change }).success, false);
});

test('应用配置状态合并同版本后端与前端就绪信息，停用和依赖受阻时不开放配置入口', () => {
	const { pluginId, version } = source;
	const item = InstalledPluginSchema.parse({
		pluginId,
		version,
		dependsOn: {},
		hasBackend: false,
		source,
		enabled: true,
		kind: 'application',
		issue: null,
		runtime: null,
	});
	const reason = { code: 'PLUGIN_CONFIGURATION_REQUIRED' } as const;
	const readiness = { state: 'pending', reason: { ...reason, applicationId: 'frontend' } } as const;
	const applications = [
		{ id: 'frontend', key: 'client' },
		{ id: 'backend', key: 'server' },
	];
	const live = {
		pluginId,
		version,
		runtime: 'running',
		readiness: { state: 'pending', reason: { ...reason, applicationId: 'backend' } },
		issues: [],
	} as const;
	const input = { version, installation: item, activated: readiness, applications };
	assert.equal(resolvePluginStatus(input).entryKey, 'client');
	assert.equal(resolvePluginStatus({ ...input, live }).entryKey, 'server');
	assert.equal(resolvePluginStatus({ ...input, live: { ...live, version: '0.9.0' } }).entryKey, 'client');
	const disabled = resolvePluginStatus({ ...input, live, installation: { ...item, enabled: false } });
	assert.equal(disabled.status, PluginStatus.Disabled);
	assert.equal(disabled.entryKey, undefined);
	assert.equal(resolvePluginStatus({ ...input, live, blocked: true }).status, PluginStatus.Blocked);
	const setup = { code: 'PLUGIN_DEPENDENCY_SETUP_FAILED', pluginId: 'theme' } as const;
	assert.equal(resolvePluginStatus({ ...input, live: { ...live, issues: [setup] } }).status, PluginStatus.Blocked);
	assert.equal(
		resolvePluginStatus({ ...input, installation: { ...item, blocked: setup } }).status,
		PluginStatus.Blocked,
	);
	assert.equal(resolvePluginStatus({ ...input, live: { ...live, runtime: 'failed' } }).status, PluginStatus.Failed);
	assert.equal(
		resolvePluginStatus({ ...input, live: { ...live, runtime: 'stopping' } }).status,
		PluginStatus.Stopping,
	);
	assert.equal(
		resolvePluginStatus({ ...input, live: { ...live, runtime: 'stopped' } }).status,
		PluginStatus.Unavailable,
	);
	const old = resolvePluginStatus({ ...input, version: '0.9.0', failure: 'PLUGIN_START_FAILED' });
	assert.equal(old.status, PluginStatus.Starting);
	assert.equal(old.activated, false);
	assert.equal(old.entryKey, undefined);
	const ready = { ...input, activated: { state: 'ready' } as const };
	assert.equal(resolvePluginStatus(ready).entryKey, undefined);
	const single = resolvePluginStatus({ ...ready, applications: applications.slice(0, 1) });
	assert.equal(single.status, PluginStatus.Available);
	assert.equal(single.entryKey, 'client');
	const statuses = new Map([[pluginId, single]]);
	assert.equal(pluginStatusForVersion(statuses, pluginId, '2.0.0'), undefined);
	assert.equal(pluginStatusForVersion(statuses, pluginId, version), single);
});

const revision = 'a'.repeat(64);

test('预览的推荐和手选互斥，确认只允许提交已选 ID', () => {
	const optionalServices = ['@test/panel'];
	assert.ok(MarketplacePlanInstallSchema.safeParse({ ...source, recommendOptional: true }).success);
	assert.ok(MarketplacePlanInstallSchema.safeParse({ ...source, retry: true, optionalServices }).success);
	assert.ok(MarketplacePlanInstallSchema.safeParse({ ...source, optionalServices: [] }).success);
	for (const change of [{ retry: true }, { optionalServices }, { optionalServices: [] }]) {
		assert.equal(
			MarketplacePlanInstallSchema.safeParse({ ...source, recommendOptional: true, ...change }).success,
			false,
		);
	}
	const confirmation = { target: source, revision, optionalServices };
	assert.deepEqual(MarketplaceConfirmInstallSchema.parse(confirmation), confirmation);
	for (const change of [
		{ recommendOptional: true },
		{ options: [] },
		{ optionalServices: ['invalid name'] },
		{ optionalServices: [...optionalServices, ...optionalServices] },
	]) {
		assert.equal(MarketplaceConfirmInstallSchema.safeParse({ ...confirmation, ...change }).success, false);
	}
});

test('安装只提交目标和预览摘要', () => {
	const confirmation = { target: source, revision };
	assert.deepEqual(MarketplaceConfirmInstallSchema.parse(confirmation), confirmation);
	assert.equal(MarketplaceConfirmInstallSchema.safeParse({ ...confirmation, steps: [install] }).success, false);
	assert.equal(MarketplaceConfirmInstallSchema.safeParse({ target: source, revision: 'invalid' }).success, false);
});

function accepted(step: unknown) {
	return MarketplaceInstallPlanSchema.safeParse({ target: source, revision, steps: [step], blockers: [] }).success;
}

test('原生安装要求匹配 ABI 和入口，允许复用已安装的后端', () => {
	assert.ok(accepted(install));
	assert.ok(accepted({ ...install, enabled: false }));
	assert.ok(!accepted({ ...install, enabled: undefined }));
	assert.ok(accepted({ ...install, action: 'reuse', distribution: undefined }));
	assert.ok(
		accepted({
			...install,
			action: 'update',
			package: {
				...manifest,
				nexus: { ...manifest.nexus, entry: { ...entry, frontend: 'dist/browser/index.js' } },
			},
			distribution: { ...distribution, platform: { ...distribution.platform, arch: 'arm64' } },
		}),
	);
	assert.ok(!accepted({ ...install, distribution: undefined }));
	for (const change of [{ abi: '2' }, { os: 'darwin' }, { arch: '' }, { libc: 'musl' }, { node: '>=26' }]) {
		assert.ok(
			!accepted({
				...install,
				distribution: { ...distribution, platform: { ...distribution.platform, ...change } },
			}),
		);
	}
	assert.ok(
		!accepted({
			...install,
			package: { ...manifest, nexus: { ...manifest.nexus, entry: { backend: 'dist/node/index.js' } } },
		}),
	);
});

test('无前端入口的后端可以参与依赖图，并可显示宿主拒绝加载的原因', () => {
	const identity = { pluginId: source.pluginId, version: source.version };
	const plugin = { ...identity, dependsOn: {}, hasBackend: true };
	PluginFrontendsSchema.parse([{ ...plugin, entryURL: null }]);
	InstalledPluginSchema.parse({
		...plugin,
		source,
		enabled: true,
		kind: 'extension',
		issue: 'PLUGIN_BACKEND_INVALID',
		runtime: {
			...identity,
			runtime: 'failed',
			readiness: { state: 'pending' },
			issues: [{ code: 'PLUGIN_START_FAILED', pluginId: source.pluginId }],
		},
	});
});

test('插件数据仍被引用时可以接收清理失败的操作结果', () => {
	MarketplaceOperationSchema.parse({
		id: '00000000-0000-4000-8000-000000000002',
		change: { action: 'clear-data', pluginId: source.pluginId },
		state: 'failed',
		createdAt: '2026-12-12T00:00:00Z',
		committed: false,
		error: 'MARKETPLACE_PLUGIN_DATA_REFERENCED',
	});
});
