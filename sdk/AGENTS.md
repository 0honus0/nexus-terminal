# 插件 SDK 契约

与[仓库规则](../AGENTS.md)共同使用。浏览器 SDK 遵守 [frontend/AGENTS.md](../frontend/AGENTS.md)。

本端复审依据见 [H01](../docs/decisions/01-runtime.md)、[H02](../docs/decisions/02-state.md)。按仓库规则同步记录后续决策。 HTTP 正文收发、取消和插件并发边界见 [H08](../docs/decisions/08-http-streams.md)。

- `browser` 维护 `nexus-terminal/browser` 和 `nexus-terminal/browser/ui` 公开入口。只从前端模块的公开 API 或类型文件显式导出。交付时验证独立消费方安装、编译和运行，见 [H09](../docs/decisions/09-source-layout.md)。
- `native` 的 C ABI、`go` 和 `rust` 绑定只提供通用能力。本体需要的扩展由 SDK 定义接口，插件按清单注册。禁止在 SDK 中引入具体插件、私有字段和业务方法。登录与存储见 [H07](../docs/decisions/07-extensions.md)。
- 公开枚举和错误码由对应契约统一定义。绑定按契约映射取值和含义，调用方使用公开常量。浏览器综合状态只由浏览器 SDK 导出。
- 只在当前原生同步入口的调用线程回调宿主。后台线程与额外的 Go 协程不共享回调作用域。见 [H13](../docs/decisions/13-installation-provider.md)。
- 变更 ABI 时同步核对宿主加载器、两端绑定、调用方、示例和文档。明确缓冲区所有权、回调有效期、取消和错误返回，并用实际构建的插件验证加载与停用。
- 修改官方插件时同时读取插件仓库的 Rust 规则。跨仓库验证使用本次构建的 SDK 和插件包，核对清单、版本及依赖声明。
