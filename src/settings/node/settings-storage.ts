import { sql, type Kysely, type QueryExecutorProvider } from 'kysely';
import type { MigrationProvider } from 'kysely/migration';
import type { BackupDeclaration } from '../../backup/backup-types.js';
import type { PluginDatabaseApi } from '../../database/node/database-plugin-api.js';
import { CodedError } from '../../utils/error.js';
import {
	SettingsPreferencesSchema,
	SettingsSnapshotSchema,
	defaultSettings,
	type SettingsPreferences,
	type SettingsSnapshot,
} from '../settings-types.js';

export const settingsTable = 'preferences';

const owner = 'owner';

export const backup = [
	{ table: settingsTable, version: 1, keys: ['id'], fields: { id: 'plain', value: 'plain' } },
] satisfies BackupDeclaration;

type Tables = { [settingsTable]: { id: string; revision: number; value: string } };

export const migrations: MigrationProvider = {
	async getMigrations() {
		return {
			'001_preferences': {
				async up(db) {
					await db.schema
						.createTable(settingsTable)
						.addColumn('id', 'text', (column) => column.primaryKey())
						.addColumn('revision', 'integer', (column) => column.notNull())
						.addColumn('value', 'text', (column) => column.notNull())
						.execute();
					await db
						.$extendTables<Tables>()
						.insertInto(settingsTable)
						.values({ id: owner, revision: 0, value: JSON.stringify(defaultSettings) })
						.execute();
				},
			},
		};
	},
};

export class SettingsStorage {
	readonly #database: PluginDatabaseApi;

	constructor(database: PluginDatabaseApi) {
		this.#database = database;
	}

	read(): Promise<SettingsSnapshot> {
		return this.#database.withClient((client) => this.#read(client.$extendTables<Tables>()));
	}

	update(input: Partial<SettingsPreferences>, signal: AbortSignal, onlyInitial = false): Promise<SettingsSnapshot> {
		signal.throwIfAborted();
		const patch = Object.entries(input);
		return this.#database.withClient(async (client) => {
			const db = client.$extendTables<Tables>();
			for (;;) {
				signal.throwIfAborted();
				const stored = await this.#read(db);
				signal.throwIfAborted();
				if (!patch.length) return stored;
				if (
					stored.revision !== 0 &&
					(onlyInitial ||
						patch.every(([key, value]) => stored.preferences[key as keyof SettingsPreferences] === value))
				)
					return stored;

				const revision = stored.revision + 1;
				const preferences = { ...stored.preferences, ...input };
				// 备份恢复使用另一条连接。修订号已变化时重新读取并合并偏好。
				const updated = await db
					.updateTable(settingsTable)
					.set({ revision, value: JSON.stringify(preferences) })
					.where('id', '=', owner)
					.where('revision', '=', stored.revision)
					.executeTakeFirst();
				if (updated.numUpdatedRows === 1n) return { revision, preferences };
			}
		});
	}

	validateBackupRows(rows: readonly Record<string, unknown>[]): void {
		const row = rows[0];
		if (rows.length !== 1 || row?.id !== owner || typeof row.value !== 'string')
			throw new CodedError('BACKUP_SETTINGS_INVALID');
		SettingsPreferencesSchema.parse(JSON.parse(row.value));
	}

	/** 使用恢复事务提供的连接，确保修订号随设置数据一起提交。 */
	async incrementBackupRevision(db: QueryExecutorProvider, name: string): Promise<void> {
		await sql`update ${sql.id(name)} set revision = revision + 1 where id = ${owner}`.execute(db);
	}

	async #read(db: Kysely<Tables>): Promise<SettingsSnapshot> {
		const row = await db
			.selectFrom(settingsTable)
			.select(['revision', 'value'])
			.where('id', '=', owner)
			.executeTakeFirstOrThrow();
		return SettingsSnapshotSchema.parse({ revision: row.revision, preferences: JSON.parse(row.value) });
	}
}
