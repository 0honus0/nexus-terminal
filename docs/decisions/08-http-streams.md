# H08 HTTP 正文与插件并发

生效 · 2026-12-20。同步原生回调与关停边界见 [H13](13-installation-provider.md)。

## 背景与决策

多个插件重复处理上传回调、响应标识和关闭。浏览器和原生 SDK 统一提供 [HTTP 正文接口](../http-streams.md)，保留 WebSocket 独立语义。宿主保持请求隔离、背压和取消，复用请求内缓冲，不设置业务分片数或并发数。任务、排序、资源预算和协议归插件。后台操作通过现有请求恢复机制让出调用槽位。

## 代价与复审

ABI v1 函数表保持不变，JSON 只传控制信息，正文单独传原始字节。同实例同步回调仍串行。Linux 异步消费者可独占管道读端，不能保存回调或把调用内指针带入工作线程。复审[浏览器客户端](../../tests/integration/frontend/plugin-client-lifecycle.test.ts)、[运行时](../../backend/internal/plugin/runtime/stream_test.go)和[原生 SDK](../../sdk/rust/src/http.rs)时，检查短读、末块、取消、跨请求隔离与停用释放。
