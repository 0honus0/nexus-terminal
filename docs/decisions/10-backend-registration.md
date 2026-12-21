# H10 后端 HTTP、SQLite 与内置插件注册试点

2026-12-21 · 路由和数据库约定生效。宿主逐项登记由 [H12](12-plugin-registration.md) 替代。系统服务与插件存储见 [H11](11-backend-layers.md)。

## 背景

宿主入口曾逐项处理数据库连接、设置建表、路由和初始发布。设置恢复还需要导入插件存储包才能检查通用 SQLite 表约束。试点目标是仅提供 HTTP 和 SQLite，就能独立注册并使用设置模块。

## 实现边界

试点曾由宿主逐项登记应用，以验证独立上下文和数据库初始化。新增应用仍需修改装配代码，因此 [H12](12-plugin-registration.md) 将登记移到各应用入口。每次运行通过[加载器](../../backend/internal/plugin/loader/loader.go) 为各插件绑定独立的 [AppContext](../../backend/internal/hostapi/context.go)。

内置插件与外部插件共用 `/api/plugins/{pluginID}/…`。宿主把 ID 编码成一个路径段，绑定受保护的路由组。内置模块只能声明相对路径和子分组。设置的 `/preferences`、`/pins` 与 `/layout` 同级。外部插件仍通过运行时分发，不取得宿主上下文。匿名登录资源另行登记并动态校验访问范围。

- [HTTP](../../backend/internal/infra/httpserver/router.go) 复用 Go 标准路由模式。模块取得的路由组默认受保护。宿主提供登录校验和公开路由入口。统一匹配可在启动阶段发现公开路由与受保护路由的冲突。
- [SQLite](../../backend/internal/infra/sqlite/database.go) 管理单连接池、WAL、外键和初始化事务。初始化回调按模块 ID 登记。该作用域仅标记初始化归属，外部插件数据仍由运行时隔离。Bun 和已有 `database/sql` 调用共享连接池。建表回调只使用传入的事务，恢复操作通过 `.Conn(tx)` 复用调用方的事务。保留 SQLite 表约束和通用替换检查。
- [设置](../../backend/internal/app/settings/module.go) 自行登记表和路由。设置自行接入初始偏好与提交后的修订，状态中心负责转发。回调按写入顺序同步运行，不能重入设置写入或在回调内解绑。桌面布局继续按 [H03](03-settings.md) 单独读写。

## 取舍与复审

保留标准 HTTP 处理函数签名，避免业务依赖路由框架的请求类型。静态资源支持预压缩文件、按原始字节处理范围请求和条件请求。替换实现时需要保留上述行为以及 JSON 严格校验和错误格式。

复审入口包括[路由冲突与访问范围](../../backend/internal/infra/httpserver/router_test.go)、[初始化顺序与回滚](../../backend/internal/infra/sqlite/database_test.go)、[独立实例与订阅解绑](../../backend/internal/app/settings/module_test.go)、[备份并发与回滚](../../backend/internal/app/settings/restore_test.go)和[启动顺序](../../backend/internal/plugin/loader/loader_test.go)。
