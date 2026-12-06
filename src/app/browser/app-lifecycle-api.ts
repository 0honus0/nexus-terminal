import { computed, shallowReadonly, shallowRef, watch, type Ref } from 'vue';

export interface PluginLifecycleState {
	readonly foreground: boolean;
	readonly online: boolean;
}

export interface PluginLifecycleApi {
	readonly state: Readonly<Ref<PluginLifecycleState>>;

	/** 页面重新处于前台且浏览器联网时通知。注册可随视图信号取消。 */
	onResume(listener: () => void | Promise<void>, signal?: AbortSignal): () => void;
}

/** 一个监听器组负责整个页面的可见性、往返缓存和网络状态。 */
export class AppLifecycle implements PluginLifecycleApi {
	readonly #state = shallowRef<PluginLifecycleState>(Object.freeze({ foreground: false, online: false }));
	readonly #available = computed(() => this.#state.value.foreground && this.#state.value.online);
	#pageHidden = false;
	readonly state: PluginLifecycleApi['state'];

	constructor(
		private readonly browser: Window,
		private readonly signal: AbortSignal,
	) {
		this.#update();
		this.state = shallowReadonly(this.#state);
		const options = { signal, passive: true };
		browser.document.addEventListener('visibilitychange', this.#update, options);
		browser.addEventListener('online', this.#update, options);
		browser.addEventListener('offline', this.#update, options);
		browser.addEventListener('pagehide', this.#hide, options);
		browser.addEventListener('pageshow', this.#show, options);
	}

	onResume(listener: () => void | Promise<void>, signal?: AbortSignal): () => void {
		const active = signal ? AbortSignal.any([this.signal, signal]) : this.signal;
		if (active.aborted) return () => {};
		const stop = watch(this.#available, (available) => {
			if (available && !active.aborted) return listener();
		});

		function release(): void {
			stop();
			active.removeEventListener('abort', release);
		}

		active.addEventListener('abort', release, { once: true });
		return release;
	}

	readonly #update = (): void => {
		const foreground = !this.#pageHidden && this.browser.document.visibilityState === 'visible';
		const online = this.browser.navigator.onLine;
		const previous = this.#state.value;
		if (previous.foreground !== foreground || previous.online !== online)
			this.#state.value = Object.freeze({ foreground, online });
	};

	readonly #hide = (): void => {
		this.#pageHidden = true;
		this.#update();
	};

	readonly #show = (): void => {
		this.#pageHidden = false;
		this.#update();
	};
}
