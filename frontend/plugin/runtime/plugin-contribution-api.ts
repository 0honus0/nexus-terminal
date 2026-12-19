import { toValue, type Component, type MaybeRef, type MaybeRefOrGetter } from 'vue';
import { z } from 'zod';
import type { AuthLoginContribution } from '../../platform/auth/auth-plugin-api.js';
import type { UiTheme } from '../../ui/ui-theme-types.js';
import type { PluginContextApi } from './plugin-browser-api.js';

import type { PluginWindowProps } from '../../shell/window/window-plugin-api.js';
import type { PluginViewApi } from './plugin-view-api.js';

export interface PluginComponentProps {
	readonly context: PluginContextApi;
	/** 每次组件挂载有独立的信号与资源清理，切换应用视图时仍保留插件实例。 */
	readonly view: PluginViewApi;
}

export interface PluginComponentContribution {
	/** 在当前插件的同类贡献内唯一。宿主负责附加插件身份。 */
	readonly id: string;
	readonly label: MaybeRefOrGetter<string>;
	readonly component: Component<PluginComponentProps>;
}

export interface PluginApplicationTileProps extends PluginComponentProps {
	readonly size: { readonly columns: number; readonly rows: number };
	open(): void;
}

export interface PluginApplicationTileContribution {
	readonly component: Component<PluginApplicationTileProps>;
	/** 默认在 1×1 显示宿主启动图标。 */
	readonly showAtIconSize?: boolean;
}

export const PageBackgroundSchema = z.union([
	z.enum(['inherit', 'solid']),
	z.strictObject({ custom: z.string().trim().min(1) }).readonly(),
]);

export type PageBackground = z.infer<typeof PageBackgroundSchema>;

export interface PluginApplicationContribution extends Omit<PluginComponentContribution, 'component' | 'label'> {
	/** 函数形式可使用宿主当前语言。未提供语言时返回默认名称。 */
	readonly label: MaybeRef<string> | ((locale?: string) => string);
	readonly component: Component<PluginWindowProps> | Component<PluginComponentProps>;
	/** 提前读取首个窗口所需的模块。与组件加载器共用请求，随插件实例失效。 */
	preload?(): Promise<unknown>;
	/** 应用启动入口与窗口标题共用的图标。 */
	readonly icon?: Component;
	readonly multipleWindows?: boolean;
	readonly tile?: PluginApplicationTileContribution;
	readonly defaultWindowSize?: { readonly width: number; readonly height: number };
	/** 默认跟随桌面壁纸和主题。solid 使用主题底色，custom 接受单个 CSS background 值。 */
	readonly pageBackground?: PageBackground;
	readonly scrollMode?: 'content' | 'window';
	readonly scrollbarGutter?: 'auto' | 'stable';
}

/** 桌面、窗口和管理入口使用同一个贡献名称。 */
export function resolveApplicationLabel(label: PluginApplicationContribution['label'], locale: string): string {
	return typeof label === 'function' ? label(locale) : toValue(label);
}

export interface PluginContributions {
	readonly applications?: readonly PluginApplicationContribution[];
	readonly widgets?: readonly PluginComponentContribution[];
	readonly login?: readonly AuthLoginContribution[];
	readonly themes?: readonly UiTheme[];
}
