# 本体与插件架构

## 本体

浏览器端使用 Vue 管理登录页、桌面、窗口和应用贡献。Node.js 端管理认证会话、HTTP、WebSocket、状态分发、日志、加密和数据备份。插件通过 Kysely 操作所属作用域内的 SQLite 表。

本体提供 `nexus-terminal/browser`、`nexus-terminal/browser/ui` 和 `nexus-terminal/node` 三个 SDK 入口。SDK 压缩包与本体同版本发布，浏览器运行时由宿主提供 Vue、Vue I18n 和公共 UI。 [本体发布](https://github.com/0honus0/nexus-terminal/releases)

公共 `UiCard` 支持用 `description` 属性显示文字。需要在描述中分别排布连接类型和地址等信息时，可使用 `description` 插槽。此时 `description` 属性可提供完整文本作为描述区域的悬停提示。

公共 `UiFormRow` 的 `--ui-form-label-basis` 和 `--ui-form-control-width` 可在表单行上设置，分别控制标签的弹性基准和控件宽度。单行布局可以将标签的弹性基准设为 `0%`。

## 插件

插件的清单声明浏览器和后端入口，以及所需的插件版本。应用可向桌面和窗口贡献界面，认证插件可登记登录方式，扩展可提供其他插件调用的服务。市场按清单规划依赖安装和更新。

使用整页跳转的登录方式可在浏览器贡献中提供 `resume`。本体在 `/login/<方式 ID>/callback` 加载公开插件，再调用对应登录方式处理回跳参数。插件建立服务端会话后调用 `onComplete`，本体刷新会话并在当前页面打开桌面。

插件在 `activate` 中登记能力，通过 `ctx.provide` 暴露服务，通过 `ctx.use` 在依赖作用域中获取服务。停用时宿主撤销插件实例的能力和贡献，窗口关闭时释放视图资源。浏览器插件共享页面运行环境，Node 插件运行于宿主信任的执行环境。

必需依赖停用或卸载时，本体暂停受影响应用的桌面、工具栏和窗口入口。已打开窗口释放视图资源并显示依赖恢复操作。已安装清单仍保留应用的启用设置，依赖恢复后自动恢复入口。

插件可为 HTTP 流路由声明 `body: 'multipart'`。宿主检查带 boundary 的 `multipart/form-data`，保留原始 `Content-Type` 和请求体流，并用请求取消信号管理传输。各插件负责表单字段、文件数量及大小校验。

HTTP JSON 路由可用 `maxJsonBodyBytes` 指定该请求体的字节上限。默认额度为 2 MiB。

独立浏览器产物目录内与入口同层的 `*.wasm.worker.mjs` 可通过同源模块 Worker 编译 WebAssembly。Worker 的网络请求和动态脚本加载仍受限制，配套资源由插件浏览器入口从本包读取。

## 主题插件

浏览器插件在 `activate` 中通过 `ctx.contribute({ themes })` 注册主题。`nexus-terminal/browser/ui` 导出 `UiTheme` 和 `UiThemeTokens`。每项主题包含插件内唯一 `id`、名称、`light` 或 `dark` 模式，以及需要覆盖的 `--ui-*` 变量。名称也可由接收当前语言的函数返回，变量值沿用对应 CSS 属性的语法。

| 外观     | 变量                                                                                                                                      |
| -------- | ----------------------------------------------------------------------------------------------------------------------------------------- |
| 全局配色 | `--ui-background`、`--ui-surface`、`--ui-text`、`--ui-muted`、`--ui-border`、`--ui-primary`、`--ui-primary-hover`、`--ui-primary-text`    |
| 桌面壁纸 | `--ui-wallpaper-silk`、`--ui-wallpaper-grid`、`--ui-wallpaper-dunes`、`--ui-wallpaper-minimal`。逐个覆盖可保留用户的壁纸选择。            |
| 窗口外观 | `--ui-window-header`、`--ui-window-radius`。圆角用于非全屏窗口。                                                                          |
| 公共控件 | `--ui-control-radius`、`--ui-card-radius`、`--ui-section-radius`、`--ui-dialog-radius`、`--ui-dialog-overlay`。组件可按用途设定局部外观。 |
| 按钮提示 | `--ui-tooltip-background`、`--ui-tooltip-border`、`--ui-tooltip-text`                                                                     |

用户在「设置 → 外观 → 主题来源」选择预设。本体保存选择、应用覆盖，并在插件停用后回退到内置主题。窗口和弹窗标题栏高度、桌面壁纸选择及减少动态效果仍由本体设置管理。主题通过变量调整外观，焦点、窗口交互和弹层结构由宿主组件管理。

需要实时编辑的主题可在覆盖值中使用 `var()` 引用插件自己的 CSS 变量。变量名使用插件专用前缀，相关样式随插件实例释放。浅色和深色可分别注册，用户在同一入口选择。
