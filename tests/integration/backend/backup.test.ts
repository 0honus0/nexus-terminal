import { version as hostVersion } from '../../../package.json' with { type: 'json' };
import assert from 'node:assert/strict';
import { createHash, randomBytes } from 'node:crypto';
import { on, once } from 'node:events';
import { mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { test } from 'node:test';
import { setTimeout as wait } from 'node:timers/promises';
import { gzipSync } from 'node:zlib';
import { sql } from 'kysely';
import { create as createArchive } from 'tar';
import { WebSocket } from 'ws';
import { App } from '../../../src/app/node/app.js';
import {
	backupBase,
	BackupFileSchema,
	BackupJobSchema,
	BackupPlanSchema,
	BackupStatusSchema,
	BackupStatusTopic,
} from '../../../src/backup/backup-http-types.js';
import { BackupDataApi } from '../../../src/backup/node/backup-data-api.js';
import { BackupPluginId, type BackupTable } from '../../../src/backup/backup-types.js';
import { pluginTablePrefix } from '../../../src/database/node/database-api.js';
import { MarketplaceApi } from '../../../src/marketplace/node/marketplace-api.js';
import type { MarketplaceBackupPlan } from '../../../src/marketplace/node/marketplace-backup.js';
import { MarketplacePackages } from '../../../src/marketplace/node/marketplace-packages.js';
import { MarketplaceRepositorySchema } from '../../../src/marketplace/marketplace-catalog-types.js';
import { MarketplaceRuntimeImpactSchema } from '../../../src/marketplace/marketplace-http-types.js';
import { MarketplaceInstallPlanSchema } from '../../../src/marketplace/marketplace-install-types.js';
import { MarketplaceStorage, marketplaceMigrations } from '../../../src/marketplace/node/marketplace-storage.js';
import { MarketplaceOperationSchema, MarketplacePluginId } from '../../../src/marketplace/marketplace-types.js';
import { inspectPluginPackage } from '../../../src/plugin/plugin-api.node.js';
import { PluginScope } from '../../../src/plugin/plugin-api.js';
import {
	backup as settingsBackup,
	migrations as settingsMigrations,
	SettingsStorage,
} from '../../../src/settings/node/settings-storage.js';
import { settingsBase, SettingsSnapshotSchema } from '../../../src/settings/settings-http-types.js';
import { defaultSettings, SettingsPluginId } from '../../../src/settings/settings-types.js';
import { readPluginRuntime } from './plugin-test-host.js';
import { StateMessageSchema } from '../../../src/state/state-ws-types.js';

const pluginId = '@test/backup-fixture';
const password = 'backup-password';
const secretContext = 'fixture-secret';
type Tables = { items: { id: string; label: string; secret: Uint8Array; excluded: string } };

test('备份已停用插件，跨宿主重加密密文，恢复完成后重新启用目标插件', { timeout: 20000 }, async (t) => {
	const root = await mkdtemp(join(tmpdir(), 'nexus-backup-'));
	const directory = join(root, 'plugin');
	const source = new App({ dataDirectory: join(root, 'source'), logLevel: 'fatal' });
	const target = new App({ dataDirectory: join(root, 'target'), logLevel: 'fatal' });
	const scope = new PluginScope(() => {});
	t.after(async () => {
		await scope.close();
		await Promise.all([source.close(), target.close()]);
		await rm(root, { recursive: true, force: true });
	});
	await mkdir(directory);
	await writeFile(
		join(directory, 'package.json'),
		JSON.stringify({
			name: pluginId,
			version: '1.0.0',
			type: 'module',
			peerDependencies: { 'nexus-terminal': '^' + hostVersion },
			nexus: { kind: 'extension', entry: { backend: 'index.mjs' } },
		}),
	);
	await writeFile(
		join(directory, 'index.mjs'),
		`
		export const backup = [{ table: 'items', version: 1, keys: ['id'],
			fields: { id: 'plain', label: 'plain', secret: { secret: '${secretContext}' } } }];
		export const migrations = {
			async getMigrations() {
				return { tables: { async up(db) {
					await db.schema.createTable('items').addColumn('id', 'text', (column) => column.primaryKey())
						.addColumn('label', 'text').addColumn('secret','blob')
						.addColumn('excluded', 'text', (column) => column.defaultTo('local')).execute();
				} } };
			}
		};
		export function activate(ctx) { ctx.self.readiness.set({ state: 'ready' }); }
	`,
	);
	const installed = await inspectPluginPackage(directory);

	const setup = async (app: App, label: string) => {
		await app.initialize();
		await app.startBuiltinPlugins();
		const database = app.services.get('database');
		const storage = new MarketplaceStorage(database.bind(MarketplacePluginId, scope));
		await storage.register(installed);
		await storage.setEnabled(pluginId, true);
		await app.startExternalPlugins();
		const crypto = app.services.get('crypto').bind(pluginId, scope);
		const secret = await crypto.encrypt(Buffer.from(label), { mode: 'local', context: secretContext });
		assert.ok(secret.isOk());
		const client = database.bind(pluginId, scope);
		await client.withClient((db) =>
			db
				.$extendTables<Tables>()
				.insertInto('items')
				.values({ id: 'same', label, secret: secret.value, excluded: label + '-local' })
				.execute(),
		);
		const origin = app.services.get('http').origin;
		const auth = await fetch(origin + '/api/auth/initialize', {
			method: 'POST',
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify({ username: 'test', password: 'fixture-owner' }),
		});
		assert.equal(auth.status, 201);
		const cookie = auth.headers.get('set-cookie')!.split(';')[0];

		function call(path: string, data?: object, method = data ? 'POST' : 'GET') {
			return fetch(origin + path, {
				method,
				headers: { cookie, 'content-type': 'application/json' },
				...(data && { body: JSON.stringify(data) }),
			});
		}

		return { origin, cookie, call, client, crypto, secret: secret.value };
	};

	const from = await setup(source, 'source data');
	const to = await setup(target, 'target data');

	assert.deepEqual(SettingsSnapshotSchema.parse(await (await from.call(settingsBase)).json()), {
		revision: 0,
		preferences: defaultSettings,
	});
	const initialized = SettingsSnapshotSchema.parse(await (await from.call(settingsBase, { locale: 'zh' })).json());
	assert.equal(initialized.revision, 1);
	assert.equal(initialized.preferences.locale, 'zh');
	const lateInitializer = SettingsSnapshotSchema.parse(
		await (await from.call(settingsBase, { locale: 'en' })).json(),
	);
	assert.deepEqual(lateInitializer, initialized);
	const repeated = await from.call(settingsBase, { locale: 'zh' }, 'PATCH');
	assert.equal(repeated.status, 200);
	assert.deepEqual(SettingsSnapshotSchema.parse(await repeated.json()), initialized);

	const updated = await from.call(
		settingsBase,
		{
			animationSpeed: 1.9,
			motionEffects: false,
			theme: 'dark',
			windowTitlebarSize: 'compact',
			dialogTitlebarSize: 'comfortable',
		},
		'PATCH',
	);
	assert.equal(updated.status, 200);
	await updated.body?.cancel();
	for (const animationSpeed of [0.7, 0.9]) {
		const response = await to.call(settingsBase, { animationSpeed }, 'PATCH');
		assert.equal(response.status, 200);
		await response.body?.cancel();
	}
	const settingsBefore = SettingsSnapshotSchema.parse(await (await to.call(settingsBase)).json());

	const pluginEndpoint = `/api/plugins/${encodeURIComponent(MarketplacePluginId)}/manager/plugins/${encodeURIComponent(pluginId)}`;
	const impactResponse = await from.call(pluginEndpoint + '/runtime-impact');
	assert.equal(impactResponse.status, 200);
	const impact = MarketplaceRuntimeImpactSchema.parse(await impactResponse.json());
	const stopped = await from.call(pluginEndpoint, { enabled: false, impactRevision: impact.revision }, 'PATCH');
	assert.equal(stopped.status, 202);
	const stopJob = MarketplaceOperationSchema.parse(await stopped.json());
	const stopPath = `/api/plugins/${encodeURIComponent(MarketplacePluginId)}/manager/operations/${stopJob.id}`;
	const deadline = AbortSignal.timeout(3000);
	for (;;) {
		deadline.throwIfAborted();
		const operation = MarketplaceOperationSchema.parse(await (await from.call(stopPath)).json());
		if (operation.state === 'succeeded') break;
		assert.notEqual(operation.state, 'failed');
		await wait(20, undefined, { signal: deadline });
	}
	assert.equal(
		(await readPluginRuntime(from.origin, from.cookie)).find((row) => row.pluginId === pluginId)?.runtime,
		'stopped',
	);
	assert.equal((await fetch(to.origin + backupBase + '/status')).status, 401);

	const exported = await from.call(backupBase + '/export', { password });
	assert.equal(exported.status, 200, exported.status === 200 ? '' : await exported.text());
	const file = BackupFileSchema.parse(await exported.json());
	const wrong = await to.call(backupBase + '/preview', { password: 'wrong-password', file });
	assert.equal(wrong.status, 400);
	const previewed = await to.call(backupBase + '/preview', { password, file });
	assert.equal(previewed.status, 200, previewed.status === 200 ? '' : await previewed.text());
	const plan = BackupPlanSchema.parse(await previewed.json());
	assert.deepEqual(plan.tables, [
		{ pluginId: SettingsPluginId, table: 'preferences', rows: 1 },
		{ pluginId, table: 'items', rows: 1 },
	]);
	const withoutPreview = await to.call(backupBase + '/restore', {
		password,
		file,
		token: '00000000-0000-4000-8000-000000000000',
	});
	assert.equal(withoutPreview.status, 409);
	const otherPreview = await to.call(backupBase + '/preview', { password, file });
	assert.equal(otherPreview.status, 200);
	const otherPlan = BackupPlanSchema.parse(await otherPreview.json());
	assert.notEqual(otherPlan.token, plan.token);

	const socket = new WebSocket(to.origin.replace('http:', 'ws:') + '/api/state/ws', {
		headers: { cookie: to.cookie },
	});
	const events = on(socket, 'message', { signal: AbortSignal.timeout(5000) });
	try {
		await once(socket, 'open');
		socket.send(JSON.stringify({ type: 'subscribe', topic: BackupStatusTopic }));
		await events.next();
		const response = await to.call(backupBase + '/restore', { password, file, token: plan.token });
		assert.equal(response.status, 202);
		const accepted = BackupStatusSchema.parse(await response.json());
		for await (const [raw] of events) {
			const frame = StateMessageSchema.parse(JSON.parse(String(raw)));
			if (frame.type !== 'patch') continue;
			const state = BackupJobSchema.parse(await (await to.call(backupBase + '/status')).json());
			if (state.job?.id !== accepted.id || state.job.state === 'restoring') continue;
			assert.equal(state.job.state, 'succeeded');
			break;
		}
	} finally {
		socket.terminate();
	}
	const afterRestore = await to.call(backupBase + '/restore', { password, file, token: otherPlan.token });
	assert.equal(afterRestore.status, 409);
	assert.equal((await afterRestore.json()).code, 'BACKUP_PREVIEW_EXPIRED');
	const row = await to.client.withClient((db) =>
		db.$extendTables<Tables>().selectFrom('items').selectAll().executeTakeFirstOrThrow(),
	);
	assert.equal(row.label, 'source data');
	assert.equal(row.excluded, 'target data-local');
	assert.notDeepEqual(row.secret, from.secret);
	const restored = await to.crypto.decrypt(row.secret, { mode: 'local', context: secretContext });
	assert.ok(restored.isOk());
	assert.equal(Buffer.from(restored.value).toString(), 'source data');
	assert.equal(
		(await readPluginRuntime(to.origin, to.cookie)).find((row) => row.pluginId === pluginId)?.runtime,
		'running',
	);
	const settingsAfter = SettingsSnapshotSchema.parse(await (await to.call(settingsBase)).json());
	assert.equal(settingsAfter.revision, settingsBefore.revision + 1);
	assert.equal(settingsAfter.preferences.animationSpeed, 1.9);
	assert.equal(settingsAfter.preferences.motionEffects, false);
	assert.equal(settingsAfter.preferences.theme, 'dark');
	assert.equal(settingsAfter.preferences.locale, 'zh');
	assert.equal(settingsAfter.preferences.windowTitlebarSize, 'compact');
	assert.equal(settingsAfter.preferences.dialogTitlebarSize, 'comfortable');
	const late = SettingsSnapshotSchema.parse(await (await to.call(settingsBase, { locale: 'en' })).json());
	assert.deepEqual(late, settingsAfter);
});

test('含 5 MiB 图片数据的备份可导出、预览并完整恢复', { timeout: 15000 }, async (t) => {
	const root = await mkdtemp(join(tmpdir(), 'nexus-backup-image-'));
	const resources = new AsyncDisposableStack();
	resources.defer(() => rm(root, { recursive: true, force: true }));
	const app = new App({ dataDirectory: join(root, 'data'), logLevel: 'fatal' });
	resources.defer(() => app.close());
	const scope = new PluginScope(() => {});
	resources.defer(() => scope.close());
	t.after(() => resources.disposeAsync());

	const directory = join(root, 'plugin');
	await mkdir(directory);
	await Promise.all([
		writeFile(
			join(directory, 'package.json'),
			JSON.stringify({
				name: pluginId,
				version: '1.0.0',
				type: 'module',
				peerDependencies: { 'nexus-terminal': '>=' + hostVersion },
				nexus: { kind: 'extension', entry: { backend: 'index.mjs' } },
			}),
		),
		writeFile(
			join(directory, 'index.mjs'),
			`export const backup = [{ table: 'background_images', version: 1, keys: ['id'], fields: { id: 'plain', document: 'plain' } }];
			export const migrations = { async getMigrations() { return { '001_images': { async up(db) {
				await db.schema.createTable('background_images').addColumn('id', 'text', (c) => c.primaryKey())
					.addColumn('document', 'text', (c) => c.notNull()).execute();
			} } }; } };
			export function activate(ctx) { ctx.self.readiness.set({ state: 'ready' }); }`,
		),
	]);
	await app.initialize();
	await app.startBuiltinPlugins();
	const database = app.services.get('database');
	const marketplace = new MarketplaceStorage(database.bind(MarketplacePluginId, scope));
	await marketplace.register(await inspectPluginPackage(directory));
	await marketplace.setEnabled(pluginId, true);
	await app.startExternalPlugins();
	const storage = database.bind(pluginId, scope);
	type Images = { background_images: { id: string; document: string } };
	const bytes = 5 * 1024 * 1024;
	const document = JSON.stringify({ mime: 'image/png', bytes, data: randomBytes(bytes).toString('base64') });
	await storage.withClient((db) =>
		db.$extendTables<Images>().insertInto('background_images').values({ id: 'background', document }).execute(),
	);

	const origin = app.services.get('http').origin;
	const login = await fetch(origin + '/api/auth/initialize', {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ username: 'fixture', password: 'fixture-owner' }),
	});
	assert.equal(login.status, 201);
	const cookie = login.headers.get('set-cookie')!.split(';', 1)[0];
	await login.arrayBuffer();

	function request(path: string, body?: object) {
		return fetch(origin + path, {
			method: body ? 'POST' : 'GET',
			headers: { cookie, 'content-type': 'application/json' },
			body: body && JSON.stringify(body),
		});
	}

	const exported = await request(backupBase + '/export', { password });
	assert.equal(exported.status, 200, exported.ok ? '' : await exported.text());
	const file = BackupFileSchema.parse(await exported.json());
	assert.ok(file.payload.length > 2 * 1024 * 1024);
	const ordinary = await request(settingsBase, { file });
	assert.equal(ordinary.status, 413);
	assert.equal((await ordinary.json()).code, 'HTTP_PAYLOAD_TOO_LARGE');

	await storage.withClient((db) => db.$extendTables<Images>().deleteFrom('background_images').execute());
	const preview = await request(backupBase + '/preview', { password, file });
	assert.equal(preview.status, 200, preview.ok ? '' : await preview.text());
	const { token } = BackupPlanSchema.parse(await preview.json());
	const restore = await request(backupBase + '/restore', { password, file, token });
	assert.equal(restore.status, 202, restore.ok ? '' : await restore.text());
	const { id } = BackupStatusSchema.parse(await restore.json());
	const deadline = AbortSignal.timeout(5000);
	for (;;) {
		const { job } = BackupJobSchema.parse(await (await request(backupBase + '/status')).json());
		if (job?.id === id && job.state !== 'restoring') {
			assert.equal(job.state, 'succeeded', JSON.stringify(job));
			break;
		}
		await wait(20, undefined, { signal: deadline });
	}
	const saved = await storage.withClient((db) =>
		db.$extendTables<Images>().selectFrom('background_images').selectAll().executeTakeFirstOrThrow(),
	);
	assert.equal(
		createHash('sha256').update(saved.document).digest('hex'),
		createHash('sha256').update(document).digest('hex'),
	);
});

test('宿主升级后仍可恢复符合当前备份表声明的内置偏好', async (t) => {
	const directory = await mkdtemp(join(tmpdir(), 'nexus-backup-settings-version-'));
	const resources = new AsyncDisposableStack();
	resources.defer(() => rm(directory, { recursive: true, force: true }));
	const app = new App({ dataDirectory: directory, logLevel: 'fatal' });
	resources.defer(() => app.close());
	const scope = new PluginScope(() => {});
	resources.defer(() => scope.close());
	t.after(() => resources.disposeAsync());
	await app.initialize();
	const database = app.services.get('database');
	await database.migratePlugin(SettingsPluginId, settingsMigrations, scope.signal);
	const storage = new SettingsStorage(database.bind(SettingsPluginId, scope));
	const backup = new BackupDataApi({ database, crypto: app.services.get('crypto') });
	const table = settingsBackup[0];
	await backup.register(SettingsPluginId, hostVersion, settingsBackup, scope.signal);
	backup.registerHostTable(
		SettingsPluginId,
		table.table,
		{
			validate: (rows) => storage.validateBackupRows(rows),

			written: (db, name) => storage.incrementBackupRevision(db, name),

			async committed() {},
		},
		scope,
	);

	// 0.0.1 的偏好还没有弹窗标题栏尺寸与窗口主题色。
	const preferences = {
		...defaultSettings,
		theme: 'dark',
		dialogTitlebarSize: undefined,
		windowThemeColor: undefined,
	};
	const entry = {
		pluginId: SettingsPluginId,
		pluginVersion: '0.0.1',
		table,
		rows: [{ id: 'owner', value: JSON.stringify(preferences) }],
	};
	const incompatible = backup.parse({ packages: [], entries: [{ ...entry, table: { ...table, version: 2 } }] });
	await assert.rejects(backup.preview(incompatible, scope), { code: 'BACKUP_VERSION_MISMATCH' });
	const compatible = backup.parse({ packages: [], entries: [entry] });
	assert.deepEqual((await backup.preview(compatible, scope)).tables, [
		{ pluginId: SettingsPluginId, table: table.table, rows: 1 },
	]);
	await backup.restore(compatible, scope);
	const restored = await storage.read();
	assert.equal(restored.revision, 1);
	assert.equal(restored.preferences.theme, 'dark');
});

test('普通插件与依赖升版后按当前备份表声明恢复，停用的插件先准备存储', { timeout: 15000 }, async (t) => {
	const root = await mkdtemp(join(tmpdir(), 'nexus-backup-plugin-upgrade-'));
	const resources = new AsyncDisposableStack();
	resources.defer(() => rm(root, { recursive: true, force: true }));
	const app = new App({ dataDirectory: join(root, 'data'), logLevel: 'fatal' });
	resources.defer(() => app.close());
	const scope = new PluginScope(() => {});
	resources.defer(() => scope.close());
	t.after(() => resources.disposeAsync());

	const provider = '@test/backup-provider';
	const table: BackupTable = { table: 'items', version: 1, keys: ['id'], fields: { id: 'plain', label: 'plain' } };

	async function fixture(name: string, dependsOn: Record<string, string>, script: string) {
		const directory = join(root, name);
		await mkdir(directory, { recursive: true });
		await Promise.all([
			writeFile(
				join(directory, 'package.json'),
				JSON.stringify({
					name,
					version: '2.0.0',
					type: 'module',
					peerDependencies: { 'nexus-terminal': '>=' + hostVersion },
					nexus: { kind: 'extension', entry: { backend: 'index.mjs' }, dependsOn },
				}),
			),
			writeFile(join(directory, 'index.mjs'), script),
		]);
		return inspectPluginPackage(directory);
	}

	const [dependency, target] = await Promise.all([
		fixture(provider, {}, "export function activate(ctx) { ctx.self.readiness.set({ state: 'ready' }); }"),
		fixture(
			pluginId,
			{ [provider]: '^2.0.0' },
			`export const backup = ${JSON.stringify([table])};
			export const migrations = { async getMigrations() { return { '002_prepared': { async up(db) {
				await db.schema.createTable('prepared').addColumn('id', 'text').execute();
			} } }; } };
			export function activate() { throw new Error('disabled plugin activated'); }`,
		),
	]);
	await app.initialize();
	await app.startBuiltinPlugins();
	const database = app.services.get('database');
	const storage = new MarketplaceStorage(database.bind(MarketplacePluginId, scope));
	const crypto = app.services.get('crypto');
	const data = new BackupDataApi({ database, crypto });
	const physical = pluginTablePrefix(pluginId);
	await database.withClient(async (db) => {
		await sql`create table ${sql.id(physical + 'items')} (id text primary key, label text)`.execute(db);
		await sql`insert into ${sql.id(physical + 'items')} values ('item', 'current')`.execute(db);
	});
	await data.register(pluginId, '1.0.0', [table], scope.signal);
	await storage.register(dependency);
	await storage.setEnabled(provider, true);
	await storage.register(target);
	await app.startExternalPlugins();

	const origin = app.services.get('http').origin;
	const login = await fetch(origin + '/api/auth/initialize', {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ username: 'fixture', password: 'fixture-owner' }),
	});
	assert.equal(login.status, 201);
	const cookie = login.headers.get('set-cookie')!.split(';', 1)[0];
	await login.arrayBuffer();

	function call(path: string, payload?: object) {
		return fetch(origin + backupBase + path, {
			method: payload ? 'POST' : 'GET',
			headers: { cookie, 'content-type': 'application/json' },
			body: payload && JSON.stringify(payload),
		});
	}

	async function archive(version: number) {
		const backup = {
			packages: [
				{ pluginId, pluginVersion: '1.0.0', enabled: true, dependsOn: { [provider]: '^1.0.0' } },
				{ pluginId: provider, pluginVersion: '1.0.0', enabled: true, dependsOn: {} },
			],
			entries: [
				{
					pluginId,
					pluginVersion: '1.0.0',
					table: { ...table, version },
					rows: [{ id: 'item', label: 'restored' }],
				},
			],
		};
		const encrypted = await crypto.bind(BackupPluginId, scope).encrypt(gzipSync(JSON.stringify(backup)), {
			mode: 'password',
			password,
			context: 'nexus.backup.v1',
		});
		assert.ok(encrypted.isOk());
		return { format: 1, payload: Buffer.from(encrypted.value).toString('base64') };
	}

	async function confirm(file: Awaited<ReturnType<typeof archive>>) {
		const preview = await call('/preview', { file, password });
		assert.equal(preview.status, 200, preview.status === 200 ? '' : await preview.text());
		const plan = BackupPlanSchema.parse(await preview.json());
		assert.deepEqual(plan.installs, []);
		const response = await call('/restore', { file, password, token: plan.token });
		assert.equal(response.status, 202);
		const { id } = BackupStatusSchema.parse(await response.json());
		const deadline = AbortSignal.timeout(5000);
		for (;;) {
			const { job } = BackupJobSchema.parse(await (await call('/status')).json());
			if (job?.id === id && job.state !== 'restoring') return job;
			await wait(20, undefined, { signal: deadline });
		}
	}

	const exported = await call('/export', { password });
	assert.equal(exported.status, 200, exported.status === 200 ? '' : await exported.text());
	const exportedFile = BackupFileSchema.parse(await exported.json());
	const exportedPreview = await call('/preview', { file: exportedFile, password });
	assert.equal(exportedPreview.status, 200);
	const { tables } = BackupPlanSchema.parse(await exportedPreview.json());
	assert.ok(tables.some((entry) => entry.pluginId === pluginId && entry.table === 'items' && entry.rows === 1));

	const incompatible = await archive(2);
	assert.equal((await confirm(incompatible)).error, 'BACKUP_TARGET_MISMATCH');
	assert.deepEqual((await data.export(scope)).entries.find((entry) => entry.pluginId === pluginId)?.rows, [
		{ id: 'item', label: 'current' },
	]);
	assert.equal(
		(await database.withClient((db) => db.introspection.getTables())).some(
			({ name }) => name === physical + 'prepared',
		),
		false,
	);

	const compatible = await archive(1);
	assert.equal((await confirm(compatible)).state, 'succeeded');
	assert.equal((await storage.get(pluginId))?.version, '2.0.0');
	assert.equal((await storage.get(pluginId))?.enabled, false);
	assert.equal(
		(await readPluginRuntime(origin, cookie)).some((entry) => entry.pluginId === pluginId),
		false,
	);
	const restored = (await data.export(scope)).entries.find((entry) => entry.pluginId === pluginId);
	assert.equal(restored?.pluginVersion, '2.0.0');
	assert.deepEqual(restored?.rows, [{ id: 'item', label: 'restored' }]);
	const rejected = await call('/preview', { file: incompatible, password });
	assert.equal(rejected.status, 409);
	assert.equal((await rejected.json()).code, 'BACKUP_TARGET_MISMATCH');
});

test('备份恢复校验数据时协调其他写入，其他连接仍可读取已提交的数据', async (t) => {
	const directory = await mkdtemp(join(tmpdir(), 'nexus-backup-concurrent-write-'));
	const resources = new AsyncDisposableStack();
	resources.defer(() => rm(directory, { recursive: true, force: true }));
	const app = new App({ dataDirectory: directory, logLevel: 'fatal' });
	resources.defer(() => app.close());
	const scope = new PluginScope(() => {});
	resources.defer(() => scope.close());
	t.after(() => resources.disposeAsync());
	await app.initialize();
	const database = app.services.get('database');
	const backup = new BackupDataApi({ database, crypto: app.services.get('crypto') });
	const table: BackupTable = { table: 'items', version: 1, keys: ['id'], fields: { id: 'plain', label: 'plain' } };
	const items = sql.id(pluginTablePrefix(pluginId) + table.table);
	await database.withClient(async (db) => {
		await sql`create table ${items} (id text primary key, label text not null)`.execute(db);
		await sql`insert into ${items} values ('item', 'before')`.execute(db);
		await sql`create table other_plugin_items (id text primary key)`.execute(db);
	});
	await backup.register(pluginId, '1.0.0', [table], scope.signal);
	using other = new DatabaseSync(join(directory, 'nexus.sqlite'), { timeout: 0 });
	const write = other.prepare('insert into other_plugin_items values (?)');
	const item = other.prepare('select label from ' + pluginTablePrefix(pluginId) + table.table + ' where id = ?');
	let checked = false;
	backup.registerHostTable(
		pluginId,
		table.table,
		{
			validate() {
				assert.equal(item.get('item')?.label, 'before');
				try {
					write.run('concurrent');
				} catch (cause) {
					assert.match(String(cause), /database is locked/u);
					checked = true;
				}
			},

			async written() {},

			async committed() {},
		},
		scope,
	);
	const archive = backup.parse({
		packages: [],
		entries: [{ pluginId, pluginVersion: '1.0.0', table, rows: [{ id: 'item', label: 'after' }] }],
	});
	await backup.restore(archive, scope);
	assert.equal(checked, true);
	assert.equal(item.get('item')?.label, 'after');
	assert.equal(write.run('concurrent').changes, 1);
});

test('恢复普通外键时允许前向引用，无效引用回滚，并拦截触发器和级联副作用', async (t) => {
	const root = await mkdtemp(join(tmpdir(), 'nexus-backup-fk-'));
	const app = new App({ dataDirectory: root, logLevel: 'fatal' });
	const scope = new PluginScope(() => {});
	t.after(async () => {
		await scope.close();
		await app.close();
		await rm(root, { recursive: true, force: true });
	});
	await app.initialize();
	const database = app.services.get('database');
	const backup = new BackupDataApi({ database, crypto: app.services.get('crypto') });
	await backup.initialize(scope.signal);

	const prefix = pluginTablePrefix(pluginId);
	const parents = sql.id(prefix + 'parents');
	const children = sql.id(prefix + 'children');
	const retained = sql.id(prefix + 'retained');
	const marker = sql.id(prefix + 'marker');
	await database.withClient(async (db) => {
		await sql`create table ${parents} (id text primary key, code text unique not null)`.execute(db);
		await sql`create table ${children} (id text primary key, parent text references ${parents}(id))`.execute(db);
		await sql`create table ${retained} (id text primary key, parent text references ${parents}(code) on update cascade)`.execute(
			db,
		);
		await sql`create table ${marker} (id text primary key)`.execute(db);
		await sql`insert into ${marker} values ('existing')`.execute(db);
		await sql`create trigger backup_marker after delete on ${marker} begin select 1; end`.execute(db);
	});
	const definitions: BackupTable[] = [
		{ table: 'children', version: 1, keys: ['id'], fields: { id: 'plain', parent: 'plain' } },
		{ table: 'parents', version: 1, keys: ['id'], fields: { id: 'plain', code: 'plain' } },
		{ table: 'marker', version: 1, keys: ['id'], fields: { id: 'plain' } },
	];
	await backup.register(pluginId, '1.0.0', definitions, scope.signal);

	const archive = (child: string, code: string, markerRows = [{ id: 'existing' }]) =>
		backup.parse({
			packages: [],
			entries: [[{ id: 'child', parent: child }], [{ id: 'parent', code }], markerRows].map((rows, index) => ({
				pluginId,
				pluginVersion: '1.0.0',
				table: definitions[index],
				rows,
			})),
		});

	const valid = archive('parent', 'original');
	assert.throws(() => backup.parse({ entries: valid.entries }));
	await backup.preview(valid, scope);
	await backup.restore(valid, scope);
	const invalid = archive('missing', 'updated');
	await assert.rejects(backup.restore(invalid, scope), /FOREIGN KEY constraint failed/u);
	assert.deepEqual(await backup.export(scope), { entries: valid.entries });

	await database.withClient((db) => sql`insert into ${retained} values ('local', 'original')`.execute(db));
	const cascade = archive('parent', 'updated');
	await assert.rejects(backup.preview(cascade, scope), { code: 'BACKUP_RESTORE_RELATIONSHIP_UNSAFE' });
	await assert.rejects(backup.restore(cascade, scope), { code: 'BACKUP_RESTORE_RELATIONSHIP_UNSAFE' });
	const triggered = archive('parent', 'original', []);
	await assert.rejects(backup.preview(triggered, scope), { code: 'BACKUP_RESTORE_TRIGGER_UNSAFE' });
	await assert.rejects(backup.restore(triggered, scope), { code: 'BACKUP_RESTORE_TRIGGER_UNSAFE' });
	assert.deepEqual(await backup.export(scope), { entries: valid.entries });

	// 即使归档会先删除子行，执行也遵循预览对原始引用关系的整批检查。
	const retainedTable: BackupTable = {
		table: 'retained',
		version: 1,
		keys: ['id'],
		fields: { id: 'plain', parent: 'plain' },
	};
	await backup.register(pluginId, '1.0.0', [...definitions, retainedTable], scope.signal);
	const removesReference = backup.parse({
		packages: [],
		entries: [{ pluginId, pluginVersion: '1.0.0', table: retainedTable, rows: [] }, ...cascade.entries],
	});
	await assert.rejects(backup.preview(removesReference, scope), { code: 'BACKUP_RESTORE_RELATIONSHIP_UNSAFE' });
	await assert.rejects(backup.restore(removesReference, scope), { code: 'BACKUP_RESTORE_RELATIONSHIP_UNSAFE' });
	const saved = await backup.export(scope);
	assert.deepEqual(saved.entries.find(({ table }) => table.table === 'retained')?.rows, [
		{ id: 'local', parent: 'original' },
	]);
});

test('恢复时先删除归档范围内的关联行，保护范围外的级联引用', async (t) => {
	const root = await mkdtemp(join(tmpdir(), 'nexus-backup-delete-order-'));
	const app = new App({ dataDirectory: root, logLevel: 'fatal' });
	const scope = new PluginScope(() => {});
	t.after(async () => {
		await scope.close();
		await app.close();
		await rm(root, { recursive: true, force: true });
	});
	await app.initialize();
	const database = app.services.get('database');
	const backup = new BackupDataApi({ database, crypto: app.services.get('crypto') });
	const prefix = pluginTablePrefix(pluginId);
	const profile = sql.id(prefix + 'profiles');
	const proxy = sql.id(prefix + 'proxies');
	const local = sql.id(prefix + 'local');
	await database.withClient(async (db) => {
		await sql`create table ${profile} (id text primary key)`.execute(db);
		await sql`create table ${proxy} (profile_id text primary key references ${profile}(id) on delete cascade)`.execute(
			db,
		);
		await sql`create table ${local} (profile_id text primary key references ${profile}(id) on delete cascade)`.execute(
			db,
		);
		await sql`insert into ${profile} values ('kept'), ('added')`.execute(db);
		await sql`insert into ${proxy} values ('added')`.execute(db);
		await sql`insert into ${local} values ('added')`.execute(db);
	});
	const profiles: BackupTable = { table: 'profiles', version: 1, keys: ['id'], fields: { id: 'plain' } };
	const proxies: BackupTable = {
		table: 'proxies',
		version: 1,
		keys: ['profile_id'],
		fields: { profile_id: 'plain' },
	};
	await backup.register(pluginId, '1.0.0', [profiles, proxies], scope.signal);
	const archive = backup.parse({
		packages: [],
		entries: [
			{ pluginId, pluginVersion: '1.0.0', table: profiles, rows: [{ id: 'kept' }] },
			{ pluginId, pluginVersion: '1.0.0', table: proxies, rows: [] },
		],
	});
	await assert.rejects(backup.preview(archive, scope), { code: 'BACKUP_RESTORE_RELATIONSHIP_UNSAFE' });
	await assert.rejects(backup.restore(archive, scope), { code: 'BACKUP_RESTORE_RELATIONSHIP_UNSAFE' });
	await database.withClient(async (db) => {
		assert.equal((await sql`select * from ${proxy}`.execute(db)).rows.length, 1);
		assert.equal((await sql`select * from ${local}`.execute(db)).rows.length, 1);
		await sql`delete from ${local}`.execute(db);
	});
	await backup.preview(archive, scope);
	await backup.restore(archive, scope);
	assert.deepEqual(
		(await backup.export(scope)).entries.sort((a, b) => a.table.table.localeCompare(b.table.table)),
		archive.entries,
	);
});

test('备份按批匹配复合主键，沿用 SQLite 排序规则、亲和性和重复检测', async (t) => {
	const root = await mkdtemp(join(tmpdir(), 'nexus-backup-keys-'));
	const app = new App({ dataDirectory: root, logLevel: 'fatal' });
	const scope = new PluginScope(() => {});
	t.after(async () => {
		await scope.close();
		await app.close();
		await rm(root, { recursive: true, force: true });
	});
	await app.initialize();
	const database = app.services.get('database');
	const backup = new BackupDataApi({ database, crypto: app.services.get('crypto') });
	await backup.initialize(scope.signal);

	const prefix = pluginTablePrefix(pluginId);
	const items = sql.id(prefix + 'items');
	const aliases = sql.id(prefix + 'aliases');
	await database.withClient(async (db) => {
		await sql`create table ${items} (name text collate nocase, slot integer, label text, primary key(name, slot))`.execute(
			db,
		);
		await sql`with recursive ids(slot) as (select 1 union all select slot + 1 from ids where slot < 334)
			insert into ${items} select 'Saved', slot, 'before' from ids`.execute(db);
		await sql`create table ${aliases} (name text collate nocase)`.execute(db);
		await sql`create unique index ${sql.id(prefix + 'alias_key')} on ${aliases}(name collate binary)`.execute(db);
		await sql`insert into ${aliases} values ('Saved'), ('saved')`.execute(db);
	});
	const itemTable: BackupTable = {
		table: 'items',
		version: 1,
		keys: ['name', 'slot'],
		fields: { name: 'plain', slot: 'plain', label: 'plain' },
	};
	const aliasTable: BackupTable = { table: 'aliases', version: 1, keys: ['name'], fields: { name: 'plain' } };
	await backup.register(pluginId, '1.0.0', [itemTable, aliasTable], scope.signal);

	const rows = Array.from({ length: 334 }, (_, index) => ({
		name: 'saved',
		slot: String(index + 1).padStart(3, '0'),
		label: 'after',
	}));

	function archive(table: BackupTable, cells: Record<string, string | number>[]) {
		return backup.parse({ packages: [], entries: [{ pluginId, pluginVersion: '1.0.0', table, rows: cells }] });
	}

	const duplicate = archive(itemTable, [...rows, { name: 'SAVED', slot: 1, label: 'duplicate' }]);
	await assert.rejects(backup.preview(duplicate, scope), { code: 'BACKUP_DUPLICATE_KEY' });
	const ambiguous = archive(aliasTable, [{ name: 'SAVED' }]);
	await assert.rejects(backup.preview(ambiguous, scope), { code: 'BACKUP_ROW_KEY_INVALID' });
	await backup.restore(archive(itemTable, rows), scope);
	const result = (await backup.export(scope)).entries.find(({ table }) => table.table === itemTable.table);
	assert.deepEqual(
		result?.rows,
		rows.map((_, index) => ({ name: 'Saved', slot: index + 1, label: 'after' })),
	);
});

test('恢复入库后的通知失败与数据回滚分开处理', async (t) => {
	const root = await mkdtemp(join(tmpdir(), 'nexus-backup-notify-'));
	const app = new App({ dataDirectory: root, logLevel: 'fatal' });
	const scope = new PluginScope(() => {});
	t.after(async () => {
		await scope.close();
		await app.close();
		await rm(root, { recursive: true, force: true });
	});
	await app.initialize();
	const database = app.services.get('database');
	const backup = new BackupDataApi({ database, crypto: app.services.get('crypto') });
	const backupTable: BackupTable = { table: 'items', version: 1, keys: ['id'], fields: { id: 'plain' } };
	const owners = ['@test/notify-failure', '@test/notify-success'];
	const notified: string[] = [];
	const entries = [];
	for (const id of owners) {
		const table = sql.id(pluginTablePrefix(id) + backupTable.table);
		await database.withClient((db) => sql`create table ${table} (id text primary key)`.execute(db));
		await backup.register(id, '1.0.0', [backupTable], scope.signal);
		backup.registerHostTable(
			id,
			backupTable.table,
			{
				validate() {},

				async written() {},

				async committed() {
					if (id === owners[0]) throw new Error('fixture notification failed');
					notified.push(id);
				},
			},
			scope,
		);
		entries.push({ pluginId: id, pluginVersion: '1.0.0', table: backupTable, rows: [{ id: 'restored' }] });
	}
	const result = await backup.restore(backup.parse({ entries, packages: [] }), scope);
	assert.deepEqual(result, [owners[0]]);
	assert.deepEqual(notified, [owners[1]]);
	assert.deepEqual(await backup.export(scope), {
		entries: [...entries].sort((a, b) => a.pluginId.localeCompare(b.pluginId)),
	});
});

test('备份提交后取消仍保留新安装插件的启用意图', async (t) => {
	const root = await mkdtemp(join(tmpdir(), 'nexus-backup-enable-'));
	const app = new App({ dataDirectory: root, logLevel: 'fatal' });
	const scope = new PluginScope(() => {});
	const cancellation = new AbortController();
	t.after(async () => {
		await scope.close();
		await app.close();
		await rm(root, { recursive: true, force: true });
	});
	await app.initialize();
	const database = app.services.get('database');
	await database.migratePlugin(MarketplacePluginId, marketplaceMigrations, scope.signal);
	const marketDatabase = database.bind(MarketplacePluginId, scope);
	const storage = new MarketplaceStorage(marketDatabase);
	const [savedRepository] = await storage.listRepositories();
	assert.ok(savedRepository);
	const repository = { ...savedRepository, official: true };
	const version = '1.0.0';
	const directory = join(root, 'fixture');
	await mkdir(directory);
	await writeFile(
		join(directory, 'package.json'),
		JSON.stringify({
			name: pluginId,
			version,
			type: 'module',
			peerDependencies: { 'nexus-terminal': '^' + hostVersion },
			nexus: { kind: 'extension', entry: { backend: 'index.mjs' } },
		}),
	);
	await writeFile(join(directory, 'index.mjs'), 'export function activate() {}');
	const manifest = (await inspectPluginPackage(directory)).package;
	const source = { kind: 'repository', pluginId, version, repositoryId: repository.id } as const;
	const plan: MarketplaceBackupPlan = {
		present: [],
		unprepared: [],
		installs: [
			{
				enabled: true,
				step: {
					action: 'install',
					source,
					repository,
					package: manifest,
					distribution: { tarball: new URL('fixture.tgz', repository.url).href },
				},
			},
		],
	};
	const start = t.mock.fn(async () => new Map());
	const market = new MarketplaceApi({
		scope,
		directory: root,
		services: {
			database: marketDatabase,
			log: { report() {} },
			state: { register: () => ({ publish() {} }) },
			auth: { loginProviders: () => [] },
			backupData: {
				async clearPluginData() {},

				async registeredVersions() {
					return new Map();
				},
			},
			runtime: {
				get: () => undefined,

				getInstalled: () => undefined,

				startInstalled: start,

				async prepareInstalled() {},

				async stop() {},

				async removeInstalled() {},
			},
		},
	});
	t.mock.method(market, 'planBackup', async () => plan);
	t.mock.method(MarketplacePackages.prototype, 'prepare', async () => directory);
	await market.restoreBackup(
		[],
		[],
		plan,
		{
			validateDeclarations() {},

			async write() {
				assert.equal((await storage.get(pluginId))?.enabled, false);
				cancellation.abort();
			},
		},
		cancellation.signal,
	);
	assert.equal((await storage.get(pluginId))?.enabled, true);
	assert.equal(start.mock.callCount(), 1);
});

test('缺少插件时预览只读，确认后安装准确版本并在数据写入后激活', { timeout: 25000 }, async (t) => {
	const root = await mkdtemp(join(tmpdir(), 'nexus-backup-install-'));
	const source = new App({ dataDirectory: join(root, 'source'), logLevel: 'fatal' });
	const target = new App({ dataDirectory: join(root, 'target'), logLevel: 'fatal' });
	const owner = '@test/restore-target';
	const provider = '@test/restore-provider';
	let downloads = 0;
	let catalog: Awaited<ReturnType<typeof artifact>>[] = [];
	const bodies = new Map<string, Buffer>();
	const server = createServer((request, response) => {
		if (request.url === '/catalog.json') {
			response.setHeader('content-type', 'application/json').end(JSON.stringify(catalog));
			return;
		}
		const bytes = request.url && bodies.get(request.url);
		if (!bytes) response.writeHead(404).end();
		else {
			downloads++;
			response.end(bytes);
		}
	});
	t.after(async () => {
		await Promise.all([source.close(), target.close()]);
		server.closeAllConnections();
		await new Promise<void>((resolve) => server.close(() => resolve()));
		await rm(root, { recursive: true, force: true });
	});
	server.listen(0, '127.0.0.1');
	await once(server, 'listening');
	const address = server.address();
	assert.ok(address && typeof address !== 'string');
	const repository = 'http://127.0.0.1:' + address.port;
	const marketplace = `/api/plugins/${encodeURIComponent(MarketplacePluginId)}`;

	async function artifact(name: string, entry: string, dependsOn: Record<string, string>) {
		const folder = join(root, name);
		await mkdir(folder, { recursive: true });
		const manifest = {
			name,
			type: 'module',
			version: '1.0.0',
			peerDependencies: { 'nexus-terminal': '^' + hostVersion },
			nexus: { kind: 'extension', entry: { backend: 'index.mjs' }, dependsOn },
		};
		await Promise.all([
			writeFile(join(folder, 'package.json'), JSON.stringify(manifest)),
			writeFile(join(folder, 'index.mjs'), entry),
		]);
		const path = join(folder, 'artifact.tgz');
		await createArchive({ cwd: folder, file: path, gzip: true, prefix: 'package/' }, ['package.json', 'index.mjs']);
		const data = await readFile(path);
		const url = '/' + encodeURIComponent(name) + '.tgz';
		bodies.set(url, data);
		return {
			id: name,
			versions: [
				{
					package: manifest,
					distributions: [
						{
							tarball: repository + url,
							integrity: 'sha512-' + createHash('sha512').update(data).digest('base64'),
						},
					],
				},
			],
		};
	}

	catalog = await Promise.all([
		artifact(provider, "export function activate(ctx) { ctx.self.readiness.set({ state: 'ready' }); }", {}),
		artifact(
			owner,
			`
			export const backup = [{table:'items',version:1,keys:['id'],fields:{id:'plain',label:'plain'}}];
			export const migrations = { async getMigrations() { return { tables: { async up(db) {
				await db.schema.createTable('items').addColumn('id', 'text', c => c.primaryKey()).addColumn('label','text').execute();
				await db.schema.createTable('activation').addColumn('seen','text').execute();
			} } }; } };
			export async function activate(ctx) {
				await ctx.app.database.withClient(async (db) => {
					const row = await db.selectFrom('items').select('label').executeTakeFirst();
					await db.insertInto('activation').values({ seen: row?.label ?? 'empty' }).execute();
				});
				ctx.self.readiness.set({state:'ready'});
			}
		`,
			{ [provider]: '^1.0.0' },
		),
	]);

	async function connect(app: App) {
		await app.initialize();
		await app.startBuiltinPlugins();
		await app.startExternalPlugins();
		const origin = app.services.get('http').origin;
		const auth = await fetch(origin + '/api/auth/initialize', {
			method: 'POST',
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify({ username: 'test', password: 'fixture-owner' }),
		});
		const cookie = auth.headers.get('set-cookie')!.split(';')[0];
		await auth.body?.cancel();

		const call = (path: string, input?: object, method = input ? 'POST' : 'GET') =>
			fetch(origin + path, {
				method,
				headers: { cookie, 'content-type': 'application/json' },
				body: input && JSON.stringify(input),
			});

		return { origin, cookie, call };
	}

	const [{ call: from }, { call: to, origin: targetOrigin, cookie: targetCookie }] = await Promise.all([
		connect(source),
		connect(target),
	]);
	const input = { url: repository + '/catalog.json' };
	const registered = MarketplaceRepositorySchema.parse(
		await (await from(marketplace + '/repositories', input)).json(),
	);
	const plan = MarketplaceInstallPlanSchema.parse(
		await (
			await from(marketplace + '/manager/install-plan', {
				kind: 'repository',
				pluginId: owner,
				version: '1.0.0',
				repositoryId: registered.id,
			})
		).json(),
	);
	const installation = MarketplaceOperationSchema.parse(
		await (await from(marketplace + '/manager/install', { plan })).json(),
	);
	const deadline = AbortSignal.timeout(8_000);
	for (;;) {
		const status = MarketplaceOperationSchema.parse(
			await (await from(marketplace + '/manager/operations/' + installation.id)).json(),
		);
		if (status.finishedAt) {
			assert.equal(status.state, 'succeeded');
			break;
		}
		await wait(20, undefined, { signal: deadline });
	}
	const items = sql.id(pluginTablePrefix(owner) + 'items');
	await source.services
		.get('database')
		.withClient((db) => sql`insert into ${items} values ('item', 'restored first')`.execute(db));
	const file = BackupFileSchema.parse(await (await from(backupBase + '/export', { password })).json());

	const unavailable = await to(backupBase + '/preview', { file, password });
	assert.equal(unavailable.status, 409);
	assert.equal((await unavailable.json()).code, 'BACKUP_PLUGIN_SOURCE_UNAVAILABLE');
	assert.equal(downloads, 2);

	const targetRepo = MarketplaceRepositorySchema.parse(await (await to(marketplace + '/repositories', input)).json());
	assert.notEqual(targetRepo.id, registered.id);
	const preview = BackupPlanSchema.parse(await (await to(backupBase + '/preview', { file, password })).json());
	assert.deepEqual(
		preview.installs.map(({ pluginId }) => pluginId),
		[provider, owner],
	);
	assert.equal(downloads, 2);
	assert.equal(
		(await readPluginRuntime(targetOrigin, targetCookie)).find((row) => row.pluginId === owner),
		undefined,
	);
	const db = target.services.get('database');
	assert.equal(
		(
			await db.withClient((client) =>
				sql`select name from sqlite_schema where name = ${pluginTablePrefix(owner) + 'items'}`.execute(client),
			)
		).rows.length,
		0,
	);

	async function expectRestore(token: string, expected: 'succeeded' | 'failed') {
		const accepted = await to(backupBase + '/restore', { file, password, token });
		assert.equal(accepted.status, 202);
		const { id } = BackupStatusSchema.parse(await accepted.json());
		const restoreDeadline = AbortSignal.timeout(8_000);
		for (;;) {
			const { job } = BackupJobSchema.parse(await (await to(backupBase + '/status')).json());
			if (job?.id === id && job.state !== 'restoring') {
				assert.equal(job.state, expected, JSON.stringify(job));
				return job;
			}
			await wait(20, undefined, { signal: restoreDeadline });
		}
	}

	const original = catalog;
	catalog = original.map((item) => ({
		...item,
		versions: item.versions.map((version) => ({
			...version,
			distributions: version.distributions.map((dist) => ({ ...dist, tarball: dist.tarball + '?changed' })),
		})),
	}));
	const refreshPath = marketplace + '/repositories/' + targetRepo.id + '/refresh';
	assert.equal((await to(refreshPath, undefined, 'POST')).status, 204);
	assert.equal((await expectRestore(preview.token, 'failed')).error, 'BACKUP_RESTORE_PLAN_CHANGED');
	assert.equal(downloads, 2);
	assert.equal(
		(await readPluginRuntime(targetOrigin, targetCookie)).find((row) => row.pluginId === owner),
		undefined,
	);

	catalog = original;
	assert.equal((await to(refreshPath, undefined, 'POST')).status, 204);
	const updated = BackupPlanSchema.parse(await (await to(backupBase + '/preview', { file, password })).json());
	await expectRestore(updated.token, 'succeeded');

	assert.equal(downloads, 4);
	assert.equal(
		(await readPluginRuntime(targetOrigin, targetCookie)).find((row) => row.pluginId === owner)?.runtime,
		'running',
	);
	assert.equal(
		(await readPluginRuntime(targetOrigin, targetCookie)).find((row) => row.pluginId === provider)?.runtime,
		'running',
	);
	const activation = sql.id(pluginTablePrefix(owner) + 'activation');
	assert.deepEqual((await db.withClient((client) => sql`select seen from ${activation}`.execute(client))).rows, [
		{ seen: 'restored first' },
	]);
});
