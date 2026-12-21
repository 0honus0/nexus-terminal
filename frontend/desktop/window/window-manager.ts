import { readStorage } from '../../infra/storage/storage-api.js';
import { computed, shallowReactive, shallowRef, type Component, type ComputedRef, type Ref } from 'vue';
import { useStorage } from '@vueuse/core';
import { z } from 'zod';
import { LayoutProfileSchema, resolveLayoutProfile, type LayoutProfile } from '../../infra/viewport/viewport-api.js';
import type { DismissLayer } from '../../ui/interaction/ui-dismiss-layer-api.js';
import type { LogApi } from '../../system/log/log-api.js';
import type { PluginViewApi } from '../../plugin/services/plugin-view-api.js';
import { PluginViewScope, type PluginComponentEntry } from '../../plugin/runtime/plugin-browser-api.js';

import { WindowChrome } from './window-chrome.js';
import type { PluginWindowApi, PluginWindowState } from '../../plugin/services/plugin-window-api.js';

const BoundsSchema = z.strictObject({
	x: z.number(),
	y: z.number(),
	width: z.number().positive(),
	height: z.number().positive(),
});

const windowBoundsKey = 'nexus.windows.bounds';
const PlacementsSchema = z.partialRecord(LayoutProfileSchema, z.record(z.string(), BoundsSchema));
type Placements = z.infer<typeof PlacementsSchema>;

export type WindowBounds = z.infer<typeof BoundsSchema>;

export interface WindowApplication {
	readonly key: string;
	readonly label: () => string;
	readonly icon?: Component;
	readonly color?: string;
	readonly plugin?: PluginComponentEntry;
	readonly multipleWindows?: boolean;
	readonly size?: Pick<WindowBounds, 'width' | 'height'>;
	readonly minWidth?: number;
	readonly scrollMode?: 'content' | 'window';
	readonly scrollbarGutter?: 'auto' | 'stable';
}

interface WindowPluginView {
	readonly key: symbol;
	readonly scope: PluginViewScope;
	readonly chrome: WindowChrome;
	readonly api: PluginWindowApi;
}

export interface DesktopWindow {
	readonly id: number;
	readonly application: WindowApplication;
	launcher?: HTMLElement;
	dismissLayers?: Readonly<Ref<readonly DismissLayer[]>>;
	pluginView?: WindowPluginView;
	bounds: WindowBounds;
	minimized: boolean;
	maximized: boolean;
	closing: boolean;
	stack: number;
}

/** 位置和尺寸属于应用及布局分档，焦点和窗口实例只属于当前会话。 */
export class WindowApi {
	readonly #log: Pick<LogApi, 'report'>;
	readonly #isPluginBlocked: (pluginId: string) => boolean;
	readonly #pendingBounds = new WeakSet<DesktopWindow>();
	readonly #closingViews = new WeakMap<DesktopWindow, Promise<void>>();
	readonly #items = shallowRef<readonly DesktopWindow[]>([]);
	readonly items = computed(() => this.#items.value);
	readonly #viewport = shallowRef({ width: 0, height: 0, profile: resolveLayoutProfile(0) });
	readonly profile = computed(() => this.#viewport.value.profile);
	readonly #positions;
	#nextId = 0;
	#nextStack = 0;
	#closed = false;
	readonly active = computed(() =>
		this.#items.value.reduce<DesktopWindow | undefined>(
			(top, item) => (!item.minimized && !item.closing && (!top || item.stack > top.stack) ? item : top),
			undefined,
		),
	);

	constructor(log: Pick<LogApi, 'report'>, isPluginBlocked: (pluginId: string) => boolean) {
		this.#log = log;
		this.#isPluginBlocked = isPluginBlocked;
		this.#positions = useStorage<Placements>(windowBoundsKey, {}, undefined, {
			flush: 'sync',
			writeDefaults: false,
			listenToStorageChanges: false,
			serializer: {
				read: (raw) => PlacementsSchema.parse(JSON.parse(raw)),

				write: JSON.stringify,
			},

			onError: () => this.#report('WINDOW_STORAGE_UNAVAILABLE', 'warn'),
		});
	}

	resize(width: number, height: number, profile: LayoutProfile = resolveLayoutProfile(width)): void {
		if (width <= 0 || height <= 0) return;
		const profileChanged = profile !== this.profile.value;
		if (profileChanged) {
			// 分档切换会重建边界，先把尚未结束的拖动记在原分档。
			for (const item of this.#items.value) this.saveBounds(item);
		}
		this.#viewport.value = { width, height, profile };
		if (profileChanged) {
			for (const [index, item] of this.#items.value.entries())
				item.bounds = this.#initialBounds(item.application, index);
		}
	}

	isBlocked(application: WindowApplication): boolean {
		return !!application.plugin && this.#isPluginBlocked(application.plugin.context.self.id);
	}

	syncPluginViews(): void {
		for (const item of this.#items.value) this.#syncPluginView(item);
	}

	toggle(application: WindowApplication, launcher?: HTMLElement): void {
		if (this.isBlocked(application)) return;
		const instances = this.#items.value
			.filter((item) => item.application.key === application.key && !item.closing)
			.sort((a, b) => b.stack - a.stack);
		const recent = instances[0];
		if (!recent) this.open(application, launcher);
		else if (this.active.value !== recent) this.focus(recent, launcher);
		else if (instances.length === 1) recent.minimized = true;
		// 宽屏工具栏上每个应用只有一个入口。按焦点顺序轮换，最小化的实例也能逐个恢复。
		else this.focus(instances[instances.length - 1]);
	}

	open(application: WindowApplication, launcher?: HTMLElement): DesktopWindow | undefined {
		if (this.#closed || this.isBlocked(application) || application.plugin?.lifetime.signal.aborted) return;
		if (!application.multipleWindows) {
			const existing = this.#items.value.find(
				(item) => item.application.key === application.key && !item.closing,
			);
			if (existing) {
				this.focus(existing);
				return existing;
			}
			// 快速重开时先移除已退出输入的旧窗口，避免同一个应用出现两套可见内容。
			this.#items.value = this.#items.value.filter((item) => item.application.key !== application.key);
		}
		const item = shallowReactive<DesktopWindow>({
			id: ++this.#nextId,
			application,
			launcher,
			bounds: this.#initialBounds(application),
			minimized: false,
			maximized: false,
			closing: false,
			stack: ++this.#nextStack,
		});
		this.#syncPluginView(item);
		this.#items.value = [...this.#items.value, item];
		return item;
	}

	focus(item: DesktopWindow, launcher?: HTMLElement): void {
		if (item.closing || this.active.value === item) return;
		if (launcher) item.launcher = launcher;
		item.stack = ++this.#nextStack;
		item.minimized = false;
	}

	requestClose(item: DesktopWindow): void {
		if (item.closing) return;
		if (item.pluginView)
			void item.pluginView.scope.requestClose().catch(() => this.#report('WINDOW_CLOSE_FAILED', 'error'));
		else this.#dismiss(item, false);
	}

	finishExit(item: DesktopWindow): void {
		if (item.closing) this.#dismiss(item, true);
	}

	minimumWidth(application: WindowApplication): number {
		return Math.max(320, application.minWidth ?? 0);
	}

	visibleBounds(item: DesktopWindow): WindowBounds {
		const { width, height } = this.#viewport.value;
		if (item.maximized || this.profile.value === 'compact') return { x: 0, y: 0, width, height };
		return this.#fit(item.bounds, item.application);
	}

	updateBounds(item: DesktopWindow, bounds: WindowBounds): void {
		if (item.closing || item.maximized || this.profile.value === 'compact') return;
		item.bounds = this.#fit(bounds, item.application);
		this.#pendingBounds.add(item);
	}

	resizeFromCorner(item: DesktopWindow, widthDelta: number, heightDelta: number): void {
		const { width, height } = this.#viewport.value;
		const bounds = this.visibleBounds(item);
		this.updateBounds(item, {
			...bounds,
			width: Math.min(width - bounds.x, bounds.width + widthDelta),
			height: Math.min(height - bounds.y, bounds.height + heightDelta),
		});
		this.saveBounds(item);
	}

	/** 仅提交用户移动或缩放产生的变更。关闭可能先于拖动结束，两条路径只写一次。 */
	saveBounds(item: DesktopWindow): void {
		if (!this.#pendingBounds.delete(item)) return;
		const profile = this.profile.value;
		const current = this.#readBoundsForSave();
		this.#positions.value = {
			...current,
			[profile]: { ...current[profile], [item.application.key]: { ...item.bounds } },
		};
	}

	#readBoundsForSave(): Placements {
		// Another tab may have saved since this window was opened. Merge at the
		// explicit save boundary, without moving any already open windows.
		try {
			const raw = readStorage('localStorage', windowBoundsKey);
			if (raw === null) return {};
			if (raw !== undefined) return PlacementsSchema.parse(JSON.parse(raw));
		} catch {
			// An unreadable or invalid snapshot cannot replace known local positions.
		}
		return this.#positions.value;
	}

	close(): void {
		this.#closed = true;
		for (const item of this.#items.value) {
			this.saveBounds(item);
			if (item.pluginView)
				void item.pluginView.scope.close().catch(() => this.#report('WINDOW_CLOSE_FAILED', 'error'));
		}
		this.#items.value = [];
	}

	#syncPluginView(item: DesktopWindow): void {
		const { application, pluginView } = item;
		const plugin = application.plugin;
		if (!plugin || item.closing) return;
		if (plugin.lifetime.signal.aborted) {
			if (!pluginView) this.#dismiss(item, true);
			return;
		}
		if (this.isBlocked(application)) {
			if (!pluginView) return;
			item.pluginView = undefined;
			const closing = pluginView.scope.close().catch(() => this.#report('WINDOW_CLOSE_FAILED', 'error'));
			this.#closingViews.set(item, closing);
			void closing.then(() => {
				this.#closingViews.delete(item);
				if (this.#items.value.includes(item)) this.#syncPluginView(item);
			});
			return;
		}
		if (pluginView || this.#closingViews.has(item)) return;
		const scope = new PluginViewScope(plugin, this.#log, (forced) => {
			if (item.pluginView?.scope === scope) this.#dismiss(item, forced);
		});
		const chrome = new WindowChrome(scope.api, this.#log);
		item.pluginView = {
			key: Symbol(),
			scope,
			chrome,
			api: new PluginWindowHandle(scope.api, chrome, () => item, this),
		};
	}

	#dismiss(item: DesktopWindow, forced: boolean): void {
		this.saveBounds(item);
		if (!forced && !item.minimized) item.closing = true;
		else this.#items.value = this.#items.value.filter((current) => current !== item);
	}

	#initialBounds(application: WindowApplication, index = this.#items.value.length): WindowBounds {
		const saved = this.#positions.value[this.profile.value]?.[application.key];
		if (saved) return saved;
		const offset = (index % 6) * 24;
		const viewport = this.#viewport.value;
		const width = application.size?.width ?? 900;
		const height = application.size?.height ?? 620;
		if (viewport.width <= 0 || viewport.height <= 0) {
			return { x: 70 + offset, y: 24 + offset, width, height };
		}
		const fittedWidth = Math.min(viewport.width - 96, width);
		const fittedHeight = Math.min(viewport.height - 64, height);
		return {
			x: Math.max(82, Math.round((viewport.width + 64 - fittedWidth) / 2) + offset - 24),
			y: Math.max(20, Math.round((viewport.height - fittedHeight) / 2) + offset - 24),
			width: Math.max(this.minimumWidth(application), fittedWidth),
			height: Math.max(240, fittedHeight),
		};
	}

	#fit(bounds: WindowBounds, application: WindowApplication): WindowBounds {
		const viewport = this.#viewport.value;
		const width = Math.min(viewport.width, Math.max(this.minimumWidth(application), bounds.width));
		const height = Math.min(viewport.height, Math.max(240, bounds.height));
		return {
			width,
			height,
			x: Math.min(viewport.width - width, Math.max(0, bounds.x)),
			y: Math.min(viewport.height - height, Math.max(0, bounds.y)),
		};
	}

	#report(code: string, level: 'warn' | 'error'): void {
		this.#log.report({ source: 'window', code, level, userVisible: level === 'error' });
	}
}

/** 插件操作仅作用于本窗口；窗口装配、强制关闭和持久化由宿主保管。 */
class PluginWindowHandle implements PluginWindowApi {
	readonly #item: () => DesktopWindow;
	readonly #windows: WindowApi;
	readonly signal: AbortSignal;
	readonly state: ComputedRef<PluginWindowState>;
	readonly onDispose: PluginWindowApi['onDispose'];
	readonly onBeforeClose: PluginWindowApi['onBeforeClose'];
	readonly requestClose: PluginWindowApi['requestClose'];
	readonly registerTabs: PluginWindowApi['registerTabs'];
	readonly registerActions: PluginWindowApi['registerActions'];

	constructor(view: PluginViewApi, chrome: WindowChrome, item: () => DesktopWindow, windows: WindowApi) {
		this.#item = item;
		this.#windows = windows;
		this.signal = view.signal;
		this.onDispose = view.onDispose;
		this.onBeforeClose = view.onBeforeClose;
		this.requestClose = view.requestClose;
		this.registerTabs = chrome.registerTabs.bind(chrome);
		this.registerActions = chrome.registerActions.bind(chrome);
		this.state = computed(() => {
			const current = item();
			return {
				focused: windows.active.value === current,
				compact: windows.profile.value === 'compact',
				mode: current.minimized ? 'minimized' : current.maximized ? 'maximized' : 'normal',
			};
		});
		Object.freeze(this);
	}

	readonly focus = (): void => {
		if (!this.signal.aborted) this.#windows.focus(this.#item());
	};

	readonly minimize = (): void => {
		if (!this.signal.aborted) this.#item().minimized = true;
	};

	readonly maximize = (): void => {
		if (this.signal.aborted) return;
		const item = this.#item();
		item.maximized = true;
		this.#windows.focus(item);
	};

	readonly restore = (): void => {
		if (this.signal.aborted) return;
		const item = this.#item();
		item.maximized = false;
		this.#windows.focus(item);
	};
}
