import { CodedError } from '../../platform/errors/error-api.js';
import {
	computed,
	inject,
	provide,
	ref,
	shallowReactive,
	unref,
	watchEffect,
	type ComputedRef,
	type InjectionKey,
	type Ref,
} from 'vue';
import type { AppUiThemeInfo, AppUiState, UiRemoveRegistration, UiTheme, UiThemeMode } from './ui-theme-types.js';
import type { UiErrorCode } from './ui-error-types.js';

/**
 * UI 模块供 App 使用的主题管理 API，不加入插件 Context 或公开 SDK。
 * 响应式接收主题登记、撤销及语言变化，不轮询插件状态。
 * 本体负责保存选择和启动恢复；启动先有内置主题，加载可用后应用已保存主题。
 * 只更新样式变量，不替换组件、根容器或应用外壳，不改变组件及业务状态。
 * 切换、取消预览及主题撤销时，先清除旧主题自身的覆盖，再应用新主题的覆盖。
 * 保留内置默认变量，不清除其他来源的样式；新主题未提供的变量自然使用内置默认值。
 *
 * 选择通过宿主注入的响应式引用读写；持久化、跨客户端同步和失败回退由设置模块负责。
 */
export interface UiThemeApi {
	readonly mode: ComputedRef<UiThemeMode>;
	readonly themes: ComputedRef<readonly AppUiThemeInfo[]>;
	readonly state: ComputedRef<AppUiState>;
	/** 验证并立即更新选择；后台保存由宿主设置模块协调。 */
	selectTheme(id: string): Promise<void>;
	/** 临时应用主题，不保存；不存在的主题明确报错。 */
	previewTheme(id: string): void;
	/** 取消预览，恢复已保存主题；不可用时使用内置主题。 */
	cancelPreview(): void;
}

/** 变量覆盖与主题选择分开；作用域退出清除自身覆盖，不操作组件或其他来源的样式。 */
export class UiThemes implements UiThemeApi {
	readonly #root: HTMLElement;
	readonly #selected: Ref<string>;
	readonly #locale: Readonly<Ref<string>>;
	readonly #registered = shallowReactive(new Map<string, { pluginId: string; theme: UiTheme }>());
	readonly #preview = ref<string | null>(null);
	readonly #owned = new Map<string, { value: string; priority: string; applied: string }>();
	readonly #stop: () => void;
	#mode: { before: string | undefined; applied: string } | undefined;
	#closed = false;

	readonly themes = computed(() =>
		[...this.#registered].map(([id, { pluginId, theme }]) => ({
			id,
			pluginId,
			label: typeof theme.label === 'function' ? theme.label(this.#locale.value) : unref(theme.label),
			mode: theme.mode,
			builtin: false,
		})),
	);
	readonly state = computed(() => {
		const selectedThemeId = this.#selected.value;
		const previewThemeId = this.#preview.value;
		const current = previewThemeId ?? selectedThemeId;
		return { selectedThemeId, previewThemeId, activeThemeId: this.#registered.has(current) ? current : '' };
	});

	readonly mode: ComputedRef<UiThemeMode>;

	constructor(
		root: HTMLElement,
		selected: Ref<string>,
		locale: Readonly<Ref<string>>,
		baseMode: Readonly<Ref<UiThemeMode>> = ref('light'),
	) {
		const active = computed(() => this.#registered.get(this.#preview.value ?? selected.value)?.theme);
		this.mode = computed(() => active.value?.mode ?? baseMode.value);
		this.#root = root;
		this.#selected = selected;
		this.#locale = locale;
		this.#stop = watchEffect(() => {
			const theme = active.value;
			this.#release();
			if (!theme) return;
			for (const [name, token] of Object.entries(theme.tokens)) {
				const value = root.style.getPropertyValue(name);
				const priority = root.style.getPropertyPriority(name);
				root.style.setProperty(name, token);
				this.#owned.set(name, { value, priority, applied: root.style.getPropertyValue(name) });
			}
			// mode 默认值由设置模块提供；外部主题只在选中期间覆盖它。
			this.#mode = { before: root.dataset.uiThemeMode, applied: theme.mode };
			root.dataset.uiThemeMode = theme.mode;
		});
	}

	async selectTheme(id: string): Promise<void> {
		if (this.#closed) throw new CodedError<UiErrorCode>('UI_THEME_NOT_INSTALLED');
		if (id && !this.#registered.has(id)) throw new CodedError<UiErrorCode>('UI_THEME_UNAVAILABLE');
		this.#selected.value = id;
		this.#preview.value = null;
	}

	previewTheme(id: string): void {
		if (this.#closed) throw new CodedError<UiErrorCode>('UI_THEME_NOT_INSTALLED');
		if (!this.#registered.has(id)) throw new CodedError<UiErrorCode>('UI_THEME_UNAVAILABLE');
		this.#preview.value = id;
	}

	cancelPreview(): void {
		this.#preview.value = null;
	}

	/** 宿主按插件身份登记主题，插件只提供贡献声明。 */
	registerTheme(pluginId: string, { id: themeId, label, mode, tokens }: UiTheme): UiRemoveRegistration {
		if (this.#closed) throw new CodedError<UiErrorCode>('UI_THEME_NOT_INSTALLED');
		const id = JSON.stringify([pluginId, themeId]);
		if (this.#registered.has(id)) throw new CodedError<UiErrorCode>('UI_THEME_DUPLICATE');
		const snapshot = Object.freeze({ ...tokens });
		for (const [key, value] of Object.entries(snapshot))
			if (!key.startsWith('--ui-') || typeof value !== 'string')
				throw new CodedError<UiErrorCode>('UI_THEME_INVALID_TOKEN');
		const registration = { pluginId, theme: { id: themeId, label, mode, tokens: snapshot } };
		this.#registered.set(id, registration);
		return () => {
			if (this.#registered.get(id) === registration) {
				this.#registered.delete(id);
				if (this.#preview.value === id) this.#preview.value = null;
			}
		};
	}

	close(): void {
		if (this.#closed) return;
		this.#closed = true;
		this.#stop();
		this.#release();
		this.#registered.clear();
		this.#preview.value = null;
	}

	#release(): void {
		const { style, dataset } = this.#root;
		for (const [name, { value, priority, applied }] of this.#owned) {
			if (style.getPropertyValue(name) !== applied || style.getPropertyPriority(name)) continue;
			if (value) style.setProperty(name, value, priority);
			else style.removeProperty(name);
		}
		this.#owned.clear();
		const mode = this.#mode;
		if (mode && dataset.uiThemeMode === mode.applied) {
			if (mode.before === undefined) delete dataset.uiThemeMode;
			else dataset.uiThemeMode = mode.before;
		}
		this.#mode = undefined;
	}
}

const themesKey: InjectionKey<UiThemeApi> = Symbol('app.ui.themes');

/** 本体只装配一份主题状态，组件通过注入使用同一个实例。 */
export function provideUiThemes(themes: UiThemeApi): void {
	provide(themesKey, themes);
}

export function useUiThemes(): UiThemeApi {
	const themes = inject(themesKey);
	if (!themes) throw new CodedError<UiErrorCode>('UI_THEME_NOT_INSTALLED');
	return themes;
}

/** 当前实际主题模式，包含系统设置、主题预览和卸载回退。 */
export function useUiThemeMode(): ComputedRef<UiThemeMode> {
	return useUiThemes().mode;
}
