import { z } from 'zod';
import { HttpProblemSchema } from '../../platform/http/http-problem-http-types.js';
import { backupDataLimit, BackupPluginId } from './backup-types.js';

export const backupBase = `/api/plugins/${encodeURIComponent(BackupPluginId)}`;

const backupPasswordLimit = 1024;

// gzip 可能略微膨胀。为压缩和密文头留出空间，再计算 Base64 编码的大小。
export const backupPayloadLimit = 4 * Math.ceil((backupDataLimit + 64 * 1024) / 3);

export const backupFileLimit = backupPayloadLimit + 1024;

// 请求还包含 JSON 转义后的密码和恢复令牌。
export const backupRequestLimit = backupFileLimit + 6 * backupPasswordLimit + 128;

export const BackupPasswordSchema = z.strictObject({ password: z.string().min(1).max(backupPasswordLimit) });

export const BackupFileSchema = z.strictObject({
	format: z.literal(1),
	payload: z
		.string()
		.min(1)
		.max(backupPayloadLimit)
		.regex(/^[A-Za-z0-9+/]+={0,2}$/u),
});

export const BackupImportSchema = BackupPasswordSchema.extend({ file: BackupFileSchema });

export const BackupPreviewSchema = z.strictObject({
	tables: z.array(z.strictObject({ pluginId: z.string(), table: z.string(), rows: z.int().nonnegative() })),
});

export const BackupRequirementSchema = z.strictObject({
	pluginId: z.string().min(1),
	required: z.string().min(1),
	installed: z.string().min(1).optional(),
});

export const BackupTargetProblemSchema = HttpProblemSchema.extend({
	status: z.literal(409),
	code: z.enum(['BACKUP_PLUGIN_VERSION_CONFLICT', 'BACKUP_PLUGIN_DEPENDENCY_UNAVAILABLE']),
	details: z.array(BackupRequirementSchema).min(1),
});

export const BackupRestoreIssueSchema = z.enum([
	'BACKUP_PLUGIN_VERSION_CONFLICT',
	'BACKUP_PLUGIN_SOURCE_UNAVAILABLE',
	'BACKUP_PLUGIN_ARTIFACT_UNAVAILABLE',
	'BACKUP_PLUGIN_DEPENDENCY_UNAVAILABLE',
	'BACKUP_RESTORE_PLAN_CHANGED',
	'BACKUP_TARGET_MISMATCH',
	'BACKUP_RESTORE_TRIGGER_UNSAFE',
	'BACKUP_RESTORE_RELATIONSHIP_UNSAFE',
]);

export const BackupStatusSchema = z.strictObject({
	id: z.uuid(),
	state: z.enum(['restoring', 'succeeded', 'failed']),
	error: BackupRestoreIssueSchema.optional(),
});

export type BackupPreview = z.infer<typeof BackupPreviewSchema>;

export const BackupPlanSchema = BackupPreviewSchema.extend({ token: z.uuid(), jobId: z.uuid() });

export const BackupRestoreSchema = BackupImportSchema.extend({ token: z.uuid() });

export const BackupJobSchema = z.strictObject({ job: BackupStatusSchema.nullable() });

export const BackupStatusTopic = { pluginId: BackupPluginId, name: 'backup.status' } as const;
