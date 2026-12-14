import { z } from 'zod';

export const LogLevelSchema = z.enum(['trace', 'debug', 'info', 'warn', 'error', 'fatal']);

export type LogLevel = z.infer<typeof LogLevelSchema>;

/** 只接收有限的平面参数，不接收 Error、请求、配置或任意嵌套对象。 */
export const LogParamsSchema = z
	.record(z.string().min(1).max(80), z.union([z.string().max(2048), z.number().finite(), z.boolean()]))
	.refine((params) => Object.keys(params).length <= 32);

export type LogParams = z.infer<typeof LogParamsSchema>;
