import assert from 'node:assert/strict';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { test, type TestContext } from 'node:test';
import { sql, type Kysely } from 'kysely';
import { App } from '../../../src/app/node/app.js';
import { DatabaseApi, pluginTablePrefix } from '../../../src/database/node/database-api.js';

type ItemsSchema = { items: { id: number; value: string } };

function gate() {
	let resolve!: () => void;
	const promise = new Promise<void>((done) => {
		resolve = done;
	});
	return { promise, resolve };
}

async function withDirectory(t: TestContext): Promise<string> {
	const directory = await mkdtemp(join(tmpdir(), 'nexus-database-'));
	t.after(() => rm(directory, { recursive: true, force: true }));
	return directory;
}

async function createItems(db: Kysely<unknown>): Promise<void> {
	await db.schema
		.createTable('items')
		.addColumn('id', 'integer', (column) => column.primaryKey())
		.addColumn('value', 'text', (column) => column.notNull())
		.execute();
}

test('App 初始化后提供数据库，关闭并重新启动后保留数据', async (t) => {
	const directory = await withDirectory(t);
	const options = { dataDirectory: directory, logLevel: 'fatal' } as const;
	const first = new App(options);
	try {
		assert.throws(() => first.services.get('database'), { code: 'SERVICE_NOT_READY' });
		await first.initialize();
		await first.services.get('database').withClient(async (db) => {
			await createItems(db);
			await db.$extendTables<ItemsSchema>().insertInto('items').values({ id: 1, value: 'saved' }).execute();
		});
	} finally {
		await first.close();
	}

	const second = new App(options);
	try {
		await second.initialize();
		const items = await second.services
			.get('database')
			.withClient((db) => db.$extendTables<ItemsSchema>().selectFrom('items').selectAll().execute());
		assert.deepEqual(items, [{ id: 1, value: 'saved' }]);
	} finally {
		await second.close();
	}
});

test('迁移失败会回滚并释放资源，随后可重新打开数据库', async (t) => {
	const directory = await withDirectory(t);
	const signal = new AbortController().signal;
	const failure = new Error('migration failed');
	const database = new DatabaseApi({ directory });
	try {
		await database.initialize(signal);
		await assert.rejects(
			database.migrateHost(
				'items',
				{
					async getMigrations() {
						return {
							'001_items': {
								async up(db) {
									await createItems(db);
									throw failure;
								},
							},
						};
					},
				},
				signal,
			),
			(cause) => cause === failure,
		);
		const tables = await database.withClient((db) => db.introspection.getTables());
		assert.equal(
			tables.some(({ name }) => name === 'items'),
			false,
		);
	} finally {
		await database.close();
	}

	const reopened = new DatabaseApi({ directory });
	try {
		await reopened.initialize(signal);
		await reopened.migrateHost(
			'items',
			{
				async getMigrations() {
					return { '001_items': { up: createItems } };
				},
			},
			signal,
		);
		const tables = await reopened.withClient((db) => db.introspection.getTables());
		assert.ok(tables.some(({ name }) => name === 'items'));
	} finally {
		await reopened.close();
	}
});

test('迁移取消后，关闭等待在途迁移完成并拒绝新查询', async (t) => {
	const directory = await withDirectory(t);
	const controller = new AbortController();
	const entered = gate();
	const resume = gate();
	const database = new DatabaseApi({ directory });
	try {
		await database.initialize(controller.signal);
		const migration = database.migrateHost(
			'items',
			{
				async getMigrations() {
					return {
						'001_items': {
							async up(db) {
								entered.resolve();
								await resume.promise;
								await createItems(db);
							},
						},
					};
				},
			},
			controller.signal,
		);
		await Promise.race([entered.promise, migration]);
		controller.abort(new Error('startup cancelled'));
		const cancelled = assert.rejects(migration, (cause) => cause === controller.signal.reason);
		const closed = database.close();
		await assert.rejects(
			database.withClient(() => undefined),
			{ code: 'DATABASE_CLOSED' },
		);
		resume.resolve();
		await Promise.all([cancelled, closed]);
	} finally {
		resume.resolve();
		await database.close();
	}
});

test('宿主模块各自读取自己的迁移历史，相同迁移编号可以并存', async (t) => {
	const database = new DatabaseApi({ directory: await withDirectory(t) });
	const signal = new AbortController().signal;
	try {
		await database.initialize(signal);
		for (const namespace of ['items', 'settings', 'items']) {
			await database.migrateHost(
				namespace,
				{
					async getMigrations() {
						return {
							'001_initial': {
								async up(db) {
									await db.schema.createTable(namespace).addColumn('id', 'text').execute();
								},
							},
						};
					},
				},
				signal,
			);
		}
		const tables = await database.withClient((db) => db.introspection.getTables());
		assert.ok(tables.some(({ name }) => name === 'items'));
		assert.ok(tables.some(({ name }) => name === 'settings'));
	} finally {
		await database.close();
	}
});

test('插件迁移在读取迁移历史前获取同一数据库的写锁', async (t) => {
	const directory = await withDirectory(t);
	const database = new DatabaseApi({ directory });
	const signal = new AbortController().signal;
	const owner = '@nexus-terminal/database-migration-test';
	const entered = gate();
	const resume = gate();
	try {
		await database.initialize(signal);
		await database.withClient(createItems);
		const migration = database.migratePlugin(
			owner,
			{
				async getMigrations() {
					return {
						'001_items': {
							async up(db) {
								entered.resolve();
								await resume.promise;
								await createItems(db);
							},
						},
					};
				},
			},
			signal,
		);
		await Promise.race([entered.promise, migration]);

		// 用独立连接模拟认证写入，关闭 busy 等待以直接观察迁移是否持有写锁。
		using writer = new DatabaseSync(join(directory, 'nexus.sqlite'), { timeout: 0 });
		const insert = "insert into items (id, value) values (1, 'owner')";
		assert.throws(() => writer.exec(insert), { code: 'ERR_SQLITE_ERROR', errcode: 5 });

		resume.resolve();
		await migration;
		writer.exec(insert);
		assert.ok(
			writer.prepare('select name from sqlite_schema where name = ?').get(`${pluginTablePrefix(owner)}items`),
		);
	} finally {
		resume.resolve();
		await database.close();
	}
});

test('Worker 保留普通查询、流式读取、SQL 返回行和完整的写入行号', async (t) => {
	const database = new DatabaseApi({ directory: await withDirectory(t) });
	try {
		await database.initialize(new AbortController().signal);
		await database.withClient(async (db) => {
			await createItems(db);
			const items = db.$extendTables<ItemsSchema>();
			await items
				.insertInto('items')
				.values([
					{ id: 1, value: 'first' },
					{ id: 2, value: 'second' },
				])
				.execute();
			const values = items.selectFrom('items').select('value').where('id', '<=', 2).orderBy('id');
			assert.deepEqual(await values.execute(), [{ value: 'first' }, { value: 'second' }]);

			for await (const row of values.stream(1)) {
				assert.deepEqual(row, { value: 'first' });
				break;
			}
			const changed = await sql<{
				value: string;
			}>`UPDATE items SET value = ${'updated'} WHERE id = ${1} RETURNING value`.execute(db);
			assert.deepEqual(changed.rows, [{ value: 'updated' }]);
			const raw = await sql<{
				value: string;
			}>`WITH selected AS (SELECT value FROM items WHERE id = ${1}) SELECT value FROM selected`.execute(db);
			assert.deepEqual(raw.rows, [{ value: 'updated' }]);
			assert.deepEqual(await values.execute(), [{ value: 'updated' }, { value: 'second' }]);

			const id = BigInt(Number.MAX_SAFE_INTEGER) + 2n;
			const written = await sql`insert into items (id, value) values (${id}, ${'large rowid'})`.execute(db);
			assert.deepEqual(written, { rows: [], numAffectedRows: 1n, insertId: id });
			assert.deepEqual(await values.execute(), [{ value: 'updated' }, { value: 'second' }]);
		});
	} finally {
		await database.close();
	}
});

test('关闭时拒绝新查询并等待已受理事务完成', async (t) => {
	const directory = await withDirectory(t);
	const database = new DatabaseApi({ directory });
	const entered = gate();
	const resume = gate();
	try {
		await database.initialize(new AbortController().signal);
		await database.withClient(createItems);
		const writing = database.withClient((db) =>
			db
				.$extendTables<ItemsSchema>()
				.transaction()
				.execute(async (transaction) => {
					entered.resolve();
					await resume.promise;
					return transaction
						.insertInto('items')
						.values({ id: 1, value: 'committed' })
						.returning('value')
						.executeTakeFirstOrThrow();
				}),
		);
		await Promise.race([entered.promise, writing]);
		const closed = database.close();
		await assert.rejects(
			database.withClient(() => undefined),
			{ code: 'DATABASE_CLOSED' },
		);
		resume.resolve();
		assert.deepEqual(await writing, { value: 'committed' });
		await closed;
	} finally {
		resume.resolve();
		await database.close();
	}
});
