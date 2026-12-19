import type { Component, MaybeRefOrGetter, Ref } from 'vue';
import type { z } from 'zod';

export interface AuthLoginHttpApi {
	/** 向当前登录方式的单个步骤提交 JSON。请求受登录操作和可选的单次取消信号约束。 */
	json<Schema extends z.ZodType>(
		step: string,
		schema: Schema,
		options: { body: object; signal?: AbortSignal },
	): Promise<z.output<Schema>>;
}

export interface AuthLoginActionApi {
	readonly http: AuthLoginHttpApi;
	readonly signal: AbortSignal;

	/** 通知宿主重新读取服务端会话。 */
	onComplete(): Promise<void>;
}

export interface AuthLoginContribution {
	/** 与同一插件在后端登记的登录方式 ID 相同。 */
	readonly id: string;
	readonly label: MaybeRefOrGetter<string>;
	readonly icon?: Component;
	start(action: AuthLoginActionApi): void | Promise<void>;
	/** 处理 `/login/<id>/callback` 回跳。建立服务端会话后调用 onComplete。 */
	resume?(action: AuthLoginActionApi, query: string): void | Promise<void>;
}

/** 由装配层附加可信来源和实例取消信号。 */
export interface AuthLoginEntry extends AuthLoginContribution {
	readonly pluginId: string;
	readonly signal: AbortSignal;
}

export type AuthLoginEntries = Readonly<Ref<readonly AuthLoginEntry[]>>;
