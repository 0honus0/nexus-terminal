# 浏览器插件如何共享界面组件

今天从 `nexus-terminal/browser/ui` 静态导入的新名字，必须先由运行中的本体导出。页面的 [import map](../src/app/browser/plugin-imports.ts) 只在首次加载时登记模块。直接增加一行 SDK 类型导出无法给旧宿主补上运行时代码。

新增组件可以随插件交付。下面给出基于现有契约的建议。示例包名用于说明，未发布到市场。

## 放在哪里

| 需要的能力                                                       | 交付位置                                                                                            | 更新范围                             |
| ---------------------------------------------------------------- | --------------------------------------------------------------------------------------------------- | ------------------------------------ |
| 登录、桌面、市场和故障恢复都要用的控件                           | 保留本体已有 `UiButton`、`UiInput`、`UiSelect`、`UiDialog` 等，主题变量、焦点、弹层和通知由本体管理 | 变更宿主能力时更新本体               |
| 多个插件共同使用的组合控件，如版本徽标、筛选面板、响应式列表详情 | 纯浏览器扩展，依赖方声明最低可用组件版本                                                            | 升级共享扩展，按需升级消费者         |
| 单个业务的特殊界面，如备份恢复预览和日志详情                     | 所属模块私有组件                                                                                    | 随所属模块更新。内置应用仍随本体发布 |

本体的启动和恢复路径应能在零插件环境下工作。保留浏览器 SDK 已有导出。新控件先在使用处开发，出现多个消费者或需要单独发布时再提取。这样无需每个小部件安装一个插件。

## 用扩展共享版本徽标

提供方 `@example/shared-ui` 的 `package.json` 只声明浏览器入口，复用宿主注入的 Vue 和基础控件。构建时将 `vue`、`vue-i18n`、`nexus-terminal/browser`、`nexus-terminal/browser/ui` 作为外部模块，样式随组件打包并限定作用域。

```json
{
	"name": "@example/shared-ui",
	"version": "1.1.0",
	"type": "module",
	"peerDependencies": { "nexus-terminal": ">=0.0.2" },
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
