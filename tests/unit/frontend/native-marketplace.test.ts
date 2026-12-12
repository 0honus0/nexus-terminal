import assert from 'node:assert/strict';
import { test } from 'node:test';
import ranges from '../../../internal/catalog/testdata/ranges.json' with { type: 'json' };
import { PluginManifestSchema } from '../../../src/plugin/plugin-manifest-types.js';
import { MarketplaceInstallPlanSchema } from '../../../src/marketplace/marketplace-install-types.js';
import {
	MarketplaceFrontendsSchema,
	MarketplacePluginSchema,
	MarketplaceOperationSchema,
} from '../../../src/marketplace/marketplace-types.js';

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
	peerDependencies: { 'nexus-terminal': '>=0.0.2' },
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
			])
				assert.equal(PluginManifestSchema.safeParse(item).success, group === 'accepted', range);
		}
	}
});

function accepted(step: unknown) {
	return MarketplaceInstallPlanSchema.safeParse({ target: source, steps: [step], blockers: [] }).success;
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
	MarketplaceFrontendsSchema.parse([{ ...plugin, entryURL: null }]);
	MarketplacePluginSchema.parse({
		...plugin,
		source,
		enabled: true,
		kind: 'extension',
		issue: 'MARKETPLACE_BACKEND_INVALID',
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
