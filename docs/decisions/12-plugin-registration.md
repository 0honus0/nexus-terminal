# H12 双端插件自主登记与能力边界

生效 · 2026-12-21。替代 [H09](09-source-layout.md) 的浏览器分层、[H10](10-backend-registration.md) 的宿主逐项登记和 [H11](11-backend-layers.md) 中市场持有安装快照的安排。延续 [H02](02-state.md) 的单一状态来源与 [H07](07-extensions.md) 的扩展登记和自动备份。

安装清单归属已由 [H13](13-installation-provider.md) 替代。市场常驻并登记安装数据接口。

## 背景

逐项装配让宿主知道每个应用的实现和启动顺序。市场同时管理仓库、已安装实例、匿名资源和登录来源时，移除市场也会影响既有插件。浏览器根视图直接装配每个应用同样会造成反向依赖。

## 登记和加载

后端和浏览器各自维护生命周期。后端的边界是宿主进程、已受理的后台工作和安装事务，浏览器的边界是应用、登录会话和当前挂载的视图。两端通过清单修订、入口和运行快照对齐状态。重连不重复启动当前会话，页面关闭不取消服务端已受理的写入。

- [后端入口](../../backend/modules.go) 装配认证、状态与插件加载器。编译进本体的包在自己的 `module.go` 调用 [builtin.Register](../../backend/internal/plugin/builtin/register.go)，只登记身份与构造函数。Go 只初始化链接进程序的包。[构建脚本](../../scripts/link-builtins.mjs) 发现约定目录并生成匿名导入，不维护业务 ID、实例、启用状态或启动顺序。禁止在宿主或加载器中手写应用清单。
- 每次运行由[加载器](../../backend/internal/plugin/loader/loader.go) 创建实例，在同一[登记服务](../../backend/internal/plugin/registry/module.go) 预留身份。内置插件通过独立的 [AppContext](../../backend/internal/hostapi/context.go) 自行登记路由、建表函数和能力。校验路由后统一初始化 SQLite。登记服务准备已安装包，启动链接的实例，绑定登录来源，激活并发布运行状态。任一步失败都要释放待激活资源和已经启动的实例。关闭时先向所有已启动的生产者调用可选的 `BeginShutdown`，停止接单并取消下载等可中断工作。全部通知完毕后再调用可选的 `Drain`。此时登记服务仍可用，已返回 202 的恢复任务即使正在排队也能继续获取变更锁。等待结束后关闭变更入口，等在途事务提交或回滚，再撤销实例并逆序调用 `Close` 释放资源。
- 内置代码随本体升级。外部代码通过包清单、静态入口或原生 ABI 接入，可单独安装、停用与更新。两类共用身份冲突检查、受保护的插件路径和运行状态来源。外部插件使用绑定实例的 SDK，不能获取宿主数据库、公共路由登记器或应用上下文。安装清单只包含已安装包。
- [浏览器加载器](../../frontend/plugin/loader/plugin-loader-api.ts) 自动发现各应用的 `module-api.ts`，调用其登记函数。每个 [Application](../../frontend/bootstrap/application.ts) 独立管理文案、启动、会话和卸载。[桌面入口](../../frontend/desktop/applications/applications-api.ts) 并行加载视图，按声明顺序预留磁贴位置。每项就绪时只在当前桌面作用域内绑定。外部入口由 [PluginSession](../../frontend/plugin/registry/plugin-session-api.ts) 根据匿名或登录后的登记信息加载。注销释放会话作用域，状态连接重建保留当前会话。桌面和市场都读取运行时的 `statuses`。

- 浏览器应用只在 `AppModule.id` 声明一次身份。桌面按 `desktop.order` 排序，使用 `desktop.load` 加载代码并派生 `builtin:<id>`。桌面核心独立启动。慢请求保留到返回，加载失败时只重试该应用，成功的代码沿用。视图绑定全部完成后才登记该项。每个模块的会话钩子和每次桌面绑定有独立作用域，失败只释放对应资源并记录模块 ID。应用启动阶段的失败仍触发整次启动回滚。

## 实例能力注入

内置应用直接使用运行时交付的能力，不声明能力清单，也不按应用 ID 配置权限。装配层负责提供服务实例，运行时负责绑定调用者。应用不创建宿主客户端，不向公开方法传入自己的身份，也不从全局对象取得其他实例。外部包声明的直接依赖、版本约束、登录检查与私有存储隔离继续保留。

- Go 的 [AppContext](../../backend/internal/hostapi/context.go) 只组合契约。[Runtime.Bind](../../backend/internal/plugin/runtime/bind.go) 绑定相对 HTTP 和 WS 路由、状态主题、日志来源、私有存储与 RPC 调用方。Go 内置代码直接调用进程内接口，外部包通过 SDK 和原生回调进入相同的服务。内置应用可通过 `ctx.Host` 使用 ORM、出站 HTTP、登记服务、运行观察和事务快照。这些进程内能力不进入外部 ABI。RPC 只调度已激活的原生服务，登记阶段和内置 `Init` 不假设已有可用提供方。
- HTTP 请求、响应与路由适配归 [httpserver](../../backend/internal/infra/httpserver/handlers.go)。SQLite 作用域、连接池、建表回调与替换检查归 [sqlite](../../backend/internal/infra/sqlite/)。各模块的 `api` 子包只放被其他模块使用的契约。路由、表结构、错误翻译和恢复事务仍由业务所有者决定。新增同类应用无需编辑 `hostapi` 或运行时。
- 浏览器内置应用使用 [BuiltinContext](../../frontend/hostapi/app-api.ts)，与外部插件共用 [PluginApp](../../frontend/plugin/runtime/plugin-app.ts) 客户端。通过 `ctx.app` 请求相对路径、订阅主题、输出日志和管理窗口，通过 `ctx.host` 使用偏好、认证等宿主服务。`ctx.use` 在提供方就绪时交付服务，撤销时释放绑定。内置应用无需声明服务依赖。完整上下文留在 `bootstrap`。系统文案不占用插件 ID。桌面键使用完整模块 ID，避免不同作用域中的同名应用冲突。
- 内置和原生实例都通过同一套存储规则自动进入备份。登记服务为备份提供独立的数据所有者快照，HTTP 安装清单仍只列已安装包。专用表由所有者在登记阶段调用 `ctx.Host.Documents.Register`，存储模块绑定实例身份并固定加锁顺序。同一所有者可以同时包含专用文档和私有记录。恢复前核对引用范围，升级若移除仍有持久引用的依赖，事务回滚并保留原版本。

## 能力与数据

- [系统上下文](../../backend/internal/system/module/context.go) 按 `Auth`、`State` 等能力分组。登录声明和回调契约归 [auth/login](../../backend/internal/system/auth/login/method.go)，登记服务通过接口访问认证，原生运行时仅使用会话能力。内置应用使用发布接口，主题撤销由宿主管理。
- 按 [H13](13-installation-provider.md)，市场从同一快照提供清单和 `marketplace.inventory` 修订。修订包含安装事实、启动错误和依赖阻塞，能识别同版本重试后故障消失。浏览器同时跟踪读取期间的通知变化，即使停用后再启用回到了同一修订，也会丢弃落后的中间快照并补读。响应已包含最新修订时无需补读。市场任务和桌面贡献都不触发自动补读。就绪变化通过 `plugin.runtime` 发布，不引起清单全量重读。

- 应用之间只通过公开契约交换能力。设置在后端登记[专用表数据源](../../backend/internal/plugin/store/api/documents.go)，备份按提供方 ID 排序，在同一事务内完成替换，提交成功后才通知。插件存储、密钥和引用自动参与备份。通过注入的存储接口校验引用、遍历记录、检查恢复目标并执行事务内替换，卸载也通过存储接口处理引用保护。浏览器设置插件登记[偏好读写实现](../../frontend/app/settings/preferences-provider.ts)，系统偏好服务负责修订、保存队列与订阅。桌面不拼接设置插件路径。
- 原先支持无市场启动，已由 [H13](13-installation-provider.md) 替代。市场持有安装表、启用意图和保留数据，登记服务维护实例激活和运行状态。
- 首版使用新表直接初始化，不识别、迁移或读取旧版安装记录。启动清理以当前登记为准，重建时使用新的数据目录。
- 浏览器的 `infra` 只提供技术能力，`system` 持有账号、偏好、布局契约和状态等服务。`desktop`、`ui`、`plugin` 按职责提供公开 API。只有构建时发现入口可以指向应用的登记文件。应用不得导入其他应用实现，系统和运行时不得反向引用装配层。

## 代价与复审

新增或移除内置 Go 包需要重新生成链接并编译。前端要重新构建。独立发布的功能走外部 SDK。登记阶段只注册路由、初始化回调和数据源，禁止依赖包初始化的先后次序。应用级与会话级资源分别清理。检查新插件能否只改自身，通过 [Go 加载测试](../../backend/internal/plugin/loader/loader_test.go)、[市场安装与关停测试](../../backend/internal/app/marketplace/service_test.go)、[前端生命周期测试](../../tests/integration/frontend/application.test.ts)、[清单同步测试](../../tests/integration/frontend/inventory.test.ts)、[模块边界测试](../../tests/unit/tooling/module-boundaries.test.ts)、[桌面浏览器回归](../../tests/browser/plugin-host.spec.ts) 和 [宿主集成测试](../../backend/integration/) 验证。
