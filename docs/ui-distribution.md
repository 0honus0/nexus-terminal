# 浏览器插件如何共享界面组件

今天从 `nexus-terminal/browser/ui` 静态导入的新名字，必须先由运行中的本体导出。页面的 [import map](../frontend/shell/startup/plugin-imports.ts) 只在首次加载时登记模块。直接增加一行 SDK 类型导出无法给旧宿主补上运行时代码。

官方[公共界面插件](../../plugin/plugins/ui/README.md) 通过 `catalog` 服务提供卡片、页签、列表焦点和触控缩放。下文的版本徽标使用独立的示例包名。

## 放在哪里

| 需要的能力                                                       | 交付位置                                                                                            | 更新范围                             |
| ---------------------------------------------------------------- | --------------------------------------------------------------------------------------------------- | ------------------------------------ |
| 登录、桌面、市场和故障恢复都要用的控件                           | 保留本体已有 `UiButton`、`UiInput`、`UiSelect`、`UiDialog` 等，主题变量、焦点、弹层和通知由本体管理 | 变更宿主能力时更新本体               |
| 多个插件共同使用的组合控件，如版本徽标、筛选面板、响应式列表详情 | 纯浏览器扩展，依赖方声明最低可用组件版本                                                            | 升级共享扩展，按需升级消费者         |
| 单个业务的特殊界面，如备份恢复预览和日志详情                     | 所属模块私有组件                                                                                    | 随所属模块更新。内置应用仍随本体发布 |

本体的启动和恢复路径应能在零插件环境下工作。新控件先在使用处开发，出现多个消费者或需要单独发布时再提取。这样无需每个小部件安装一个插件。

## 控件维护清单

本体目前有 24 个 Vue 控件，其中 20 个从 `nexus-terminal/browser/ui` 导出，`UiTooltipLayer` 由启动层挂载。下表按照本体运行时依赖和官方插件使用情况分工。内部控件不通过 SDK 导出。

| 维护范围                | 控件                                                                                             | 原因                                                                       |
| ----------------------- | ------------------------------------------------------------------------------------------------ | -------------------------------------------------------------------------- |
| 本体基础 · 操作与输入   | `UiButton`、`UiInput`、`UiSelect`、`UiField`、`UiSwitch`、`UiSlider`                             | 统一键盘输入、表单标注、禁用与焦点行为                                     |
| 本体基础 · 弹层与菜单   | `UiDialog`、`UiContextMenu`、`UiDropdownMenu`                                                    | 与弹层关闭顺序、焦点恢复和窗口交互有关                                     |
| 本体基础 · 布局与交互   | `UiScrollArea`、`UiTransition`、`UiActionCard`、`UiList`、`UiListItem`、`UiSection`、`UiFormRow` | 桌面、设置、市场等内置页面与插件共用。操作卡片提供桌面磁贴需要的按钮语义   |
| 本体基础 · 状态反馈     | `UiBadge`、`UiEmptyState`、`UiLoadingTiles`、`UiProgress`                                        | 本体可独立展示启动、空列表和安装进度。安装步骤由市场页面自行展示           |
| 本体内部 · 系统交互     | `UiTooltipLayer`、`UiToastStack`、`UiResizeHandle`                                               | 本体统一管理提示、通知和窗口尺寸。插件优先使用按钮提示、日志通知和窗口 API |
| 本体内部 · 内置页面组合 | `UiToolbar`                                                                                      | 由内置页面使用                                                             |

### 新增和调整控件

1. 只改变颜色、间距、阴影、圆角等外观时，优先使用公开主题变量和控件部件。主题撤销会恢复默认变量，已挂载的控件保留实例、输入内容和焦点。
2. 多个插件需要相同的组合行为时，由独立的 UI 扩展提供，复用本体基础控件。单一业务的特殊控件由业务插件维护。其他插件需要它时，由业务插件通过公开服务交付，避免通用 UI 扩展依赖业务插件。
3. 只有插件停用后仍能提供完整基本功能的增强项才适合 `optionalServices`。需要组件才能打开页面时声明 `dependsOn`，并验证停用、重绑和卸载。必需依赖停用会影响消费者的可用性。
4. 移出 SDK 导出前先迁移消费者及测试，协调本体和插件版本。旧包若静态导入已删除的名称，浏览器会在插件激活前报错，无法在 `activate` 内补救。

## 入口样式的生命周期

浏览器入口可以通过 `PluginModuleApi.stylesheet` 声明样式地址。官方插件构建时若生成 `index.css`，入口会自动导出 `new URL('index.css', import.meta.url).href` 作为 `stylesheet`。无需 CSS 的扩展省略此字段。

本体按激活实例管理样式链接。停用、激活失败或替换版本时，旧实例释放自己的链接。插件负责限制选择器作用域，避免影响同页其他应用。调整入口声明后，验证首次加载、停用、替换与重新启用。

## 应用窗口背景

本体在窗口内容区绘制当前壁纸，叠加主题底色并对独立壁纸层应用 12px 模糊。窗口动画只合成已有图层。窗口滚动和内容自行滚动都使用这一层。页面根容器保持透明即可实时跟随设置，卡片、终端和画布仍可绘制自己的背景。

应用在 `context.contribute` 的 `applications` 项中通过可选的 `pageBackground` 声明背景。SDK 从 `nexus-terminal/browser` 导出 `PageBackground` 类型。

| 取值                                                                     | 窗口内容区                                     |
| ------------------------------------------------------------------------ | ---------------------------------------------- |
| 省略或 `'inherit'`                                                       | 跟随全局页面背景                               |
| `'solid'`                                                                | 使用当前主题的 `--ui-surface` 纯色             |
| `{ custom: 'linear-gradient(var(--ui-background), var(--ui-surface))' }` | 使用单个 CSS `background` 值，支持引用主题变量 |

声明只作用于当前应用的窗口。主题可通过 `--ui-page-overlay` 调整遮罩颜色，或通过 `--ui-page-background` 替换完整背景。主题可将 `--ui-page-backdrop` 设为 `blur(8px)` 等滤镜值或 `none`。应用指定纯色或自定义背景时自动关闭模糊。插件需要在原生全屏下延续窗口背景时，在全屏根节点添加 `data-ui-page-background="fullscreen"`，并为背景层保留 `::before`。

弹窗默认使用半透明遮罩。主题可通过 `--ui-dialog-overlay` 设置颜色，或通过 `--ui-dialog-overlay-filter` 显式启用全屏滤镜。后者会增加弹窗动画的绘制开销。底部抽屉始终关闭遮罩滤镜。

## 动态效果和速度

在 Vue 组件的 setup 中从 `nexus-terminal/browser/ui` 调用 `useUiMotionSettings()`。只读的 `enabled.value` 综合用户开关与系统减少动态效果偏好，`speed.value` 是当前播放倍率，包含设置页预览。插件可以进一步关闭自己的装饰动画。嵌入页面由插件传递这两个值，避免重复读取或保存全局设置。

CSS 过渡使用 `var(--ui-motion-duration)`，自定义时长和延迟使用 `calc(180ms * var(--ui-motion-scale, 1))`。关闭时倍率对应的时长为零。循环动画仅在 `html[data-ui-motion='full']` 下启用，关闭后保留静态图标或进度。数据刷新、操作超时和通知停留时间保持原有语义。

## 按钮外观

从 `nexus-terminal/browser/ui` 导入 `UiButton`，用 `appearance` 选择外观，用 `tone` 指定语义色。常规按钮使用 `soft`、`solid` 和 `ghost`。其他外观同样由按钮模块处理悬停、按下、加载、焦点和禁用状态。

| 外观      | 用法                                                      |
| --------- | --------------------------------------------------------- |
| `raised`  | 有投影的操作按钮。搭配 `density="large"` 可使用 38px 高度 |
| `chip`    | 紧凑的淡色胶囊，悬停突出语义色                            |
| `tinted`  | 带边框的浅色按钮，纯图标时使用控件圆角                    |
| `subtle`  | 卡片内的低强调操作                                        |
| `link`    | 文字操作，可配前置图标                                    |
| `segment` | 分段选择。调用方提供 `aria-pressed`、组名称和键盘导航     |

`raised`、`tinted` 和 `subtle` 支持局部 `--ui-button-accent`。`subtle` 的深色边框可通过 `--ui-button-subtle-border` 指定基色。`emphasized` 用于强调 `tinted` 和 `chip` 按钮，不改变禁用状态。按钮的 `glass` 外观已移除。桌面玻璃风格仍由全局设置控制。

## 在业务视图中调整基础组件

基础按钮、操作卡片、选择框、开关、折叠标题和菜单项使用 `touch-action: manipulation`，允许平移和双指缩放。普通操作通过原生点击事件触发，避免在触摸结束时额外派发点击。拖动和滑动由相应控件管理。

`UiButton` 实例公开 `focus(options?: FocusOptions): boolean`。按钮已脱离文档、禁用或位于 inert 区域时返回 false，调用原生聚焦时返回 true。`UiInput` 实例公开 `focus(options?: FocusOptions)` 和 `select()`。搜索框通过 Vue 组件引用聚焦或全选，不查询内部 DOM。

`UiEmptyState` 的标题、说明和操作区按容器的可用宽度自然换行。多个操作按钮直接放入默认插槽，组件负责居中和间距。使用 `raised` 将图标、文案和按钮整体上移 16px，组件总高度保持不变。

`UiScrollArea` 的 `focus(options?: FocusOptions)` 与 `scrollTop()` 作用在实际滚动节点上。浮动滚动条模式允许通过 `contentClass` 为内容层指定类名，选择器无需依赖视口和内容层之间的结构。

优先使用组件属性、插槽和公开的 `--ui-*` 变量。需要定位组件根节点时，使用组件已有的 `data-ui`，例如 `[data-ui='button']` 和 `[data-ui='action-card']`。纯图标按钮带有 `[data-ui-icon-only]`。`.ui-count` 是可直接应用于自有元素的全局数字样式。只有下表列出的内部部件开放 `data-ui-part`。宿主业务模块和插件都遵守这一约定，避免依赖组件私有类名、固定标签或节点层级。

| 组件           | `data-ui-part` 的值                                                                                                 |
| -------------- | ------------------------------------------------------------------------------------------------------------------- |
| `UiActionCard` | `action-card-content`                                                                                               |
| `UiButton`     | `button-content`、`button-leading`                                                                                  |
| `UiDialog`     | `dialog-surface`、`dialog-header`、`dialog-heading`、`dialog-title`、`dialog-close`、`dialog-body`、`dialog-footer` |
| `UiEmptyState` | `empty-state-icon`、`empty-state-glyph`、`empty-state-title`                                                        |
| `UiField`      | `field-label`                                                                                                       |
| `UiFormRow`    | `form-row-icon`、`form-row-label`、`form-row-control`                                                               |
| `UiListItem`   | `list-item-icon`、`list-item-description`、`list-item-actions`                                                      |
| `UiSection`    | `section-header`、`section-heading`、`section-trigger`                                                              |
| `UiToolbar`    | `toolbar-content`                                                                                                   |

将样式限制在自己的业务容器内。在 Vue 的 scoped 样式中可这样调整操作卡片的内容区。

```css
.app-tile :deep([data-ui-part='action-card-content']) {
	padding-inline: 12px;
}
```

`UiProgress` 使用 `label` 提供无障碍名称，`value` 取 0 到 100，省略时表示进度未知。通过 `--ui-progress-height`、`--ui-progress-track`、`--ui-progress-color` 和 `--ui-progress-transition` 调整高度、轨道、填充色和过渡。安装步骤的名称、图标和状态由市场维护。

菜单触发器用 `aria-expanded="true"` 表示已展开。使用 `data-ui-tooltip` 提供纯文字提示。提示打开时，最近的 `data-ui-tooltip-region` 容器会带上 `data-ui-tooltip-open`，关闭时移除。在该容器或带有 `data-ui-tooltip-toggle` 的触发器上监听 `ui-tooltip-open-change`，事件的 `detail` 是当前是否打开的布尔值。事件不冒泡。自动收起的工具栏据此判断是否仍需保持展开。

手势处理也可使用 `target.closest('[data-ui-part="dialog-header"]')` 判断触点。部件随内容按需渲染，例如未传入页脚插槽时没有 `dialog-footer`。若插件依赖新增的部件，需要声明提供该部件的最低宿主版本。新增业务组合控件可以自行提供样式接口，随插件交付。

## 用扩展共享版本徽标

提供方 `@example/shared-ui` 的 `package.json` 只声明浏览器入口，复用宿主注入的 Vue 和基础控件。构建时将 `vue`、`vue-i18n`、`nexus-terminal/browser`、`nexus-terminal/browser/ui` 作为外部模块，样式随组件打包并限定作用域。

```json
{
	"name": "@example/shared-ui",
	"version": "1.1.0",
	"type": "module",
	"peerDependencies": { "nexus-terminal": "~0.0.1" },
	"nexus": { "kind": "extension", "entry": { "frontend": "dist/index.js" } }
}
```

两侧编译时引用同一份类型声明，运行时由插件绑定服务。将下列契约放在提供方的 `ui-components-api.ts`，消费方通过类型导入引入声明。

```ts
import type { Component } from 'vue';
import type {} from 'nexus-terminal/browser';

export type VersionBadge = Component<{ version: string }>;

export interface UiComponentsApi {
	getVersionBadge(): VersionBadge;
}

declare module 'nexus-terminal/browser' {
	interface PluginServicesApi {
		'@example/shared-ui': { components: UiComponentsApi };
	}
}
```

提供方返回导入的组件定义。Vue 在实际挂载时创建实例。这样 Vue 不需要在组件卸载期间读取已失效的服务代理。

```ts
import type { PluginContextApi } from 'nexus-terminal/browser';
import type { UiComponentsApi } from './ui-components-api.js';
import VersionBadge from './VersionBadge.vue';

export function activate(ctx: PluginContextApi) {
	const components: UiComponentsApi = { getVersionBadge: () => VersionBadge };
	ctx.provide('components', components);
	ctx.self.readiness.set({ state: 'ready' });
}
```

消费者在自己的清单中声明 `nexus.dependsOn`。如果使用了 1.1.0 才提供的能力，将范围设为 `^1.1.0`。

```json
{
	"nexus": {
		"kind": "application",
		"entry": { "frontend": "dist/index.js" },
		"dependsOn": { "@example/shared-ui": "^1.1.0" }
	}
}
```

在消费者的 `activate` 内登记绑定。应用入口仍在激活期间通过 `ctx.contribute` 登记。视图通过 `shallowRef` 读取组件，保留自己的筛选、输入和选择状态。

```ts
import { nextTick, shallowRef } from 'vue';
import type { VersionBadge } from '@example/shared-ui/ui-components-api';

const badge = shallowRef<VersionBadge>();

ctx.use({ ui: ['@example/shared-ui', 'components'] }, (scope) => {
	badge.value = scope.plugin.ui.getVersionBadge();
	scope.onDispose(async () => {
		badge.value = undefined;
		await nextTick();
	});
});
```

在持有上述引用的模板内使用 `<component v-if="badge" :is="badge" :version="version" />`。依赖服务只有在提供方激活、版本匹配且就绪后才会绑定。延迟读取应在等待后检查 `scope.signal`。停用或升级时释放监听器、视图引用和异步任务，避免在模块全局缓存组件或服务代理。若外层窗口因依赖不可用而被宿主收回，需要保留的数据应归业务模块持有。

## 升级与验证

- 已经使用的组件保持契约兼容时，只需升级共享扩展。若新增组件依赖新的本体导出，提供方须同时提高 `peerDependencies.nexus-terminal` 下限。
- 修改必填属性、移除服务等不兼容变更时，提升扩展主版本，更新消费者的类型、清单和测试。市场计划应在执行前检查所有受影响消费者。一个浏览器运行时按插件 ID 持有一个版本。
- 组件扩展和业务插件共享页面权限，只安装可信来源的包。共享扩展失效会影响所有声明它的消费者，因此登录、市场和恢复界面不能依赖它才能打开。

[集成测试](../tests/integration/frontend/shared-ui.test.ts) 使用真实的浏览器插件运行时与 Vue 渲染器，注入两份内存入口，验证兼容版本替换、卸载、停用、版本不匹配和重新启用。测试覆盖服务绑定与组件生命周期。仓库下载、安装计划和窗口状态恢复需要单独验证。

```sh
pnpm exec vitest run --config tests/vitest.config.ts tests/integration/frontend/shared-ui.test.ts
```
