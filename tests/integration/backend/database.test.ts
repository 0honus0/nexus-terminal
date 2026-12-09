import assert from 'node:assert/strict';
import { mkdir, mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { test, type TestContext } from 'node:test';
import { sql, type Kysely } from 'kysely';
import { GenericSqliteWorkerConnection } from 'kysely-generic-sqlite/worker';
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

test('SQLite 打开失败后可在同一实例重试，并发初始化共享一次尝试', async (t) => {
	const directory = join(await withDirectory(t), 'data');
	const database = new DatabaseApi({ directory });
	try {
		await assert.rejects(database.initialize(t.signal), /unable to open database file/u);
		await mkdir(directory);
		const retry = database.initialize(t.signal);
		assert.equal(database.initialize(t.signal), retry);
		await retry;
		await database.withClient(async (db) => {
			await createItems(db);
			const items = db.$extendTables<ItemsSchema>();
			await items.insertInto('items').values({ id: 1, value: 'recovered' }).execute();
			assert.deepEqual(await items.selectFrom('items').selectAll().execute(), [{ id: 1, value: 'recovered' }]);
		});
	} finally {
		await database.close();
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

test('正在回滚的事务不会留下部分写入，关闭后重开可继续提交', async (t) => {
	const directory = await withDirectory(t);
	const database = new DatabaseApi({ directory });
	const signal = new AbortController().signal;
	const entered = gate();
	const resume = gate();
	const failure = new Error('discard transaction');
	try {
		await database.initialize(signal);
		await database.withClient(createItems);
		const writing = database.withClient((db) =>
			db
				.$extendTables<ItemsSchema>()
				.transaction()
				.execute(async (tx) => {
					await tx.insertInto('items').values({ id: 1, value: 'uncommitted' }).execute();
					entered.resolve();
					await resume.promise;
					throw failure;
				}),
		);
		const rejected = assert.rejects(writing, (cause) => cause === failure);
		await Promise.race([entered.promise, writing]);
		const closing = database.close();
		resume.resolve();
		await Promise.all([closing, rejected]);
	} finally {
		resume.resolve();
		await database.close();
	}

	const reopened = new DatabaseApi({ directory });
	try {
		await reopened.initialize(signal);
		await reopened.withClient(async (client) => {
			const db = client.$extendTables<ItemsSchema>();
			assert.deepEqual(await db.selectFrom('items').selectAll().execute(), []);
			await db.insertInto('items').values({ id: 1, value: 'committed' }).execute();
			assert.deepEqual(await db.selectFrom('items').selectAll().execute(), [{ id: 1, value: 'committed' }]);
		});
	} finally {
		await reopened.close();
	}
});

test('清理插件数据时，取消会回滚所有表及关联登记，随后可以重试', async (t) => {
	const directory = await withDirectory(t);
	const database = new DatabaseApi({ directory });
	t.after(() => database.close());
	await database.initialize(t.signal);
	const owner = '@test/clear';
	const items = sql.id(pluginTablePrefix(owner) + 'items');
	const related = sql.id(pluginTablePrefix(owner) + 'related');
	await database.withClient(async (db) => {
		await sql`create table ${items} (id integer primary key)`.execute(db);
		await sql`create table ${related} (item integer references ${items}(id) on delete restrict)`.execute(db);
		await sql`insert into ${items} values (1)`.execute(db);
		await sql`insert into ${related} values (1)`.execute(db);
		await sql`create table cleanup_status (status text)`.execute(db);
		await sql`insert into cleanup_status values ('installed')`.execute(db);
	});
	const stop = new AbortController();
	const reason = new Error('cleanup cancelled');

	async function clearRegistration(db: Kysely<unknown>): Promise<void> {
		await sql`update cleanup_status set status = 'removed'`.execute(db);
	}

	await assert.rejects(
		database.clearPluginData(owner, stop.signal, async (db) => {
			await clearRegistration(db);
			stop.abort(reason);
		}),
		(error) => error === reason,
	);
	await database.withClient(async (db) => {
		assert.deepEqual((await sql`select * from ${items}`.execute(db)).rows, [{ id: 1 }]);
		assert.deepEqual((await sql`select * from ${related}`.execute(db)).rows, [{ item: 1 }]);
		assert.deepEqual((await sql`select status from cleanup_status`.execute(db)).rows, [{ status: 'installed' }]);
	});
	await database.clearPluginData(owner, t.signal, clearRegistration);
	await database.withClient(async (db) => {
		assert.equal(
			(await db.introspection.getTables()).some(({ name }) => name.startsWith(pluginTablePrefix(owner))),
			false,
		);
		assert.deepEqual((await sql`select status from cleanup_status`.execute(db)).rows, [{ status: 'removed' }]);
	});
});

test('清理插件数据时协调其他插件写入，重复清理仍可完成', async (t) => {
	const directory = await withDirectory(t);
	const database = new DatabaseApi({ directory });
	try {
		await database.initialize(t.signal);
		const owner = '@test/clear-concurrent';
		const owned = pluginTablePrefix(owner) + 'items';
		await database.withClient(async (db) => {
			await createItems(db);
			await sql`create table ${sql.id(owned)} (id integer primary key)`.execute(db);
		});
		using other = new DatabaseSync(join(directory, 'nexus.sqlite'), { timeout: 0 });
		const insert = other.prepare('insert into items (id, value) values (?, ?)');
		const executeQuery = GenericSqliteWorkerConnection.prototype.executeQuery;
		let coordinated = false;
		const mock = t.mock.method(
			GenericSqliteWorkerConnection.prototype,
			'executeQuery',
			async function (
				this: GenericSqliteWorkerConnection,
				...args: Parameters<GenericSqliteWorkerConnection['executeQuery']>
			) {
				const result = await executeQuery.apply(this, args);
				if (args[0].sql.includes("where type in ('view', 'table')")) {
					try {
						insert.run(1, 'concurrent');
					} catch (cause) {
						assert.ok(cause instanceof Error && 'errcode' in cause);
						assert.equal(cause.errcode, 5);
						coordinated = true;
					}
				}
				return result;
			},
		);
		await database.clearPluginData(owner, t.signal, async () => {});
		mock.mock.restore();
		assert.equal(coordinated, true);
		assert.equal(insert.run(1, 'concurrent').changes, 1);
		await database.clearPluginData(owner, t.signal, async () => {});
		assert.equal(other.prepare('select name from sqlite_schema where name = ?').get(owned), undefined);
		assert.equal(other.prepare('select value from items where id = 1').get()?.value, 'concurrent');
	} finally {
		await database.close();
	}
});
