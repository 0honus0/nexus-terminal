import { CodedError } from '../../infra/errors/error-api.js';
import { requestPluginJson } from '../../infra/http/plugin-http-api.js';
import type { AuthLoginHttpApi } from './auth-plugin-api.js';

/** 登录目录由服务端提供。插件只指定步骤，不能覆盖地址、请求方式或凭据策略。 */
export class AuthLoginHttp implements AuthLoginHttpApi {
	readonly #base: string;
	readonly #signal: AbortSignal;

	constructor(baseURL: string, signal: AbortSignal) {
		const url = URL.parse(baseURL, location.origin);
		if (
			!url ||
			(baseURL !== url.pathname && baseURL !== location.origin + url.pathname) ||
			!/^\/api\/auth\/plugins\/[A-Za-z0-9_-]+\/[A-Za-z0-9_-]+\/$/u.test(url.pathname)
		)
			throw new CodedError('AUTH_METHOD_UNAVAILABLE');
		this.#base = url.href;
		this.#signal = signal;
		Object.freeze(this);
	}

	readonly json: AuthLoginHttpApi['json'] = async (step, schema, { body, signal }) => {
		this.#signal.throwIfAborted();
		signal?.throwIfAborted();
		if (typeof step !== 'string' || !/^[A-Za-z0-9_-]+$/u.test(step))
			throw new CodedError('AUTH_METHOD_UNAVAILABLE');
		return requestPluginJson(this.#base + step, this.#signal, schema, {
			method: 'POST',
			mode: 'same-origin',
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify(body),
			signal,
		});
	};
}
