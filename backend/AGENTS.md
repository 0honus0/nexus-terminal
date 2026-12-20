# Go 宿主架构

与[仓库规则](../AGENTS.md)共同使用。具体依赖方向由 [architecture_test.go](architecture_test.go) 校验。

本端复审依据见 [H01](../docs/decisions/01-runtime.md)、[H02](../docs/decisions/02-state.md)、[H03](../docs/decisions/03-settings.md)、[H05](../docs/decisions/05-logs.md)。按仓库规则同步记录后续决策。 HTTP 正文收发、取消和插件并发边界见 [H08](../docs/decisions/08-http-streams.md)。

- 目录和测试归属见 [H09](../docs/decisions/09-source-layout.md)。实现放在 `internal/`，Go 包测试与被测包同目录。使用完整宿主、临时数据目录和插件包的集成测试归 `integration/`。不得为测试导出内部实现。
- 命令入口负责配置与信号。`backend/host.go` 构造服务并逆序释放资源。请求传递 context，已受理的后台操作由所属模块维护生命周期。公开 API 按 Go 包边界命名。
- `platform` 维护通用服务，禁止依赖上层应用或插件实现。`plugin` 管理包、实例、调用边界和资源回收，应用负责把框架错误映射成应用语义。
- 后端插件运行快照统一由 `plugin.runtime()` 生成，HTTP 和状态订阅复用同一实现。安装管理提供安装事实，浏览器实例的激活和就绪由浏览器运行时判定。
- 内部插件互信。普通 RPC 按清单的直接依赖和运行时作用域分发，不按插件名或业务方法做授权。私有存储、密钥和引用归属仍由宿主隔离。登录由启用实例注册，账号名随已登录请求提供。已安装插件的服务端存储、密钥和引用自动参与备份，禁止按包名、来源或字段增加例外。见 [H06](../docs/decisions/06-plugin-api.md) 和 [H07](../docs/decisions/07-extensions.md)。
- 插件自行解释私有存储和引用内容。宿主检查归属、格式、大小和引用范围。恢复由备份应用协调，数据所有者提供事务内的验证和读写，事务内不调用插件。
- 停用或替换实例先撤销新调用，再排空在途工作并释放资源。验证失败回滚、取消、迟到结果和重复关闭。涉及并发与资源释放时按根规则执行竞态测试。
- 使用标准库 slog 输出稳定事件标识与安全字段。HTTP 与 WebSocket 变更同步更新浏览器 Schema、Go 服务、测试和文档。
