import { useWebSocket } from '@vueuse/core';
import jsonPatch from 'fast-json-patch';
import type { z } from 'zod';
import type { LogApi } from '../log/log-api.js';
import { CodedError } from '../errors/error-api.js';
import {
	StateMessageSchema,
	StateTopicSchema,
	stateTopicKey,
	stateWebSocketPath,
	type StateCommand,
	type StateMessage,
	type StateTopic,
	type StateValue,
} from './state-ws-types.js';

export type StateUnconfirmed = 'disconnected' | 'unavailable' | 'resync';

interface StateObserver<Value> {
	updated(value: Value): void;
	unconfirmed(reason: StateUnconfirmed): void;
}

interface Cursor {
	readonly instanceId: string;
	readonly revision: number;
	readonly state: StateValue;
}

interface Subscription extends StateObserver<StateValue> {
	readonly topic: StateTopic;
	cursor?: Cursor;
	resyncing?: boolean;
	retry?: ReturnType<typeof setTimeout>;
}

interface StateOptions {
	readonly log: Pick<LogApi, 'report'>;
	readonly onSessionExpired: () => void;
}

/** 同一会话复用一条连接。每个主题独立校验快照、版本与 RFC 6902 补丁。 */
export class StateClient {
	readonly #subscriptions = new Map<string, Subscription>();
	readonly #transport;
	readonly #log: StateOptions['log'];
	#closed = false;

	constructor({ log, onSessionExpired }: StateOptions) {
		this.#log = log;
		const address = new URL(`/api${stateWebSocketPath}`, location.origin);
		address.protocol = address.protocol === 'https:' ? 'wss:' : 'ws:';
		this.#transport = useWebSocket(address.href, {
			immediate: false,
			autoConnect: false,
			autoClose: false,
			autoReconnect: { delay: (attempt) => Math.min(1000 * 2 ** Math.min(attempt - 1, 5), 30000) },

			onConnected: () => {
				for (const { topic } of this.#subscriptions.values()) this.#send('subscribe', topic);
			},

			onDisconnected: (socket, event) => {
				// A close from an earlier connection must not invalidate the replacement session.
				if (this.#closed || this.#transport.ws.value !== socket) return;
				if (event.code === 4001) {
					this.close();
					onSessionExpired();
					return;
				}
				for (const subscription of [...this.#subscriptions.values()]) {
					if (this.#registered(subscription)) this.#invalidate(subscription, 'disconnected');
				}
			},

			onError: (socket) => {
				if (this.#transport.ws.value === socket) this.#report('STATE_CONNECTION_FAILED');
			},

			onMessage: (_socket, event) => this.#message(event.data),
		});
	}

	subscribe<Schema extends z.ZodType>(
		topic: StateTopic,
		schema: Schema,
		observer: StateObserver<z.output<Schema>>,
	): () => void {
		if (this.#closed) throw new CodedError('STATE_CLIENT_CLOSED');
		const parsed = StateTopicSchema.parse(topic);
		const key = stateTopicKey(parsed);
		if (this.#subscriptions.has(key)) throw new CodedError('STATE_TOPIC_DUPLICATE');
		const subscription: Subscription = {
			topic: parsed,

			updated: (value) => {
				const parsed = schema.parse(value);
				this.#notify(() => observer.updated(parsed));
			},

			unconfirmed: (reason) => observer.unconfirmed(reason),
		};
		this.#subscriptions.set(key, subscription);
		try {
			this.#send('subscribe', parsed);
		} catch (cause) {
			this.#subscriptions.delete(key);
			throw cause;
		}
		return () => {
			if (this.#subscriptions.get(key) !== subscription) return;
			clearTimeout(subscription.retry);
			this.#subscriptions.delete(key);
			this.#send('unsubscribe', parsed);
		};
	}

	open(): void {
		if (this.#closed) throw new CodedError('STATE_CLIENT_CLOSED');
		if (this.#transport.status.value === 'CLOSED') this.#transport.open();
	}

	close(): void {
		if (this.#closed) return;
		this.#closed = true;
		for (const { retry } of this.#subscriptions.values()) clearTimeout(retry);
		this.#subscriptions.clear();
		this.#transport.close();
	}

	#message(data: unknown): void {
		if (this.#closed) return;
		let frame: StateMessage;
		try {
			frame = StateMessageSchema.parse(typeof data === 'string' ? JSON.parse(data) : undefined);
		} catch {
			this.#report('STATE_MESSAGE_INVALID');
			for (const subscription of [...this.#subscriptions.values()]) this.#resync(subscription);
			return;
		}
		const subscription = this.#subscriptions.get(stateTopicKey(frame.topic));
		if (!subscription) return;
		if (frame.type === 'unavailable') {
			this.#invalidate(subscription, 'unavailable');
			// 内置主题可能晚于监听端口就绪。请求重新登记可在同一连接恢复该主题。
			this.#retry(subscription);
			return;
		}

		try {
			const last = subscription.cursor;
			if (frame.type === 'patch') {
				if (last?.instanceId === frame.instanceId && frame.revision <= last.revision) return;
				if (subscription.resyncing) return;
				if (
					!last ||
					frame.instanceId !== last.instanceId ||
					frame.baseRevision !== last.revision ||
					frame.revision !== last.revision + 1
				)
					throw new CodedError('STATE_VERSION_GAP');
			} else if (last?.instanceId === frame.instanceId && frame.revision < last.revision) return;

			const next =
				frame.type === 'snapshot'
					? frame.state
					: jsonPatch.applyPatch(last!.state, frame.changes, true, false, true).newDocument;
			subscription.updated(structuredClone(next));
			subscription.cursor = { instanceId: frame.instanceId, revision: frame.revision, state: next };
			// 重同步仍有有效响应时可撤销兜底重试。主题已撤销后的重新登记必须保留。
			if (subscription.resyncing && subscription.retry !== undefined) {
				clearTimeout(subscription.retry);
				subscription.retry = undefined;
			}
			subscription.resyncing = false;
		} catch {
			this.#report('STATE_TOPIC_SYNC_FAILED');
			if (subscription.resyncing && frame.type === 'snapshot') {
				// 无效重同步快照留待重新订阅，避免同步错误造成无限请求。
				this.#invalidate(subscription, 'resync');
				this.#retry(subscription);
			} else this.#resync(subscription);
		}
	}

	#resync(subscription: Subscription): void {
		if (!this.#registered(subscription)) return;
		if (subscription.resyncing) {
			// 无法解析的帧可能就是本次重同步响应。合并重试，避免持续坏帧推迟恢复。
			if (subscription.retry === undefined) this.#retry(subscription);
			return;
		}
		// A snapshot received before a pending retry may be the response to an earlier, one-shot resync.
		const command = subscription.cursor && subscription.retry === undefined ? 'resync' : 'subscribe';
		this.#invalidate(subscription, 'resync');
		if (!this.#registered(subscription)) return;
		subscription.resyncing = true;
		this.#send(command, subscription.topic);
	}

	#registered(subscription: Subscription): boolean {
		return !this.#closed && this.#subscriptions.get(stateTopicKey(subscription.topic)) === subscription;
	}

	#retry(subscription: Subscription): void {
		if (!this.#registered(subscription)) return;
		clearTimeout(subscription.retry);
		subscription.retry = setTimeout(() => {
			subscription.retry = undefined;
			if (this.#registered(subscription)) this.#send('subscribe', subscription.topic);
		}, 1000);
	}

	#invalidate(subscription: Subscription, reason: StateUnconfirmed): void {
		clearTimeout(subscription.retry);
		subscription.retry = undefined;
		subscription.cursor = undefined;
		subscription.resyncing = false;
		this.#notify(() => subscription.unconfirmed(reason));
	}

	#notify(callback: () => unknown): void {
		try {
			const result = callback();
			if (result !== undefined) void Promise.resolve(result).catch(() => this.#report('STATE_OBSERVER_FAILED'));
		} catch {
			this.#report('STATE_OBSERVER_FAILED');
		}
	}

	#send(type: StateCommand['type'], topic: StateTopic): void {
		// 断线期间不补发旧命令；重连按当前登记列表重新订阅。
		this.#transport.send(JSON.stringify({ type, topic }), false);
	}

	#report(code: string): void {
		if (!this.#closed) this.#log.report({ source: 'state', level: 'warn', code });
	}
}
