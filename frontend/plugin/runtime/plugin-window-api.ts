import type { Component, ComputedRef, MaybeRefOrGetter } from 'vue';
import type { PluginViewApi } from './plugin-view-api.js';
import type { UiDropdownMenuProps, UiMenuItem } from '../../ui/components/ui-component-types.js';

/** 可选语义状态，颜色由宿主主题决定，文本由插件国际化。 */
export interface WindowTabStatus {
	readonly tone: 'neutral' | 'success' | 'warning' | 'info' | 'danger';
	readonly label: string;
	readonly busy?: boolean;
}

export interface WindowTab {
	readonly id: string;
	readonly label: string;
	readonly status?: WindowTabStatus;
	readonly disabled?: boolean;
	readonly closable?: boolean;
	readonly menu?: readonly UiMenuItem[];
}

export interface WindowTabsOptions {
	readonly items: MaybeRefOrGetter<readonly WindowTab[]>;
	readonly activeId: MaybeRefOrGetter<string | undefined>;
	readonly addLabel?: MaybeRefOrGetter<string>;
	onSelect(id: string): void | Promise<void>;
	onClose?(id: string): void | Promise<void>;
	onAdd?(): void | Promise<void>;
	onMenuSelect?(id: string, menuId: string): void | Promise<void>;
}

export interface WindowAction {
	readonly id: string;
	readonly label: string;
	readonly icon?: Component;
	readonly disabled?: boolean;
	readonly items?: readonly UiMenuItem[];
	readonly menuTransition?: UiDropdownMenuProps['transition'];
	/** 将独立按钮用作说明入口。提示文字支持换行。 */
	readonly tooltip?: {
		readonly text: string;
		onOpenChange?(open: boolean): void;
	};
}

export interface WindowActionsOptions {
	readonly items: MaybeRefOrGetter<readonly WindowAction[]>;
	onSelect(id: string, menuId?: string): void | Promise<void>;
}

export interface PluginWindowState {
	readonly focused: boolean;
	/** 由宿主按视口宽度统一分档。窗口已为内容区预留系统安全区。 */
	readonly compact: boolean;
	readonly mode: 'normal' | 'minimized' | 'maximized';
}

/** 本次应用窗口的操作和顶栏贡献，登记随窗口关闭撤销。 */
export interface PluginWindowApi extends PluginViewApi {
	readonly state: ComputedRef<PluginWindowState>;
	registerTabs(options: WindowTabsOptions): () => void;
	registerActions(options: WindowActionsOptions): () => void;
	focus(): void;
	minimize(): void;
	maximize(): void;
	restore(): void;
}

export interface PluginWindowLauncherApi {
	/** 打开本插件的应用。单窗口应用已有实例时恢复并聚焦。 */
	open(applicationId: string): void;
}
