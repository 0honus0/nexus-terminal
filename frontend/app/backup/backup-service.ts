import { HttpProblemSchema, type PluginHttpClientApi } from '../../plugin/services/plugin-http-client-api.js';
import { CodedError } from '../../infra/errors/error-api.js';
import {
	BackupFileSchema,
	BackupJobSchema,
	BackupPlanSchema,
	BackupStatusSchema,
	BackupTargetProblemSchema,
} from './backup-http-types.js';
import type { z } from 'zod';

export class BackupTargetError extends CodedError {
	constructor(readonly problem: z.infer<typeof BackupTargetProblemSchema>) {
		super(problem.code);
	}
}

type BackupFile = z.infer<typeof BackupFileSchema>;

export class BackupApi {
	constructor(private readonly http: PluginHttpClientApi) {}

	async exportFile(password: string, signal: AbortSignal) {
		return BackupFileSchema.parse(await this.#request('/export', signal, { password }));
	}

	async preview(file: BackupFile, password: string, signal: AbortSignal) {
		return BackupPlanSchema.parse(await this.#request('/preview', signal, { file, password }));
	}

	async restore(file: BackupFile, password: string, token: string, signal: AbortSignal) {
		return BackupStatusSchema.parse(await this.#request('/restore', signal, { file, password, token }));
	}

	async status(signal: AbortSignal) {
		return this.http.json('/status', BackupJobSchema, { signal });
	}

	async #request(path: string, signal: AbortSignal, body: object): Promise<unknown> {
		const response = await this.http.request(path, {
			signal,

			method: 'POST',
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify(body),
		});
		const result: unknown = await response.json();
		if (!response.ok) {
			if (response.status === 409) {
				const target = BackupTargetProblemSchema.safeParse(result);
				if (target.success) throw new BackupTargetError(target.data);
			}
			const problem = HttpProblemSchema.safeParse(result);
			throw new CodedError(problem.success ? problem.data.code : 'BACKUP_REQUEST_FAILED');
		}
		signal.throwIfAborted();
		return result;
	}
}
