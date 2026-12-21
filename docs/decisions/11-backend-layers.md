# H11 Go 宿主的基础设施、系统服务与插件存储

生效 · 2026-12-21 · 替代 [H09](09-source-layout.md) 中后端 `platform` 的职责划分，装配与安装快照归属由 [H12](12-plugin-registration.md) 更新。

## 背景

通用协议处理、账号会话、主题订阅和插件私有数据原来位于同一层。引用表又由运行时维护，导致备份与卸载依赖运行时的数据接口。旧装配方式还要求入口知道登录提供方和清理状态的回调细节。

## 职责与依赖

- [宿主入口](../../backend/host.go) 负责一次服务运行。[配置](../../backend/config.go) 校验目录和来源，[装配](../../backend/modules.go) 连接模块，[生命周期](../../backend/lifecycle.go) 校验路由、初始化数据并逆序释放资源。失败清理与正常关闭走同一条路径。
- `infra` 只依赖标准库和第三方库。[HTTP](../../backend/internal/infra/httpserver/router.go) 统一受理路由声明，HTTP 与 WebSocket 各自匹配，允许同路径分发。来源和登录策略在升级前生效。[WS](../../backend/internal/infra/ws/transport.go) 复用 coder/websocket 的升级、心跳和关闭。帧上限、慢连接处理及取消策略由协议所有者指定。
- `system` 只依赖基础设施。[auth](../../backend/internal/system/auth/module.go) 维护账号、会话及登录来源登记。[state](../../backend/internal/system/state/hub.go) 管理主题、快照、订阅与撤销。[version](../../backend/internal/system/version/version.go) 提供唯一的宿主版本。系统服务不导入插件和应用。
- [插件存储](../../backend/internal/plugin/store/storage.go) 持有记录、密钥、快照和[引用表](../../backend/internal/plugin/store/references.go)。运行时根据活动实例绑定命名空间，校验直接 RPC 调用方。卸载在调用方的事务内检查引用并清理数据。恢复沿用 [H07](07-extensions.md)，在同一事务内校验和替换数据，不触发插件回调。
- 原先市场持有已安装快照并接入登录和清理事件，导致登录依赖市场。依照 [H12](12-plugin-registration.md)，[登记服务](../../backend/internal/plugin/registry/module.go) 接入登录来源和就绪变化，市场订阅清理提示并按 [H13](13-installation-provider.md) 登记安装数据源。各模块关闭时自行撤销[运行时订阅](../../backend/internal/plugin/runtime/events.go)。

## 取舍与复审

[SQLite](../../backend/internal/infra/sqlite/database.go) 对已登记的初始化项使用同一事务，普通查询可以使用 Bun。会话摘要、密钥和大块数据使用驱动参数绑定。插件私有数据由实例身份限定，数据库初始化作用域只标识建表责任。保持一个宿主一个连接池，避免在事务内重新获取连接。

复审检查[包依赖](../../backend/architecture_test.go)、[双协议路由](../../backend/internal/infra/httpserver/router_test.go)、[失败时的逆序清理](../../backend/lifecycle_test.go)、[登录来源的有效期](../../backend/internal/system/auth/methods_test.go)、[注销与慢连接](../../backend/internal/system/state/hub_test.go)、[解绑期间的回调](../../backend/internal/plugin/runtime/events_test.go)、[直接调用方](../../backend/internal/plugin/runtime/references_test.go)、[引用回滚](../../backend/internal/plugin/store/references_test.go)及[跨宿主恢复](../../backend/integration/backup_plugins_test.go)。
