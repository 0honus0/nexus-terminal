import type { z } from 'zod';
import { CodedError } from '../../platform/errors/error-api.js';
import type { BackupTargetProblemSchema } from './backup-http-types.js';

export const backupDataLimit = 16 * 1024 * 1024;

export const BackupPluginId = '@nexus-terminal/backup';

export class BackupTargetError extends CodedError {
	constructor(readonly problem: z.infer<typeof BackupTargetProblemSchema>) {
		super(problem.code);
	}
}
