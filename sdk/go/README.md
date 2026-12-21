# Go 原生插件 SDK

第三方 Go 插件可使用独立 Go 模块，依赖本目录并通过 `replace` 指向本地源码。官方原生后端使用 [Rust SDK](../rust/README.md)。SDK 引用相邻的 [ABI 1 头文件](../native/nexus.h)，插件和 SDK 都与宿主模块分开编译。

插件使用 `package main`、空的 `main()` 和 `//go:embed package.json`。在 `init()` 中调用一次 `nexus.RegisterHTTP(manifest, handle)`，再以 `CGO_ENABLED=1 go build -buildmode=c-shared` 生成动态库。注册响应从清单读取插件标识和版本，声明 `http.handle`。

- `handle(nexus.Storage, nexus.Request) nexus.Response` 同步处理一次请求。路径已去掉插件前缀。请求体为 JSON 对象或空值，数字按 `float64` 解码。响应使用 HTTP 状态和可序列化的正文，错误通过 `nexus.Problem(status, code)` 返回稳定标识。二进制响应使用 `Response.Data`，非 nil 的空切片表示零字节正文。
- `Storage.Get(key)` 读取当前插件的 JSON 数据，缺失时宿主返回显式的 `null`，SDK 将其解码为 `nil`。回执中缺少 `value` 字段时返回错误。`Storage.Set(key, value)` 覆盖写入。键限 1 至 128 个 ASCII 字母、数字、点、下划线和连字符。单次存储请求包含键和值的 JSON 总计最多 1 MiB。`storage.set`、`storage.commit` 和 `references.set` 超过此上限时，SDK 在调用宿主前返回错误。
- 同一实例串行处理调用。存储能力只在当前处理函数运行期间有效，禁止留给后台协程继续使用。SDK 在请求结束时收回存储能力，并按 ABI 约定向分配方归还缓冲区。

共享库含独立 Go 运行时，与宿主共享进程权限。只安装可信来源的代码。停用后宿主撤销调用能力，已映射的共享库需在进程重启后才能彻底释放。

## 宿主能力

用处理函数收到的 `store nexus.Storage` 作为首个参数。所有能力只在当前调用期间有效，宿主仍会检查授权和直接依赖。完整对照见[宿主回调表](../../docs/native-plugins.md#宿主回调)。

```go
func read(store nexus.Storage, provider, id string) nexus.Response {
    reply := nexus.Call(store, provider, "read", map[string]string{"id": id})
    if reply.Status == 200 {
        if err := nexus.Publish(store, "items", map[string]string{"id": id}); err != nil {
            return nexus.Problem(500, "HTTP_INTERNAL_ERROR")
        }
    }
    return reply
}
```

- `nexus.Commit(store, key, value, nexus.SecretChange{ID: id, Value: &text})` 原子更新普通记录和密文。传入 nil 指针删除密文。`nexus.GetSecret(store, id)` 返回 `(*string, error)`，缺失为 `nil, nil`。`nexus.Delete(store, key)` 只删除普通记录。
- `nexus.GetReferences(store)`、`nexus.SetReferences(store, value)` 读写直接调用方的引用，传入 nil 清理。`nexus.ListReferences(store)` 返回指向当前插件的值列表。
- `nexus.UUID(store)` 生成标识。`nexus.Cancelled(store)` 在请求取消、查询失败或回执异常时返回 true。
- `nexus.Seal(store, text)`、`nexus.Open(store, ciphertext)` 操作当前安装的密文。`nexus.Account(store)` 仅可在已登录请求作用域读取用户名。

## 其他入口

仅提供内部服务时用 `RegisterHTTP(manifest, nil)` 声明身份，并用 `RegisterRPC` 接收依赖调用。调用方在插件清单中声明直接依赖，通过 `nexus.Call(store, pluginID, method, input)` 获取响应。依赖未运行或访问被拒绝时返回 503。底层回调入口为 `nexus.Host(store, method, input, output)`，测试替身可以实现同签名的 `Host(method string, input, output any) error` 方法。

- 在清单声明 [登录接口](../../docs/native-plugins.md)，用 `nexus.RegisterLogin(ready, handle)` 注册来源就绪检查和登录处理。重定向登录插件在开始步骤中用 `Response.ChallengeID` 返回独立的 32 字节随机值，按无填充 base64url 编码。浏览器完成时提交同一个 `challengeId`。宿主用它选择挑战并在转发前移除此字段。插件自行校验协议参数，仅在完成步骤通过后设置 `Response.Authenticated`。
- `RegisterWS` 处理 open、message、poll、close，通过 `SocketResponse` 返回有序帧和可选关闭码。空轮询且不关闭时可用 `PollAfterMS` 建议下次轮询间隔。宿主将正数限制在 4 至 1000 毫秒，零值沿用默认退避。
- [HTTP 收发](../../docs/http-streams.md)使用 `req.Reader()` 和 `Response{Stream: source}`。响应源实现 io.ReadCloser，SDK 自动注册并负责关闭。二进制 RPC 使用 `CallStream`、`RPCInput`、`RPCOutput`。Linux 异步输入使用 `TakeInput`。HTTP 或 RPC 处理函数可返回 `Response{Pending: job}` 让出调用槽位，任务实现 `PendingRequest`，SDK 管理恢复、取消和关闭。仍在处理时 `Poll` 返回 `Response{}, false`。完成时返回最终响应和 `true`，不能再次返回 `Pending`。SDK 拒绝二次挂起或未完成时返回的非空响应，并释放相关任务和响应流。
- `RegisterTick` 注册定时处理。停用时 `OnStop` 可以关闭依赖持有的资源，随后 `OnShutdown` 释放本地资源。后台协程不能保留已结束请求的存储或回调。
