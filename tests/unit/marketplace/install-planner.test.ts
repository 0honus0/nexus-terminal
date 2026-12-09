import assert from 'node:assert/strict';
import { test } from 'node:test';
import hostPackage from '../../../package.json' with { type: 'json' };
import type {
	MarketplaceCatalogPlugin,
	MarketplaceRepository,
	PluginDistribution,
} from '../../../src/marketplace/marketplace-catalog-types.js';
import { MarketplaceInstallPlanSchema } from '../../../src/marketplace/marketplace-install-types.js';
import { planBackupPackages } from '../../../src/marketplace/node/marketplace-backup.js';
import {
	planMarketplaceInstall,
	type InstalledPackage,
} from '../../../src/marketplace/node/marketplace-install-planner.js';
import type { PluginManifest } from '../../../src/plugin/plugin-manifest-types.js';

const original = {
	id: '00000000-0000-4000-8000-000000000001',
	url: 'https://original.example/catalog.json',
	label: 'Original',
	official: true,
} satisfies MarketplaceRepository;

const alternative = {
	id: '00000000-0000-4000-8000-000000000002',
	url: 'https://alternative.example/catalog.json',
	label: 'Alternative',
	official: false,
} satisfies MarketplaceRepository;

function manifest(name: string, version: string, dependsOn?: Record<string, string>): PluginManifest {
	return {
		name,
		version,
		type: 'module',
		peerDependencies: { 'nexus-terminal': '^' + hostPackage.version },
		nexus: { kind: 'application', entry: { frontend: 'index.js' }, dependsOn },
	};
}

function installed(manifest: PluginManifest, repository: MarketplaceRepository | null = original): InstalledPackage {
	return {
		manifest,
		record: {
			pluginId: manifest.name,
			version: manifest.version,
			directory: '/data/plugins/' + manifest.name,
			enabled: true,
			source: repository ? 'repository' : 'local',
			repositoryId: repository?.id ?? null,
		},
	};
}

function release(
	manifest: PluginManifest,
	repository: MarketplaceRepository = original,
	distributions: PluginDistribution[] = [{ tarball: new URL('package.tgz', repository.url).href }],
): MarketplaceCatalogPlugin['versions'][number] {
	return { package: manifest, repositoryId: repository.id, distributions };
}

function preview(
	target: ReturnType<typeof release>,
	installed: readonly InstalledPackage[],
	releases: readonly ReturnType<typeof release>[],
	repositories = [original, alternative],
) {
	const versions = new Map<string, MarketplaceCatalogPlugin['versions']>();
	for (const entry of [target, ...releases]) {
		const { name } = entry.package;
		const entries = versions.get(name) ?? [];
		entries.push(entry);
		versions.set(name, entries);
	}
	const plan = planMarketplaceInstall({
		target: {
			kind: 'repository',
			repositoryId: target.repositoryId,
			pluginId: target.package.name,
			version: target.package.version,
		},
		installed,
		repositories,
		catalog: Array.from(versions, ([id, versions]) => ({ id, versions })),
	});
	return MarketplaceInstallPlanSchema.parse(plan);
}

test('生产插件联动升级同时满足新版依赖和已安装消费者的版本约束', () => {
	const workspace = '@nexus-terminal/workspace';
	const connections = '@nexus-terminal/connections';
	const credentials = '@nexus-terminal/credentials';
	const fileManager = '@nexus-terminal/file-manager';
	const remoteDesktop = '@nexus-terminal/remote-desktop';
	const ssh = '@nexus-terminal/ssh';
	const remoteTools = '@nexus-terminal/remote-tools';
	const observer = '@test/file-manager-observer';
	const unrelated = '@test/unrelated';
	const previous = [
		manifest(workspace, '0.0.2', {
			[credentials]: '^0.0.1',
			[connections]: '^0.0.1 || ^0.0.2',
			[ssh]: '^0.0.1',
			[remoteTools]: '^0.0.1',
		}),
		manifest(connections, '0.0.2', { [credentials]: '^0.0.1' }),
		manifest(credentials, '0.0.1', { [ssh]: '^0.0.1' }),
		manifest(fileManager, '0.0.2', { [workspace]: '^0.0.1 || ^0.0.2' }),
		manifest(remoteDesktop, '0.0.2', { [connections]: '^0.0.1 || ^0.0.2', [credentials]: '^0.0.1' }),
		manifest(ssh, '0.0.1'),
		manifest(remoteTools, '0.0.1', { [ssh]: '^0.0.1' }),
		manifest(observer, '1.0.0', { [fileManager]: '*' }),
		manifest(unrelated, '1.0.0'),
	].map((item) => installed(item));
	const next = [
		manifest(workspace, '0.0.4', { [credentials]: '^0.0.2', [connections]: '^0.0.3', [remoteTools]: '^0.0.2' }),
		manifest(connections, '0.0.3', { [credentials]: '^0.0.2', [ssh]: '^0.0.2' }),
		manifest(credentials, '0.0.2', { [ssh]: '^0.0.2' }),
		manifest(fileManager, '0.0.4', { [workspace]: '^0.0.4' }),
		manifest(remoteTools, '0.0.2', { [ssh]: '^0.0.2' }),
		manifest(remoteDesktop, '0.0.3', { [connections]: '^0.0.3', [credentials]: '^0.0.2' }),
		manifest(ssh, '0.0.2'),
	].map((item) => release(item));
	for (const target of next) {
		const plan = preview(target, previous, [
			...next.filter((item) => item !== target),
			release(manifest(unrelated, '2.0.0')),
		]);
		assert.deepEqual(plan.blockers, []);
		const steps = new Map(plan.steps.map((step) => [step.package.name, step]));
		assert.equal(steps.size, plan.steps.length);
		assert.deepEqual(plan.affected, [observer]);
		assert.equal(steps.has(unrelated), false);
		assert.equal(steps.has(observer), false);
		for (const { package: expected } of next) {
			const step = steps.get(expected.name);
			assert.equal(step?.action, 'update');
			assert.equal(step.package.version, expected.version);
			assert.equal(step.source.kind, 'repository');
			assert.equal(step.source.repositoryId, original.id);
			assert.equal(
				step.previous?.version,
				previous.find(({ record }) => record.pluginId === expected.name)?.record.version,
			);
			for (const dependency of Object.keys(expected.nexus.dependsOn ?? {})) {
				assert.ok(plan.steps.indexOf(steps.get(dependency)!) >= 0);
				assert.ok(plan.steps.indexOf(steps.get(dependency)!) < plan.steps.indexOf(step));
			}
		}
	}
	const withoutArchiveFix = preview(
		next[0]!,
		previous,
		next.slice(1).filter(({ package: item }) => item.name !== remoteTools),
	);
	assert.deepEqual(withoutArchiveFix.steps, []);
	assert.deepEqual(withoutArchiveFix.blockers, [
		{
			code: 'PLUGIN_DEPENDENCY_VERSION_MISMATCH',
			pluginId: remoteTools,
			required: '^0.0.2',
			actual: '0.0.1',
			path: [workspace, remoteTools],
		},
	]);
});

test('后续依赖约束使已选择复用的包回溯到原仓库的兼容版本', () => {
	const target = release(manifest('@test/target', '1.0.0', { '@test/shared': '*', '@test/extension': '*' }));
	const plan = preview(
		target,
		[installed(manifest('@test/shared', '1.0.0'), alternative)],
		[
			release(manifest('@test/shared', '3.0.0')),
			release(manifest('@test/shared', '2.1.0'), alternative),
			release(manifest('@test/extension', '1.0.0', { '@test/shared': '^2.0.0' })),
		],
	);
	assert.deepEqual(plan.blockers, []);
	assert.deepEqual(
		plan.steps.map(({ package: { name, version }, action }) => [name, version, action]),
		[
			['@test/shared', '2.1.0', 'update'],
			['@test/extension', '1.0.0', 'install'],
			['@test/target', '1.0.0', 'install'],
		],
	);
	assert.equal(plan.steps[0].repository?.id, alternative.id);
});

test('回溯已选择的依赖和逆向消费者，保留只需重新绑定的消费者', () => {
	const target = release(manifest('@test/target', '2.0.0', { '@test/shared': '>=2 <4' }));
	const previous = [
		manifest('@test/target', '1.0.0'),
		manifest('@test/shared', '1.0.0'),
		manifest('@test/consumer', '1.0.0', { '@test/target': '^1.0.0' }),
		manifest('@test/pinned', '1.0.0', { '@test/shared': '^1.0.0 || ^2.0.0' }),
	].map((item) => installed(item));
	const plan = preview(target, previous, [
		release(manifest('@test/shared', '3.0.0')),
		release(manifest('@test/shared', '2.0.0')),
		release(manifest('@test/consumer', '3.0.0', { '@test/target': '^2.0.0', '@test/shared': '^3.0.0' })),
		release(manifest('@test/consumer', '2.0.0', { '@test/target': '^2.0.0', '@test/shared': '^2.0.0' })),
	]);
	assert.deepEqual(plan.blockers, []);
	assert.deepEqual(
		plan.steps.map(({ package: { name, version } }) => [name, version]),
		[
			['@test/shared', '2.0.0'],
			['@test/target', '2.0.0'],
			['@test/consumer', '2.0.0'],
		],
	);
	assert.deepEqual(plan.affected, ['@test/pinned']);
});

test('本地来源、失效原仓库和降级均阻塞隐式联动，返回实际消费者路径', () => {
	const target = release(manifest('@test/target', '2.0.0', { '@test/shared': '^2.0.0' }));
	const registryTarget = installed(manifest('@test/target', '1.0.0'));
	const localConsumer = installed(manifest('@test/consumer', '1.0.0', { '@test/target': '^1.0.0' }), null);
	const missingSource = installed(manifest('@test/shared', '1.0.0'), alternative);
	const foreign = release(manifest('@test/shared', '2.0.0'));
	const targetSources = [original];
	const fromMissingSource = preview(target, [registryTarget, missingSource], [foreign], targetSources);
	assert.deepEqual(fromMissingSource.steps, []);
	assert.deepEqual(fromMissingSource.blockers, [
		{
			code: 'PLUGIN_DEPENDENCY_VERSION_MISMATCH',
			pluginId: '@test/shared',
			required: '^2.0.0',
			actual: '1.0.0',
			path: ['@test/target', '@test/shared'],
		},
	]);
	const downgrade = preview(target, [registryTarget, installed(manifest('@test/shared', '3.0.0'))], [foreign]);
	assert.deepEqual(downgrade.steps, []);
	assert.equal(downgrade.blockers[0].actual, '3.0.0');
	const fromLocal = preview(
		target,
		[registryTarget, localConsumer],
		[foreign, release(manifest('@test/consumer', '2.0.0', { '@test/target': '^2.0.0' }))],
	);
	assert.deepEqual(fromLocal.steps, []);
	assert.deepEqual(fromLocal.blockers, [
		{
			code: 'PLUGIN_DEPENDENCY_VERSION_MISMATCH',
			pluginId: '@test/target',
			required: '^1.0.0',
			actual: '2.0.0',
			path: ['@test/consumer', '@test/target'],
		},
	]);
});

test('没有兼容的消费者版本时保留依赖链，无法取得平台产物时沿用对应诊断', () => {
	const target = release(manifest('@test/target', '2.0.0'));
	const previous = [
		installed(manifest('@test/target', '1.0.0')),
		installed(manifest('@test/consumer', '1.0.0', { '@test/target': '^1.0.0' })),
	];
	const noCompatible = preview(target, previous, [
		release(manifest('@test/consumer', '2.0.0', { '@test/target': '^3.0.0' })),
	]);
	assert.deepEqual(noCompatible.steps, []);
	assert.deepEqual(noCompatible.blockers, [
		{
			code: 'PLUGIN_DEPENDENCY_VERSION_MISMATCH',
			pluginId: '@test/target',
			required: '^3.0.0',
			actual: '2.0.0',
			path: ['@test/consumer', '@test/target'],
		},
	]);
	const unavailable = preview(target, previous, [
		release(manifest('@test/consumer', '2.0.0', { '@test/target': '^2.0.0' }), original, []),
		release(manifest('@test/consumer', '2.0.0', { '@test/target': '^2.0.0' }), alternative),
	]);
	assert.deepEqual(unavailable.steps, []);
	assert.deepEqual(unavailable.blockers, [{ code: 'PLUGIN_ARTIFACT_UNAVAILABLE', pluginId: '@test/consumer' }]);
});

test('补装归档版本时用目标已安装的依赖校验版本范围', () => {
	const owner = '@test/backup-owner';
	const dependency = '@test/backup-dependency';
	const dependsOn = { [dependency]: '^2.0.0' };
	const owners = [{ pluginId: owner, pluginVersion: '1.0.0' }];
	const packages = [
		{ ...owners[0], repositoryUrl: original.url, dependsOn, enabled: true },
		{ pluginId: dependency, pluginVersion: '2.0.0', repositoryUrl: original.url, dependsOn: {}, enabled: true },
	];
	const catalog = [{ id: owner, versions: [release(manifest(owner, '1.0.0', dependsOn))] }];

	function plan(version: string) {
		return planBackupPackages(owners, packages, [installed(manifest(dependency, version))], [original], catalog);
	}

	const compatible = plan('2.1.0');
	assert.equal(compatible.present[0]?.version, '2.1.0');
	assert.deepEqual(
		compatible.installs.map(({ step }) => [step.package.name, step.package.version]),
		[[owner, '1.0.0']],
	);
	assert.throws(() => plan('3.0.0'), { code: 'BACKUP_PLUGIN_DEPENDENCY_UNAVAILABLE' });
});
