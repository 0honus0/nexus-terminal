import { v4 as randomUUID } from 'uuid';
import { readonly, shallowReactive, shallowReadonly, shallowRef } from 'vue';
import type { DeepReadonly, Ref } from 'vue';
import { reportLog, type LogFields, type LogWriterApi } from './log-record.js';

export { LogWriter } from './log-writer.js';

export type LogMessages = Readonly<Record<string, Readonly<Record<string, string>>>>;

interface LogRetry {
	readonly signal: AbortSignal;
	run(): void | Promise<void>;
}

/** 浏览器宿主提交的本地日志事件。 */
export interface LogInput extends LogFields {
	userVisible?: boolean;
}

/** 浏览器日志历史中的记录，由本端生成 ID 和毫秒时间。 */
export interface LogRecord extends LogFields {
	/** 本体字典可解释此事件。来源名称和关联插件 ID 只用于展示与筛选。 */
	readonly useHostMessages: boolean;
	id: string;
	time: number;
}

interface LogNotice extends LogRecord {
	readonly owner?: AbortSignal;
	readonly retry?: LogRetry & { release(): void };
}

/** 仅交给本体日志管理应用；清空不生成日志，不影响输出或其他浏览器。 */
export interface LogHistoryApi {
	readonly entries: DeepReadonly<Ref<readonly LogRecord[]>>;
	readonly limit: number;

	clear(): void;
}

/** 信任已校验的调用契约；先保存脱敏快照，再尝试本端输出。 */
export class LogApi {
	readonly #writer: LogWriterApi;
	readonly #history = new LogHistory();
	#session = 0;
	readonly #notices = shallowRef<readonly Readonly<LogNotice>[]>([]);
	readonly #hostOwners = new WeakSet<AbortSignal>();
	readonly #messages = shallowReactive(new Map<AbortSignal, LogMessages>());
	readonly notices = shallowReadonly(this.#notices);

	constructor(writer: LogWriterApi) {
		this.#writer = writer;
	}

	// Compiled modules contribute translations to the host i18n instance.
	useHostMessages(owner: AbortSignal): void {
		this.#hostOwners.add(owner);
	}

	registerOwnedMessages(owner: AbortSignal, messages: LogMessages): () => void {
		this.#messages.set(owner, messages);
		return () => {
			if (this.#messages.get(owner) === messages) this.#messages.delete(owner);
		};
	}

	releaseOwner(owner: AbortSignal): void {
		this.#setNotices(this.#notices.value.filter((notice) => notice.owner !== owner));
		this.#messages.delete(owner);
	}

	reportOwned(owner: AbortSignal, event: LogInput, retry?: LogRetry): void {
		this.#report(event, owner, retry);
	}

	noticeMessage({ owner, code }: LogNotice, locale: string): string | undefined {
		const messages = owner === undefined ? undefined : this.#messages.get(owner);
		for (const language of [locale, locale.split('-')[0]!, 'en']) {
			const message = messages?.[language]?.[code];
			if (typeof message === 'string') return message;
		}
	}

	/** 仅用于本体装配，不通过 PluginLogApi 交付给插件。 */
	get history(): LogHistoryApi {
		return this.#history;
	}

	/** 注销时移除旧会话历史和通知，失效的重试不能再写回。 */
	resetSession(): void {
		this.#session++;
		this.#setNotices([]);
		this.#history.clear();
	}

	dismissNotice(id: string): void {
		this.#setNotices(this.#notices.value.filter((notice) => notice.id !== id));
	}

	async retryNotice(id: string): Promise<void> {
		const notice = this.#notices.value.find((item) => item.id === id);
		if (!notice?.retry) return;
		const { owner, retry, id: _id, time: _time, ...fields } = notice;
		const session = this.#session;
		this.dismissNotice(id);
		if (retry.signal.aborted || session !== this.#session) return;
		try {
			await retry.run();
		} catch {
			if (session === this.#session && !retry.signal.aborted)
				this.#report({ ...fields, userVisible: true }, owner, retry);
		}
	}

	/** 日志上报边界：输出失败不影响原业务，不返回 Result，不重试或递归记录。 */
	report(event: LogInput): void {
		this.#report(event);
	}

	#setNotices(next: readonly Readonly<LogNotice>[]): void {
		for (const notice of this.#notices.value) {
			if (!next.includes(notice)) notice.retry?.release();
		}
		this.#notices.value = next;
	}

	#report(event: LogInput, owner?: AbortSignal, retry?: LogRetry): void {
		reportLog(event, randomUUID, (record) => {
			// 先保存历史，输出过滤或异常时依然能在日志管理应用里查看。
			const entry = Object.freeze({
				...record,
				useHostMessages: owner === undefined || this.#hostOwners.has(owner),
			});
			this.#history.append(entry);
			// 更新历史时，同步观察者可能已经撤销来源。
			if (event.userVisible && !owner?.aborted && !retry?.signal.aborted) {
				let notice: LogNotice = owner ? { ...entry, owner } : entry;
				if (retry) {
					const { signal, run } = retry;

					const cancel = () => this.dismissNotice(record.id);

					signal.addEventListener('abort', cancel, { once: true });
					notice = {
						...notice,
						retry: {
							signal,
							run,

							release: () => signal.removeEventListener('abort', cancel),
						},
					};
				}
				this.#setNotices([...this.#notices.value.slice(-3), Object.freeze(notice)]);
			}
			const { level, ...fields } = record;
			this.#writer.write(level, fields);
		});
	}
}

/** 最近 500 条本实例会话记录；刷新清空，不持久化、不补交、不存译文。 */
class LogHistory implements LogHistoryApi {
	readonly limit = 500;

	readonly #entries = shallowRef<readonly LogRecord[]>([]);
	readonly entries: DeepReadonly<Ref<readonly LogRecord[]>> = readonly(this.#entries);

	/** 接收脱敏且冻结的本体快照；不向输出方交付内部数组。 */
	append(record: LogRecord): void {
		this.#entries.value = Object.freeze([...this.#entries.value.slice(-(this.limit - 1)), record]);
	}

	clear(): void {
		this.#entries.value = [];
	}
}
