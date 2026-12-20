# Nexus Rust SDK

本 SDK 面向受信任的原生 HTTP 后端。它封装 [Nexus C ABI v1](../native/nexus.h)，在 `cdylib` 中导出 `nexus_plugin_init`。可参考[文件管理器](../../../plugin/plugins/file-manager/README.md)的构建、打包与测试方法。

在插件 Cargo.toml 中设置 `crate-type = ["cdylib"]` 并依赖此目录的 `nexus-plugin` 和 `serde_json`。插件通过一个函数处理 HTTP 请求。

```rust
use nexus_plugin::{export_http, Host, Request, Response, NOT_FOUND};
use serde_json::json;

export_http!("@example/info", handle);

fn handle(_host: &dyn Host, req: Request) -> Response {
    match (req.method.as_str(), req.path.as_str()) {
        ("GET", "/info") => Ok((200, json!({"version":env!("CARGO_PKG_VERSION")}))),
        _ => Err(NOT_FOUND),
    }
}
```

- 宏注册 `http.handle`，提供插件 ID、Cargo 版本和协议版本。插件 ID 和版本必须与包清单一致。
- 请求含方法、插件内路径、单值查询参数与 JSON 正文。无正文时为 null。业务错误使用 `Problem(HTTP 状态码, 稳定错误标识)`。
- 在请求回调内使用 `host.storage().get(key)`、`host.storage().set(key, &value)` 和 `host.uuid()`。存储键限 1 到 128 个 ASCII 字母、数字、下划线、点或连字符，缺失键返回 null。`storage.set`、`storage.commit` 和 `references.set` 按整个请求编码后的 JSON 计算大小，超过 1 MiB 时 SDK 在调用宿主前返回 413。ABI 缓冲区上限为 4 MiB。
- 长操作在当前回调内用 `host.request().cancelled()` 检查请求状态。请求已取消、查询失败或返回格式有误时，停止处理并释放尚未交付的资源。
- 每个库实例串行调用处理函数。调用结束前完成所有宿主回调。SDK 按分配方释放缓冲区，关闭时清除保存的宿主回调。库映射的回收由宿主生命周期管理。
- Rust 默认展开模式下，处理函数 panic 会终止本次调用并阻止继续使用该实例。原生插件共享宿主地址空间，进程级故障仍可能导致宿主退出。

## 宿主能力

处理函数从 `&dyn Host` 借用能力。只有当前调用有效，权限、直接依赖和命名空间由宿主检查。SDK 负责封装回调名、请求和回执，业务参数和业务错误由插件解释。完整对照见[宿主回调表](../../docs/native-plugins.md#宿主回调)。

```rust
use nexus_plugin::{Host, Response};
use serde_json::json;

fn read(host: &dyn Host, provider: &str, id: &str) -> Response {
    let (status, body) = host.rpc().call(provider, "read", json!({"id": id}))?;
    if status == 200 {
        host.state().publish("items", json!({"id": id}))?;
    }
    Ok((status, body))
}
```

- `host.rpc().call` 返回 `Result<(u16, Value), Problem>`。依赖返回的 200 至 599 状态码和正文直接交给调用方，省略正文时为 null。无效状态码返回 `INVALID_RESPONSE`，回调失败通过 `Err` 返回。
- `host.storage().commit(key, &value, SecretChange { id, value: Some(text) })` 原子更新普通记录和密文，`None` 删除密文。用 `host.secret().get(id)?` 取得 `Option<String>`。`host.storage().delete(key)` 只删除普通记录。
- `host.references().get()?` 读取直接调用方的引用，`set(Value::Null)` 清理该关系，`list()?` 返回指向当前插件的值列表。存储、密文和引用的读取会区分显式 null 与缺少字段。
- `host.crypto().seal(text)?` 和 `host.crypto().open(ciphertext)?` 用于当前安装的密文。`host.auth().account()?` 仅可在已登录请求作用域读取用户名。

从旧版源码迁移时，将 `host.get/set` 移到 `host.storage()`，将 `host.cancelled()` 移到 `host.request()`。测试替身只需实现 `Host::invoke`，按[宿主回调表](../../docs/native-plugins.md#宿主回调)模拟回执。C ABI 仍为 v1。

## 多事件插件

需要流式 HTTP、WebSocket、插件间调用或生命周期回调时，改用 `export_plugin!`。同一个动态库只使用一个导出宏。SDK 处理注册与内存释放，事件处理函数按宿主约定返回完整 JSON 对象。

```rust
use nexus_plugin::{export_plugin, Host, Problem, Request, INVALID, NOT_FOUND};
use serde_json::{json, Value};

export_plugin!("@example/info", &["http.handle", "plugin.stop"], dispatch);

fn dispatch(_host: &dyn Host, method: &str, input: Value) -> Result<Value, Problem> {
    match method {
        "http.handle" => {
            let req: Request = serde_json::from_value(input).map_err(|_| INVALID)?;
            match (req.method.as_str(), req.path.as_str()) {
                ("GET", "/info") => Ok(json!({"status":200,"body":{"version":env!("CARGO_PKG_VERSION")}})),
                _ => Err(NOT_FOUND),
            }
        }
        "plugin.stop" => Ok(json!({})),
        _ => Err(NOT_FOUND),
    }
}
```

- `Request` 还提供宿主传入的 origin、登录会话标识 session、已筛选的小写 headers、Base64 编码的 data 和流式上传标识 upload。用 `host.upload().read(&req.upload)?` 读取分块，先处理已解码的 `chunk.data`，再检查 `chunk.done`。SDK 会拒绝无进展的空块。声明 `stream.handle` 的插件还会通过 upload 收到超过 1 MiB 的 JSON 正文，需在回调内读取并校验。
- HTTP 返回 stream 标识后，宿主通过 `stream.handle` 发送 read 和 close 事件。每次读取返回 Base64 编码的 data 和 done。处理完毕或关闭后释放该流。
- `ws.handle` 接收 open、message、poll 和 close 事件，按 id 跟踪连接。返回 frames 数组或 close 状态码。poll 无输出时立即返回空对象。
- `rpc.handle` 接收 method 和 input，返回 status 与 body。调用已声明依赖的公开方法使用 `host.rpc().call(id, name, args)?`，需检查返回的业务状态。
- `plugin.tick` 用于分步推进任务与清理过期状态。`plugin.stop` 用于清理插件持有的资源，跨插件调用仅允许关闭操作。绝不能在回调返回后保存或继续使用宿主句柄。

## 允许复用已关闭的动态库

默认情况下，宿主关闭插件后不会复用该库映射。能够清空全部实例状态的插件可以在宏的末尾加上 `reset = reset`。例如，上面的无状态 HTTP 示例可以使用以下声明。

```rust
export_http!("@example/info", handle, reset = reset);

fn reset() -> bool {
    true
}
```

多事件插件同样支持 `export_plugin!("@example/info", &["http.handle", "plugin.stop"], dispatch, reset = reset)`。只有显式提供该参数时，宏才导出独立的 C 符号 `int nexus_plugin_reset(void)`。ABI v1 函数表大小保持不变。

宿主排空调用，禁用旧回调并执行 `shutdown` 后，才可以调用该符号。SDK 已丢弃旧的宿主上下文。重置函数签名为 `fn() -> bool`，执行时不能调用宿主。重置可能发生在插件尚未激活、未收到 `plugin.stop` 的情况下。插件应确认工作线程和异步任务都已停止，释放连接、缓冲区、凭据及其他实例状态。只有确认下一次初始化等同于全新加载时才返回 `true`。例如，插件在静态互斥锁中毒时应尽力清理残留数据并返回 `false`。

每次关闭只允许尝试重置一次。成功时 SDK 返回 0，此后宿主可以用新的回调表重新调用 `nexus_plugin_init`。提前、重复或并发重置均返回非零值。发生处理函数 panic 导致 SDK 实例锁中毒时，关闭后仍会尝试一次清理，但即使重置函数返回 `true` 也会拒绝复用。重置函数返回 `false` 或发生 panic 时，该映射同样无法再次初始化。此处的 panic 捕获要求使用 Rust 的展开模式。

## 注册登录方式

清单声明 [登录接口](../../docs/native-plugins.md)，在 `export_plugin!` 的事件列表注册 `LOGIN_STATUS` 和 `LOGIN_HANDLE`。前者用 `LoginStatus` 读取来源并返回就绪结果，后者用 `Request` 接收当前步骤。只有完成步骤验证成功后才返回 `authenticated: true`。配置管理仍由已登录的 `http.handle` 提供。

## 在等待依赖时让出执行权

同时注册 `http.handle` 和 `http.resume` 的插件可以在一次 HTTP 请求中让宿主代为等待一次依赖调用。例如申请一个资源时，`http.handle` 返回以下内部对象。

```json
{
	"rpc": { "pluginId": "@example/resources", "method": "resource.open", "input": { "id": "…" } },
	"state": { "requestId": "…" },
	"discard": { "pluginId": "@example/resources", "method": "resource.close" }
}
```

宿主释放调用槽位，按 `plugin.call` 的依赖和请求作用域规则执行 RPC。原实例收到 `http.resume` 的 `{state, reply}`，其中 reply 是完整的 RPC 响应。处理函数须复核会话是否仍有效，接管或释放返回的资源，并给出最终 HTTP 响应。state 仅在本次请求内保留，不会发送给浏览器。调用未完成时不保证触发恢复事件，因此不要在等待前保留需要显式释放的资源。

若依赖返回成功后无法向原实例交付结果，宿主会执行可选的 discard，用成功响应的 body 作为 input。它只能调用已声明依赖的 `.close` 方法。恢复事件一旦交付，即使返回业务错误也由插件负责清理。
