# 插件 HTTP 收发

每条请求有独立的正文、响应和取消信号。浏览器用 HTTP 传正文，用 WebSocket 传独立消息。客户端无需维护块编号，服务端无需手写 ABI 读写消息。

| 方向   | 常用 API                                                                           | 生命周期                                                |
| ------ | ---------------------------------------------------------------------------------- | ------------------------------------------------------- |
| 前端发 | `ctx.app.http.stream(path, { method, body, signal })`                              | 浏览器发送 File、Blob、FormData 或支持的 ReadableStream |
| 后端收 | Rust `req.reader(host)?`，Go `req.Reader()`                                        | 当前请求内顺序读，允许短读                              |
| 后端发 | Rust `bodies.stream(host, status, headers, source)`，Go `Response{Stream: source}` | SDK 按需读取，完成、失败、取消或停用时释放              |
| 前端收 | `response.body.pipeTo(destination, { signal })`                                    | 等待写入目标完成，提前退出时取消读取                    |

## 前端发和收

```ts
const http = ctx.app.http;
await http.stream('content', {
	method: 'PUT',
	body: file,
	headers: { 'Content-Type': 'application/octet-stream' },
	signal,
});

const response = await http.stream('content', { signal });
if (response.body) await response.body.pipeTo(destination, { signal });
```

这里上传接口返回 204。对于带正文的成功响应，消费或取消正文。下载示例中的 destination 是调用方提供的 WritableStream。大文件保存可直接使用 `http.url(path)` 作为浏览器下载链接，让浏览器处理写盘。避免对大文件调用 `blob()`、`arrayBuffer()` 或累计所有块。浏览器直接接手的下载由浏览器管理。

`stream` 与 `json` 一样绑定插件作用域、同源登录和取消，HTTP 失败抛出 PluginHttpError。成功时保留状态、响应头和未消费的正文。需要处理原始非成功响应时使用 `request`。请求流要求浏览器和网络协议支持 Fetch 的 half duplex，上传本地文件优先传 File 或 Blob。WebSocket 适合双向事件。

### 浏览器上传进度

对于仅返回状态的同源上传接口，可用队列中的 `upload`。它与 `stream` 共用并发额度，收到服务器响应后才释放名额。成功返回 HTTP 状态码，失败沿用 `PluginHttpError` 或网络、取消异常。

```ts
const queue = ctx.app.http.queue({ concurrency: 3 });
const status = await queue.upload('content', {
	method: 'PUT',
	body: file,
	signal,
	onProgress(loaded, total) {
		showSentBytes(loaded, total);
	},
});
```

支持 POST、PUT、PATCH，正文可省略或传 Blob、File、FormData。请求拿到名额开始发送时回调零值，后续为该请求累计的本机发送字节数。总长度未知时 `total` 为空。表单包含编码开销。浏览器和代理可能缓存数据，不能据此判断服务端已写入或任务完成。

浏览器通过 XMLHttpRequest 提供进度，上传路径和反向代理应直接返回结果。XHR 会自动跟随重定向，SDK 只能拒绝最终地址发生变化的响应。需要禁止跟随跳转或读取成功响应正文时使用 `stream`。

### 多请求共用额度

```ts
const queue = ctx.app.http.queue({ concurrency: 3 });
await Promise.all(
	entries.map(async ({ path, file }) => {
		const response = await queue.stream(path, { method: 'PUT', body: file, signal });
		await response.body?.cancel();
	}),
);
```

复用同一队列才能共享额度。请求在排队、发出和接收正文时都能取消。204、HEAD 和无正文响应直接释放名额，有正文时要读完或取消。队列通过带背压的流传递响应，保留状态和响应头。需要原始 Response 的 URL 等属性时直接用 `http.stream`。单独调用 `stream` 不经过队列。

## Rust 后端收和发

```rust
use nexus_plugin::{http::Bodies, Host, Problem, Request, INTERNAL};
use serde_json::{json, Value};
use std::io::{Read, Write};

fn receive(host: &dyn Host, req: &Request, sink: &mut impl Write) -> Result<u64, Problem> {
    std::io::copy(&mut req.reader(host)?, sink).map_err(|_| INTERNAL)
}

fn send<T: Read>(host: &dyn Host, bodies: &mut Bodies<T>, source: T) -> Result<Value, Problem> {
    bodies.stream(host, 200, json!({"content-type":"application/octet-stream"}), source)
}
```

把 Bodies 和读取缓冲放在插件实例中。多事件插件注册 `nexus_plugin::http::RESPONSE_BODY`，该分支调用 `bodies.read(host, input, &mut buffer)`，传入非空缓冲。在停用和重置时丢弃注册表。需要为任务先预留响应时使用 `reserve` 和 `respond`，提交失败用 `cancel(&response)` 撤销。

数据源需要调用其他插件时用 `bodies.handle(host, input, |source, event| ...)`，只使用本次回调的 host。读取返回 `Part::new(&bytes, done)`，提前关闭时释放远端资源。最后一块可以同时携带数据和结束标记。小型受限二进制使用 `req.bytes(host, limit)?`，JSON 使用 `req.json::<T>(host)?`。

## Go 后端收和发

```go
func receive(req nexus.Request, sink io.Writer) (int64, error) {
    return io.Copy(sink, req.Reader())
}

func send(source io.ReadCloser) nexus.Response {
    return nexus.Response{Status: 200, Stream: source}
}
```

处理程序把响应源的关闭责任交给 SDK，返回前不要自行关闭它。流式响应与内联 Body 互斥。普通 JSON 对象在 req.Body，大型流式 JSON 使用 json.Decoder 从 req.Reader() 读取并校验。SDK 存储与 RPC 作用域在回调结束时失效。

## 插件间二进制 RPC

双方先声明依赖和业务方法。JSON 参数只传控制信息，正文单独传递。提供方通过 `host.input()` 或 `nexus.RPCInput(store)` 顺序读，使用 `host.output(&bytes)?` 或 `nexus.RPCOutput(store, block)` 写出一个响应块。普通 JSON RPC 和 WebSocket 消息保持各自的语义。

```rust
// 消费方移交请求正文。不要先读入内存。
let (status, reply, _) = host.rpc().stream(
    provider, "content.write", args, nexus_plugin::Input::Request(req), false,
)?;

// 在 bodies.handle 的 Read 分支直接转发一个响应块。
let (status, reply, _) = host.rpc().stream(
    provider, "content.read", args, nexus_plugin::Input::Bytes(&[]), true,
)?;
if status != 200 { return Err(INTERNAL); }
Ok(nexus_plugin::http::Part::forwarded(reply["done"].as_bool().ok_or(INTERNAL)?))
```

```go
reply, block, err := nexus.CallStream(store, provider, "content.write", args,
    nexus.StreamOptions{Request: &req})
```

Go 可通过 `StreamOptions{Block: data}` 发送有界块。直接转发时，实现 `ResponseForwarder` 并设置 `Response.Forward`，在每次 `Next(store)` 中用 `StreamOptions{Forward: true}` 发起 RPC。返回的布尔值表示响应是否完成，SDK 最终调用 Close。两端都要验证业务状态、长度和完成标志。

### 异步消费

Linux 原生插件在调用期间可以移交未消费的输入。Rust SDK 启用可选 `tokio` 特性，在 Tokio 运行时中调用 `http::AsyncInput::open(host, "")?` 接收 RPC 输入，直接接收 HTTP 时传 `&req.upload`。循环调用 `input.next(&mut buffer).await?`，只在正常结束时返回 false。Go 使用 `nexus.TakeInput(store, nil)` 接收 RPC 或传 `&req` 接收 HTTP，消费完毕关闭返回的 io.ReadCloser。

Go 的 HTTP 和 RPC 处理函数可返回 `nexus.Response{Pending: job}`。任务实现 `nexus.PendingRequest`。SDK 维护请求编号并在每次恢复时传入新的 Storage。任务的 `Poll(store)` 不能阻塞，等待期间返回 `nexus.Response{}, false`，完成后返回正常响应和 true。等待期间返回非空响应或再次返回 `Pending` 时，SDK 拒绝该响应并释放相关任务和响应流。SDK 在完成、取消和插件停用时调用一次 `Close()`，任务负责中止未完成的工作、关闭输入并等待协程退出。不要把首次调用的 Storage、普通请求读取器或任何宿主回调保存到任务中。

工作线程只持有独占的读端，不持有宿主回调。任务等待时用 `request.resume` 交还调用槽位，在原 HTTP 请求中等待结果。工作线程停止并释放资源后才能返回最终结果。取消时中止任务并等待退出。读端遇到截断必须返回错误。

## 并发和资源

并发路数指同时在途的独立请求。每个正文只有一个顺序读者。插件可以把多个请求交给同一个并发队列，自行决定额度、分片长度和失败处理。宿主不限制业务分片总数或硬编码任务并发数。ABI 单条消息有容量限制，单次上传回调最多读 256 KiB，宿主为该请求复用缓冲。

原生回调按实例串行进入。声明 request.resume 的插件可以提交独立异步任务并在等待期间让出执行权。工作线程只持有自有数据和资源，禁止带走本次回调的 host。实际工作线程数由插件运行时决定，独立进程需要单独的隔离架构。

宿主按块刷新读写空闲期限，注销、停用、断开会取消传输。调用方处理 Range 和目标文件变化，反向代理的缓冲和超时需要分别核对。
