# 本体与插件架构

## 本体

浏览器端使用 Vue 管理登录页、桌面、窗口和应用贡献。Node.js 端管理认证会话、HTTP、WebSocket、状态分发、日志、加密和数据备份。插件通过 Kysely 操作所属作用域内的 SQLite 表。

本体提供 `nexus-terminal/browser`、`nexus-terminal/browser/ui` 和 `nexus-terminal/node` 三个 SDK 入口。SDK 压缩包与本体同版本发布，浏览器运行时由宿主提供 Vue、Vue I18n 和公共 UI。 [本体发布](https://github.com/0honus0/nexus-terminal/releases)

## 插件

插件的清单声明浏览器和后端入口，以及所需的插件版本。应用可向桌面和窗口贡献界面，认证插件可登记登录方式，扩展可提供其他插件调用的服务。市场按清单规划依赖安装和更新。

使用整页跳转的登录方式可在浏览器贡献中提供 `resume`。本体在 `/login/<方式 ID>/callback` 加载公开插件，再调用对应登录方式处理回跳参数。插件建立服务端会话后调用 `onComplete`，本体刷新会话并在当前页面打开桌面。

插件在 `activate` 中登记能力，通过 `ctx.provide` 暴露服务，通过 `ctx.use` 在依赖作用域中获取服务。停用时宿主撤销插件实例的能力和贡献，窗口关闭时释放视图资源。浏览器插件共享页面运行环境，Node 插件运行于宿主信任的执行环境。

必需依赖停用或卸载时，本体暂停受影响应用的桌面、工具栏和窗口入口。已打开窗口释放视图资源并显示依赖恢复操作。已安装清单仍保留应用的启用设置，依赖恢复后自动恢复入口。

插件可为 HTTP 流路由声明 `body: 'multipart'`。宿主检查带 boundary 的 `multipart/form-data`，保留原始 `Content-Type` 和请求体流，并用请求取消信号管理传输。各插件负责表单字段、文件数量及大小校验。

独立浏览器产物目录内与入口同层的 `*.wasm.worker.mjs` 可通过同源模块 Worker 编译 WebAssembly。Worker 的网络请求和动态脚本加载仍受限制，配套资源由插件浏览器入口从本包读取。
