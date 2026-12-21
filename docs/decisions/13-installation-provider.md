# H13 插件市场常驻与安装状态归属

生效 · 2026-12-21。替代 [H12](12-plugin-registration.md) 中市场可以缺席、登记服务独立提供安装清单的安排。补充 [H07](07-extensions.md) 的登录与自动备份、[H08](08-http-streams.md) 的调用约束。

## 背景

插件市场是本体常驻应用，不支持停用。原设计为无市场运行保留了单独的清单路由、主题和客户端，安装表与管理操作也分属两处。把市场实现直接引入框架又会形成反向依赖。

## 决策

- 后端市场自行登记[安装数据接口](../../backend/internal/plugin/registry/api/installations.go)，持有安装记录、启用意图、保留数据、仓库和安装尝试。提供方缺失或重复时启动失败，框架只检查接口，没有市场包名或备用实现。提供方在登记后、应用启动前即可读取已初始化的数据库。
- [登记服务](../../backend/internal/plugin/registry/module.go) 维护实例与依赖图，协调存储检查和激活。市场在调用方事务内更新安装表。运行快照切换后，市场发布自身的 `marketplace.inventory` 修订，并通过相对路径 `GET /manager/plugins` 返回同一快照的修订和安装项。浏览器市场通过 [registerInventory](../../frontend/app/marketplace/module-api.ts) 提供 SDK 读取和订阅。清单按登录会话共享，重连、迟到响应和同修订往返仍由会话处理。任务进度、运行就绪、入口变化各自独立。
- [入口路由](../../backend/internal/plugin/entries/module.go) 提供预登录清单和指定修订的资源。登记服务报告已加载实例、依赖可见性和当前资源修订。[认证模块](../../backend/internal/system/auth/login/method.go) 判断登录声明是否合法、排除重名并负责认证。一次握手只校验一次会话，退出、到期和服务关闭会撤销同一通知，后续请求重新查库。
- 下载、校验和暂存不占用变更锁。取得锁后重新读取快照并复核计划，失败释放暂存资源。关闭先停止接单、取消下载，再排空已受理的启停、卸载、清理和恢复。HTTP 强制断开后仍等待普通处理函数退出，已升级连接由接管模块关闭。原生回调必须在同步入口线程执行，工作线程不得借用后续请求。
- 专用文档按所有者、名称和所有者定义的格式版本匹配。只锁定并恢复匹配的文档，目标新增文档保持原值，来源未知、重复或版本不支持时拒绝。内置私有存储使用单独的 `linked:1` 标识，外部插件继续严格检查包版本和依赖。跨版本不自动转换未知格式。

## 代价与复审

内置应用仍独立登记，移除市场需提供等价接口。无法退出的本地处理函数会延迟关停。需要并发的原生任务应传递自有数据，在后续同步入口提交结果。核对 [安装和关停](../../backend/internal/app/marketplace/service_test.go)、[清单同步](../../tests/integration/frontend/inventory.test.ts)、[匿名资源](../../backend/internal/app/marketplace/graph_test.go)、[会话](../../backend/internal/system/auth/service_test.go)、[HTTP](../../backend/internal/infra/httpserver/server_test.go)、[原生回调](../../backend/internal/plugin/native/loader_linux_test.go) 和 [恢复](../../backend/internal/app/backup/transfer_test.go)。
