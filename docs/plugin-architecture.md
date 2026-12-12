# 本体与插件架构

## 宿主

[Host.Serve](../host.go) 接收 context 和已绑定的监听器，由调用方指定数据目录与静态文件系统。独立程序在 [cmd/nexus](../cmd/nexus/main.go) 处理环境变量和退出信号。服务启动后监听器归宿主管理。关闭时取消 HTTP 请求、停止市场任务、关闭已登记资源并释放数据库。

本体在同一个 Go 进程里装配以下模块。Go 业务模块通过具体依赖共享服务，SQLite 使用 modernc.org/sqlite。Linux 原生插件加载器使用 CGO。

| 模块                 | 职责                                                                  |
| -------------------- | --------------------------------------------------------------------- |
| internal/web         | JSON 与 problem 响应、来源校验、静态资源和缓存。JSON 请求默认限 1 MiB |
| internal/auth        | 单管理员、密码派生、登录限流、HTTP 与 WS 会话撤销                     |
| internal/state       | 认证 WebSocket、按主题订阅、重同步、慢连接回收                        |
| internal/preferences | 偏好存储、合并和发布、设置与插件备份、预览与异步恢复                  |
| internal/catalog     | 仓库、目录缓存、版本和依赖计划                                        |
| internal/assets      | 校验 tarball、临时解包、资源授权、按安装记录清理文件                  |
| internal/market      | 安装与变更队列、SQLite 事务、前端清单和操作状态发布                   |
| internal/backend     | 注册、HTTP、WebSocket、流、依赖调用、加密存储和资源回收               |
| internal/native      | Linux 共享库、C ABI、影子副本和重启清理                               |

初始契约直接建表，不在用户目录上执行历史迁移。版本常量与 package.json 由测试核对。浏览器通过 Zod 校验 HTTP 和 WebSocket 数据。Go 单元测试与真实浏览器、SDK 安装测试共同验证跨语言契约。

## 插件交付

浏览器侧提供 `nexus-terminal/browser` 和 `nexus-terminal/browser/ui` 两个 SDK 入口。运行时通过页面 import map 共享 Vue、Vue I18n、SDK 和基础 UI。共享控件可以通过已有的插件服务交付，详见[独立升级示例](ui-distribution.md)。账号、市场、设置、备份和桌面必须在空插件目录下可用。

外部插件在 `package.json` 中声明 `type: "module"`、`peerDependencies.nexus-terminal`、`nexus.kind` 和至少一个入口（`nexus.entry.frontend` 或 `nexus.entry.backend`）。插件依赖由 `nexus.dependsOn` 声明。纯浏览器包与 Linux 原生包可分别安装，原生包也可以附带浏览器入口。宿主不执行 npm 脚本。SSH、终端、文件传输、远程桌面或第三方认证由独立插件提供。

1. 仓库目录响应上限 8 MiB，超时 15 秒。预览时按来源、版本和依赖生成计划，包含受影响的消费者和阻塞原因。每个计划步骤的 `enabled` 表示提交后的启用意图。新装目标默认启用，升级或主动降级保留目标的启用状态。计划内已启用的消费者会同时启用所需依赖和配套扩展，无论复用还是更新。
2. 受理安装后由宿主管理任务和状态。下载的 tgz 使用 `package/` 前缀，要求 SHA-256、384 或 512 的 SRI 摘要。限制压缩 32 MiB、解包 128 MiB 和 4096 项。只保留清单、允许发布的浏览器资源和声明的原生库。
3. 提交前复核仓库和安装基线，批量事务提交成功后发布 `marketplace.frontends`。依赖若已从任一仓库装入相同或更高版本，在同一事务内清除过期失败记录。未完成安装通过 `POST /manager/install-plan` 的 `retry: true` 重新预览，已失效的记录返回 409。尚未写入记录的失败重试也会核对新计划中的已装版本，直接指定版本仍可主动降级。启动时根据安装记录恢复启用状态，清理未提交文件。停用保留已安装包，卸载删除包。保留数据选项记录插件版本，本体不删除浏览器本地存储。
4. Vue 插件在 `activate` 中登记贡献，通过 `ctx.provide` 暴露服务，并在 `ctx.use` 的作用域获取依赖。停用或替换时释放绑定与视图，依赖恢复后重新绑定。完整性摘要用于校验下载内容，无法证明仓库可信。插件与桌面共享页面权限。

## 后端插件的停用与卸载

[原生插件接口](native-plugins.md) 采用统一的 C ABI，官方后端使用 Rust。保留独立的 Go SDK 供第三方插件使用。更新时先在独立影子副本中验证新版本的注册信息，再排空旧实例的请求，提交安装记录后切换。停用或依赖受阻的原生插件也要验证新库，验证实例随即关闭。停用时关闭实例并保留安装包，卸载或升级完成后删除旧原件。管理员可选择保留或清除插件数据。

插件市场提供启用和停用。停用后，显式支持重置并确认清理成功的原生插件可以复用同一摘要的映射。升级和备份恢复会自动准备替换实例，按需使用第二份映射，失败时恢复原实例。进程运行期间保留已加载库的映射。有待回收的副本时，市场提示「重启 Nexus 可释放空间」。退出时由操作系统释放映射，下次启动清理旧副本。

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
