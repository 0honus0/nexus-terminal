import assert from 'node:assert/strict';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { sql } from 'kysely';
import { App } from '../../../src/app/node/app.js';
import { DatabaseApi, pluginTablePrefix } from '../../../src/database/node/database-api.js';
import { PluginScope } from '../../../src/plugin/plugin-api.js';
import { migrations, settingsTable, SettingsStorage } from '../../../src/settings/node/settings-storage.js';
import { settingsBase, SettingsSnapshotSchema } from '../../../src/settings/settings-http-types.js';
import { defaultSettings, SettingsPluginId } from '../../../src/settings/settings-types.js';

test('并发偏好修改合并不同字段，重复保存和迟到的语言初始化保持同一修订', async (t) => {
	const directory = await mkdtemp(join(tmpdir(), 'nexus-settings-'));
	const resources = new AsyncDisposableStack();
	resources.defer(() => rm(directory, { recursive: true, force: true }));
	const app = new App({ dataDirectory: directory, logLevel: 'fatal' });
	resources.defer(() => app.close());
	t.after(() => resources.disposeAsync());
	await app.initialize();
	await app.startBuiltinPlugins();
	const { origin } = app.services.get('http');
	const login = await fetch(origin + '/api/auth/initialize', {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ username: 'fixture', password: 'fixture-password' }),
	});
	assert.equal(login.status, 201);
	const cookie = login.headers.get('set-cookie')?.split(';', 1)[0];
	assert.ok(cookie);
	await login.body?.cancel();

	async function settings(method: string, payload?: object) {
		const response = await fetch(origin + settingsBase, {
			method,
			headers: { 'content-type': 'application/json', cookie: cookie! },
			body: payload && JSON.stringify(payload),
		});
		assert.equal(response.status, 200);
		return SettingsSnapshotSchema.parse(await response.json());
	}

	const first = await settings('POST', { locale: 'zh' });
	assert.equal(first.revision, 1);
	const saves = await Promise.all([
		settings('PATCH', { theme: 'dark' }),
		settings('PATCH', { motionEffects: false }),
	]);
	assert.deepEqual(saves.map(({ revision }) => revision).sort(), [2, 3]);
	const saved = await settings('GET');
	assert.deepEqual(saved, {
		revision: 3,
		preferences: { ...first.preferences, theme: 'dark', motionEffects: false },
	});
	assert.deepEqual(await settings('POST', { locale: 'en' }), saved);
	assert.deepEqual(await settings('PATCH', { theme: 'dark' }), saved);
});

test('备份恢复在偏好读取与保存之间提交时合并恢复后的字段', { timeout: 10000 }, async (t) => {
	const directory = await mkdtemp(join(tmpdir(), 'nexus-settings-restore-'));
	const resources = new AsyncDisposableStack();
	resources.defer(() => rm(directory, { recursive: true, force: true }));
	const database = new DatabaseApi({ directory });
	resources.defer(() => database.close());
	const scope = new PluginScope(() => {});
	resources.defer(() => scope.close());
	const read = Promise.withResolvers<void>();
	const resume = Promise.withResolvers<void>();
	resources.defer(resume.resolve);
	t.after(() => resources.disposeAsync());

	await database.initialize(t.signal);
	await database.migratePlugin(SettingsPluginId, migrations, t.signal);
	const connection = database.bind(SettingsPluginId, scope);
	const storage = new SettingsStorage({
		withClient: (operation) =>
			connection.withClient((db) =>
				operation(
					db.withPlugin({
						transformQuery: ({ node }) => node,

						async transformResult({ result }) {
							if (result.rows[0]?.revision === 0) {
								read.resolve();
								await resume.promise;
							}
							return result;
						},
					}),
				),
			),
	});
	const patch = { motionEffects: false, windowThemeColor: null };
	const updating = storage.update(patch, t.signal);
	const restored = { ...defaultSettings, theme: 'dark', windowThemeColor: '#123456' };
	try {
		await Promise.race([read.promise, updating.then(() => assert.fail('偏好保存提前完成'))]);
		const table = pluginTablePrefix(SettingsPluginId) + settingsTable;
		await database.withClient((db) =>
			db.transaction().execute(async (tx) => {
				await sql`update ${sql.id(table)} set value = ${JSON.stringify(restored)} where id = ${'owner'}`.execute(
					tx,
				);
				await storage.incrementBackupRevision(tx, table);
			}),
		);
	} finally {
		resume.resolve();
	}
	const expected = { revision: 2, preferences: { ...restored, ...patch } };
	assert.deepEqual(await updating, expected);
	assert.deepEqual(await storage.read(), expected);
});
