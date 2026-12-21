# Go 宿主架构

与[仓库规则](../AGENTS.md)共同使用。插件登记和能力边界见 [H12](../docs/decisions/12-plugin-registration.md)，路由与数据库约定见 [H10](../docs/decisions/10-backend-registration.md)，系统服务和存储见 [H11](../docs/decisions/11-backend-layers.md)。具体依赖方向由 [architecture_test.go](architecture_test.go) 校验。

本端复审依据见 [H01](../docs/decisions/01-runtime.md)、[H02](../docs/decisions/02-state.md)、[H03](../docs/decisions/03-settings.md)、[H05](../docs/decisions/05-logs.md)。按仓库规则同步记录后续决策。 HTTP 正文收发、取消和插件并发边界见 [H08](../docs/decisions/08-http-streams.md)。

- 目录和测试归属见 [H09](../docs/decisions/09-source-layout.md)。实现放在 `internal/`，Go 包测试与被测包同目录。使用完整宿主、临时数据目录和插件包的集成测试归 `integration/`。不得为测试导出内部实现。
- 命令入口负责配置与信号。`host.go` 控制入口，`modules.go` 装配模块，`lifecycle.go` 负责校验、启动和逆序释放。请求传递 context，已受理的后台操作由所属模块维护生命周期。公开 API 按 Go 包边界命名。
- 内置插件在自己的 `internal/app/<name>/module.go` 中通过 `builtin.Register` 登记身份和构造函数。增删包执行 `go generate ./backend`，提交自动生成的匿名导入。只有 `plugin/loader/linked_gen.go` 能链接应用包，禁止手工编辑或添加应用清单。宿主只调用 `loader.Register`。登记阶段只声明路由、数据库初始化与能力。实例资源由启动和关闭钩子管理。生产者在 `BeginShutdown` 停止接单并通知取消，禁止在此等待。已受理工作还需要登记服务时在 `Drain` 等待，包含排队中的工作。`Close` 负责资源释放，也要支持启动回滚时直接调用。
- 系统上下文按 `Auth`、`State` 等能力分组，登录契约放在 `system/auth/login`，消费方仅依赖所需接口。每个内置插件取得 Runtime 绑定的独立 `hostapi.AppContext`，直接使用已注入的能力，不增加权限声明。应用只引用契约，禁止导入路由、数据库、运行时或登记服务的实现。跨模块公共类型放到所属模块的 `api` 子包，`hostapi` 只组合上下文。模块只写相对路径，不拼接插件前缀、编码 ID 或按完整路径判断业务。公开入口由系统服务登记。应用之间禁止引用实现，私有记录、密钥和引用自动参与备份。专用表通过 `Host.Documents.Register` 登记，所有者由 Runtime 绑定。
- 设置的基础读写只需要 HTTP 和 SQLite。初始化与恢复复用传入的事务。模块自行接入可选的状态发布与归档能力，无订阅时仍能运行。
- `infra/httpserver`、`infra/ws`、`infra/sqlite` 只维护技术能力。HTTP 和 WS 分别注册，统一执行来源和会话策略。`system/auth`、`system/state`、`system/version` 不依赖应用或插件。业务消息、背压和取消语义留在使用方。
- 认证、插件存储和设置自行登记建表回调。普通查询优先使用 Bun，凭据、摘要和大块数据保留驱动参数绑定。插件记录、密钥、快照与引用 SQL 归 `plugin/store`。运行时按当前实例绑定命名空间并校验直接调用方。备份和卸载在原事务内调用存储接口。
- 登录来源和运行时订阅由消费模块登记，失败或关闭时撤销。禁止持有运行时锁调用订阅方，回调不得同步解绑自身。
- 按 [H13](../docs/decisions/13-installation-provider.md)，常驻市场注册安装数据接口，管理安装表、保留数据、清单 HTTP 与自身的 `marketplace.inventory` 主题。禁止在框架中硬编码市场身份或提供无市场回退。`plugin/registry` 负责实例、依赖图和变更事务，下载在锁外暂存，提交前复核当前快照。`plugin/entries` 只适配浏览器入口与静态资源。登录方法校验和消歧归 `system/auth/login`。
- 内部插件互信。内置应用可调用已激活的公开 RPC，外部包按清单的直接依赖和运行时作用域分发，不按插件名或业务方法做授权。私有存储、密钥和引用归属仍由宿主隔离。登录由启用实例注册，账号名随已登录请求提供。已安装插件的服务端存储、密钥和引用自动参与备份，禁止按包名、来源或字段增加例外。见 [H06](../docs/decisions/06-plugin-api.md) 和 [H07](../docs/decisions/07-extensions.md)。
- 插件自行解释私有存储和引用内容。宿主检查归属、格式、大小和引用范围。恢复由备份应用协调，专用文档由所有者声明独立格式版本，按身份匹配并保留目标新增数据。数据所有者提供事务内的验证和读写，事务内不调用插件。
- 停用或替换实例先撤销新调用，再排空在途工作并释放资源。验证失败回滚、取消、迟到结果和重复关闭。涉及并发与资源释放时按根规则执行竞态测试。
- 使用标准库 slog 输出稳定事件标识与安全字段。HTTP 与 WebSocket 变更同步更新浏览器 Schema、Go 服务、测试和文档。
