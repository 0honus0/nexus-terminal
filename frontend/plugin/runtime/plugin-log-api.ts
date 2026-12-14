import { z } from 'zod';
import { LogLevelSchema, LogParamsSchema } from '../../platform/log/log-types.js';
import type { LogApi, LogMessages } from '../../platform/log/log-api.js';

/** 插件只描述事件；来源、插件身份、记录 ID 和时间由宿主生成。 */
export const PluginLogInputSchema = z.strictObject({
	level: LogLevelSchema,
	code: z
		.string()
		.min(1)
		.max(160)
		.regex(/^[a-zA-Z0-9_.:-]+$/),
	params: LogParamsSchema.optional(),
	correlationId: z.string().min(1).max(160).optional(),
});

export type PluginLogInput = z.infer<typeof PluginLogInputSchema>;

/** ctx.app.log 仅提供本端记录，不提供通知、订阅、传输或历史读取。
 * 无效事件或卸载后的调用直接忽略，日志故障不影响插件业务，不返回失败结果。
 */
export interface PluginLogApi {
	report(event: PluginLogInput): void;
}

const LogRetrySchema = z.strictObject({
	signal: z.instanceof(AbortSignal),
	run: z.custom<() => void | Promise<void>>((value) => typeof value === 'function'),
});

export const PluginBrowserLogInputSchema = PluginLogInputSchema.extend({
	userVisible: z.boolean().optional(),
	/** 仅用于可见的读取失败提示。失败时抛出异常，宿主会重新给出重试入口。 */
	retry: LogRetrySchema.optional(),
});

export type PluginBrowserLogInput = z.infer<typeof PluginBrowserLogInputSchema>;

const PluginLogMessagesSchema = z.record(
	z.string().min(1),
	z.record(PluginLogInputSchema.shape.code, z.string().min(1)),
);

export type PluginLogMessages = LogMessages;

export interface PluginBrowserLogApi extends PluginLogApi {
	report(event: PluginBrowserLogInput): void;

	/** 按语言和提示码登记资源，随当前插件实例释放。 */
	registerMessages(messages: PluginLogMessages): () => void;
}

export type PluginLogSink = Pick<LogApi, 'reportOwned' | 'registerOwnedMessages' | 'releaseOwner'>;

/** 插件日志由运行实例持有；卸载只释放该实例的通知和文案。 */
export class PluginBrowserLog implements PluginBrowserLogApi {
	readonly #log: PluginLogSink;
	readonly #pluginId: string;
	readonly #signal: AbortSignal;

	constructor(log: PluginLogSink, pluginId: string, signal: AbortSignal) {
		this.#log = log;
		this.#pluginId = pluginId;
		signal.throwIfAborted();
		this.#signal = signal;
		signal.addEventListener('abort', () => log.releaseOwner(signal), { once: true });
		Object.freeze(this);
	}

	readonly report = (event: PluginBrowserLogInput): void => {
		if (this.#signal.aborted) return;
		let input: PluginBrowserLogInput;
		try {
			const parsed = PluginBrowserLogInputSchema.safeParse(event);
			if (!parsed.success || this.#signal.aborted) return;
			input = parsed.data;
		} catch {
			// 插件属性的 getter 可能抛出异常。日志故障不能打断业务。
			return;
		}
		const { retry, ...fields } = input;
		this.#log.reportOwned(
			this.#signal,
			{ ...fields, source: this.#pluginId, pluginId: this.#pluginId },
			retry && { run: retry.run, signal: AbortSignal.any([this.#signal, retry.signal]) },
		);
	};

	readonly registerMessages = (messages: PluginLogMessages): (() => void) => {
		this.#signal.throwIfAborted();
		const parsed = PluginLogMessagesSchema.parse(messages);
		this.#signal.throwIfAborted();
		return this.#log.registerOwnedMessages(this.#signal, parsed);
	};
}
