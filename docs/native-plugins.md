# 原生后端插件

Nexus 在 Linux glibc 上通过 CGO 加载原生动态库。接口参考了 [CLIProxyAPI 的原生加载器](https://github.com/router-for-me/CLIProxyAPI/blob/60c4f9a7395c20c140d244740a766158137efbae/internal/pluginhost/loader_unix.go)，入口、注册消息和业务方法由 Nexus 定义。现成的 CPA 插件需要适配。原生库和浏览器资源可以在同一个安装包内交付，也可以只交付后端。

**原生代码以宿主进程权限执行。** 动态库的初始化代码可能在注册验证前运行，崩溃或阻塞可能影响整个服务。只安装来自可信维护者和仓库的代码。SRI 校验下载内容是否和仓库清单一致，不能证明发布者身份。面向公网的仓库和下载地址应使用 HTTPS。

## 构建和安装

本体可独立运行。市场按清单规划依赖，安装工作区需要七个包，包括工作区本身、连接、凭据、SSH 工具、文档存储、公共界面和基础工具。市场首次安装默认勾选可用的文件管理器，取消后可单独加装。文件管理器的启停不打断终端连接。详见[四种安装组合的测量](plugin-footprint.md)。官方插件在同级的 [plugin 仓库](../../plugin/README.md)。每个插件用一份清单声明前端、后端和依赖。以下命令从宿主仓库根目录执行。

| 插件                                                      | 后端 | 功能                                                |
| --------------------------------------------------------- | ---- | --------------------------------------------------- |
| [公共界面](../../plugin/plugins/ui/README.md)             | 无   | 卡片、页签、列表焦点和触控缩放                      |
| [基础工具](../../plugin/plugins/utils/README.md)          | 无   | 网络地址格式化、SSH 地址解析和标签分组              |
| [文档存储](../../plugin/plugins/document/README.md)       | Rust | 分块读写和列表传输策略                              |
| [SSH 工具](../../plugin/plugins/ssh-tools/README.md)      | Rust | SSH 拨号、指纹校验、PTY、SFTP、传输、归档和状态采样 |
| [凭据](../../plugin/plugins/credentials/README.md)        | Rust | 密码和密钥管理、引用检查                            |
| [连接](../../plugin/plugins/connections/README.md)        | Rust | 连接档案、标签、跳板和代理                          |
| [工作区](../../plugin/plugins/workspace/README.md)        | Rust | 终端、挂起恢复、命令、布局、外观                    |
| [文件管理器](../../plugin/plugins/file-manager/README.md) | Rust | 浏览、预览、编辑、传输、收藏、历史                  |
| [桌面工具](../../plugin/plugins/desktop-tools/README.md)  | Rust | RDP、VNC、可选 guacd                                |
| [远程桌面](../../plugin/plugins/remote-desktop/README.md) | 无   | 连接选择、证书提示和桌面窗口                        |
| [OIDC](../../plugin/plugins/oidc/README.md)               | Rust | 身份绑定、授权登录                                  |
| [通行密钥](../../plugin/plugins/passkey/README.md)        | Rust | WebAuthn 登记与登录                                 |
| [主题](../../plugin/plugins/theme/README.md)              | 无   | 浏览器外观                                          |

各后端独立生成 Rust `cdylib`。连接、凭据和工作区通过清单依赖 [文档存储](../../plugin/plugins/document/README.md)，以 RPC 获取分块及列表传输策略。第三方插件也可使用 [Go SDK](../sdk/go/README.md) 或其他支持 C ABI 的语言。

在 Linux glibc amd64 或 arm64 上使用本机架构构建。构建机需要 C 编译器、glibc 开发文件、Rust 1.89 或更高版本、Cargo、Python 3.11 或更高版本、Bash、Node.js 26.13.1 和 pnpm 12.18.0。宿主构建和联调另需 Go 1.27.5。宿主和插件分别编译，运行时无需 Node。选择与部署环境兼容的 glibc 版本。

```sh
pnpm install --frozen-lockfile
bash ../plugin/scripts/package-all.sh http://127.0.0.1:8765 "$PWD/../plugin/dist/native"
python3 ../plugin/scripts/check-packages.py ../plugin/dist/native/catalog.json
python3 -m http.server 8765 --bind 127.0.0.1 --directory ../plugin/dist/native
```

单独构建工作区及必需的后端依赖可执行 `bash ../plugin/scripts/package-native.sh http://127.0.0.1:8765 ../plugin/dist/headless`。在命令末尾加上插件目录名可以只生成指定后端包。该模式用于开发测试，登录插件安装时需要完整的前端入口。

同机原生宿主在市场添加 `http://127.0.0.1:8765/catalog.json`，核对来源、依赖和权限后安装。容器内的回环地址指向容器本身，需用容器可访问的仓库地址重新打包。项目镜像提供 glibc 加载器、libc、libm、libgcc_s 和证书。原生桌面模式下，浏览器会接收该连接的凭据，请使用 HTTPS 并禁用敏感请求日志。Guacamole 模式需要额外部署 guacd。

## 包与协议

- 清单使用 `type: "module"` 和 `nexus.entry.backend: "native/backend.so"`。可选的 `nexus.entry.frontend` 放在独立目录，如 `web/index.js`。市场按当前平台匹配发行包，示例为 `{"os":"linux","arch":"amd64","libc":"glibc","abi":"1"}`。纯浏览器包继续使用无平台信息的发行包。
- [C 头文件](../sdk/native/nexus.h) 定义 ABI 1。库导出 `nexus_plugin_init`，初始化时拷贝宿主回调表并返回 `call`、`free_buffer` 和可选的 `shutdown`。方法名为 1 至 128 字节，长度不含末尾的 NUL。单次请求和响应各限 4 MiB。只要返回的缓冲区指针非空，调用方就应调用分配方的 `free_buffer` 释放，即使本次调用失败。禁止保留借用的内存或在调用结束后继续使用请求资源。
- 宿主先调用 `plugin.register`，发送 `{}`，核对插件标识、版本和方法。业务协议版本独立于 ABI 版本。首版注册结果示例如下。

```json
{
	"schemaVersion": 1,
	"pluginId": "@example/application",
	"version": "0.0.1",
	"methods": ["http.handle", "ws.handle", "stream.handle", "plugin.tick", "plugin.stop"]
}
```

前后端收发示例见 [HTTP 正文接口](http-streams.md)。以下字段描述 ABI 内部传输。

通过会话认证的请求使用 `/api/plugins/{编码后的插件名}/{路径}`。宿主保留内置路由的优先级，按活动实例分发 `http.handle`。宿主传递方法、相对路径、不重复的查询参数、外部源、会话摘要以及允许的文件请求头。浏览器 Cookie 和授权头不会传给插件。不超过 1 MiB 的 JSON 正文使用 `body` 对象。声明 `stream.handle` 的插件通过 `upload` 接收更大的 JSON 并校验内容。非空二进制正文一律使用请求内的 `upload` 句柄。

- `http.handle` 返回 `{status, body?, headers?, stream?}`。允许 2xx，204 无正文。错误使用 4xx 或 5xx 和 `{"code":"稳定标识"}`。宿主过滤响应头和内容类型，禁止插件设置会话 Cookie。
- 注册 `http.resume` 后，`http.handle` 可返回 `{rpc,state,discard?}`，让宿主在实例外等待一次依赖调用。原实例在恢复时复核会话归属并处理结果。取消、暂停或替换导致结果无法交付时，宿主按声明调用依赖的关闭方法。详见 [Rust SDK](../sdk/rust/README.md)。
- 普通 HTTP 和 RPC 处理程序可注册 `request.resume` 和必需的 `plugin.stop`。在 `http.handle` 或 `rpc.handle` 中返回 `{"wait":"票据"}`，宿主释放本实例调用槽，在原请求中每 20 ms 以 `request.resume` 和 `{"id":"票据"}` 续调。等待期间复用同一票据（1 至 128 个 ASCII 字母、数字、点、下划线或短横线），结束时返回原来约定的响应。每次调用仍是串行的。普通操作首次让出后最多等待 4 分钟，流式管道按读写空闲时间回收，原请求更早的截止时间有效。不能跨调用借用回调或输入内存，也不能持有可覆盖其他写入的旧快照。
- 请求取消、超时或暂停导致续调中断时，宿主只向原实例投递 `{"id":"票据","cancel":true}`，暂停回滚后排空。此时只能调用依赖的关闭方法，成功返回 `{}`。实例被替换或停用时，`plugin.stop` 负责回收所有剩余任务。票据需由插件限量并支持重复取消；成功返回的资源已经移交，不能因同时取消而重复释放。此能力不变更 ABI v1 函数表。没有注册该事件的插件不进入续调；不认识该事件的旧宿主拒绝插件注册，更新时先升级宿主。
- `stream.handle` 按 `{id,event}` 处理 read、close，通过 `stream.push` 写一个原始块，返回 `{done,error?}`。宿主写完一块再读下一块。上传通过 `stream.pull` 逐块消费，单次最多 256 KiB。请求取消、注销和停用会中断等待，实例替换后旧流不能转发到新实例。
- `ws.handle` 处理 open、message、poll 和 close。事件含连接 ID、路径、查询参数、来源、会话摘要和可选二进制帧。返回有序帧数组与可选关闭码。每次 `poll` 立即返回。宿主默认从 4 ms 开始轮询，连续空响应时逐次加倍，最多 64 ms。仅当 `poll` 无帧且无关闭码时，插件可返回 `{"pollAfterMs":1000}` 建议下一次轮询间隔。宿主将正整数限制在 4 至 1000 ms，缺省或非正值沿用默认退避。发出帧或收到客户端消息后恢复 4 ms 轮询。客户端输入、关闭和会话撤销独立于轮询定时器。仅在可预知下次产生数据的时间或只检查会话存续时使用此建议，其他请求触发的插件内部关闭要等到下次轮询才会通知客户端。
- `rpc.handle` 接收 `{method,input}`，返回 `{status,body}`。仅可调用清单声明的直接依赖。依赖图拒绝环路。内部插件互信，公开 RPC 可由声明依赖的插件直接使用，宿主不按业务方法设置调用方名单。RPC 没有浏览器路由。调用方不能直接读取其他插件的存储或密钥。
- 每个实例串行接收调用。可选 `plugin.tick` 每 250 ms 处理后台任务，`plugin.stop` 在排空后调用，仅允许通过依赖关闭资源。注册时无法写入存储。业务方法返回后不能继续使用宿主回调。暂停或停用会取消在途定时任务及下游调用，进入原生库后需要插件检查 `request.cancelled` 并主动返回。被占用或暂停的实例保留 WebSocket 和流的关闭事件，恢复后先清理。定时任务和停止事件成功时返回 `{}`，业务错误返回 `{status,body:{code}}`。宿主仅记录插件标识、事件和稳定错误码。
- 登录插件同时提供前后端入口，在 `nexus.login` 声明 `{"id":"example","start":"begin","finish":"complete","redirect":false}`。可选字段 `redirect` 默认值为 `false`。三段名称均以 ASCII 字母或数字开头，后续可含字母、数字、短横线和下划线，最多 64 个字符。保留方法 ID `password`，开始和完成步骤必须不同。浏览器通过 `ctx.contribute` 登记同一 ID。原生库同时注册 `login.status` 和 `login.handle`，缺一或与清单不一致会被拒绝。
- `login.status` 接收 `{"origin":"https://example.org"}`，返回 `{"status":200,"body":{"ready":true}}`。空来源仅查询整体配置。登录请求按实际来源复核。仅 `login.handle` 接收宿主生成的 `POST /auth/<步骤>` 请求对象，成功返回 `{status:200,body:{}}`，只有完成步骤才设置顶层 `authenticated:true`。宿主管理浏览器挑战、限流、会话和取消。普通 HTTP 和 RPC 无法直接调用登录钩子。
- 启用登录插件意味着信任它的认证结果。匿名页面只加载就绪登录入口及其所需的公开依赖。有前端的必需依赖须在自己的清单声明 `nexus.prelogin: true` 才能匿名加载。仅后端依赖只提供状态。若出现同名方法或依赖链包含私有前端，该登录入口暂停提供。普通业务接口和配置操作始终要求登录。
- 重定向登录的起始响应在顶层返回 `challengeId`，由 32 字节随机值按无填充 base64url 编码。完成时浏览器插件在请求体提供同一字段。宿主用它选择本次挑战的浏览器 Cookie，移除该字段后向插件传递业务参数。协议数据、回跳解析和校验由登录插件负责。宿主只在完成阶段接受认证成功。

## 宿主回调

ABI 1 保持不变。回调必须在当前同步入口的原线程执行。后台线程或额外的 Go 协程只能处理自有数据，待后续同步入口再调用宿主。嵌套 RPC 返回时恢复外层调用的作用域。

[Rust SDK](../sdk/rust/README.md#宿主能力) 和 [Go SDK](../sdk/go/README.md#宿主能力) 在当前调用内封装以下能力。Go 包函数以处理函数收到的 `store` 为首个参数。二进制正文直接使用 ABI v1 的字节缓冲区。SDK 入口不授予额外权限。

| 宿主回调            | 输入                            | 返回                     | Rust                       | Go                     |
| ------------------- | ------------------------------- | ------------------------ | -------------------------- | ---------------------- |
| `storage.get`       | `{key}`                         | `{value}`，缺失值为 null | `host.storage().get`       | `store.Get`            |
| `storage.set`       | `{key,value}`                   | `{}`                     | `host.storage().set`       | `store.Set`            |
| `storage.delete`    | `{key}`                         | `{}`                     | `host.storage().delete`    | `nexus.Delete`         |
| `storage.commit`    | `{key,value,secret:{id,value}}` | `{}`                     | `host.storage().commit`    | `nexus.Commit`         |
| `secret.get`        | `{id}`                          | `{value}`，缺失值为 null | `host.secret().get`        | `nexus.GetSecret`      |
| `host.uuid`         | `{}`                            | `{id}`                   | `host.uuid`                | `nexus.UUID`           |
| `plugin.call`       | `{pluginId,method,input}`       | `{status,body}`          | `host.rpc().call`          | `nexus.Call`           |
| `request.cancelled` | `{}`                            | `{cancelled}`            | `host.request().cancelled` | `nexus.Cancelled`      |
| `stream.pull`       | UTF-8 句柄，RPC 传空串          | 1 字节结束标志和原始块   | `req.reader(host)`         | `req.Reader()`         |
| `stream.push`       | 原始块                          | `{}`                     | `host.output`              | `nexus.RPCOutput`      |
| `stream.pipe`       | 同 pull                         | Linux 独占读端           | `http::AsyncInput`         | `nexus.TakeInput`      |
| `plugin.stream`     | 控制帧和原始块                  | 响应帧和原始块           | `host.rpc().stream`        | `nexus.CallStream`     |
| `state.publish`     | `{name,state}`                  | `{}`                     | `host.state().publish`     | `nexus.Publish`        |
| `crypto.seal`       | `{value}`                       | `{value}`                | `host.crypto().seal`       | `nexus.Seal`           |
| `crypto.open`       | `{value}`                       | `{value}`                | `host.crypto().open`       | `nexus.Open`           |
| `references.get`    | `{}`                            | `{value}`                | `host.references().get`    | `nexus.GetReferences`  |
| `references.set`    | `{value}`                       | `{}`                     | `host.references().set`    | `nexus.SetReferences`  |
| `references.list`   | `{}`                            | `{values}`               | `host.references().list`   | `nexus.ListReferences` |
| `auth.account`      | `{}`，仅已登录请求              | `{username}`             | `host.auth().account`      | `nexus.Account`        |

运行时按实例绑定命名空间。普通键和独立密文的 ID 均由 1 至 128 个 ASCII 字母、数字、点、下划线或连字符组成。单次存储请求含键和值的上限为 1 MiB。`storage.commit` 在同一事务内发布普通 JSON 值并更新一个密文。内部的 `secret.value` 接受字符串或表示删除的 null。普通键的写入和删除不影响同名密文。平台用 AES-GCM 将独立密文绑定到安装、插件 ID 和记录 ID，直接复制数据目录时必须一并保护 `backend.key`。

需要随备份跨机恢复的秘密使用独立密文记录。备份自动导出所有已安装原生插件的命名空间，包括已停用的插件和空命名空间，在加密归档内携带可移植数据，还原时用目标机密钥重封。插件自行维护普通 JSON 的内部结构。`crypto.seal` 用于仅在当前安装有效的值。停用保留存储，撤销状态主题。

`references.get` 和 `references.set` 仅在直接依赖的同步 RPC 中可用。宿主绑定调用方和提供方，写入 null 清除此对关系。提供方用 `references.list` 读取指向自己的所有值，并自行解释其内容。保留消费者数据时引用继续生效，市场拒绝清除仍被引用的提供方数据。

## 升级、卸载与空间回收

宿主校验下载包后，在数据目录的 `packages/` 中保留清单、原生库和公开的浏览器资源。脚本、样式、Wasm 等资源按文件只保留一份 gzip 数据，图片、视频和 WOFF2 等保留原文件。支持 gzip 的客户端可直接下载压缩内容，其余请求和字节范围读取按需流式解压。清单、浏览器 URL、分发包与完整性摘要不变。测试分支中此前使用未压缩存储的插件需重新安装，首次部署请使用新数据目录。

每次启用或替换前，先对照安装记录校验原生库的 SHA-256。只有找不到可复用的同摘要映射时才创建独立的 `.shadow/nx-<UUID>.so`，核实副本摘要后加载。支持 reflink 的文件系统会共享未改变的数据块，其他文件系统会复制整个库。升级包即使处于停用或依赖受阻状态也要通过加载和注册校验。

安装预览中每一步的 `enabled` 表示最终启用意图。重新安装缺失的依赖时，预览也会列出直接或间接依赖它的已安装插件。新实例注册通过后，市场暂停旧实例并等待调用结束，然后提交数据库变更。提交失败会恢复旧实例。停用保留原件，升级成功或卸载后删除旧原件。卸载时可保留或清除插件数据。宿主关闭时先停止受理新的插件数据操作，等待已开始的备份或恢复结束，再按依赖顺序先停用使用方，最后停用提供方。

市场只提供启用和停用开关。停用时排空调用、执行已注册的 `plugin.stop`、撤销并排空宿主回调，再调用 `shutdown`。支持复用的插件额外导出 `int nexus_plugin_reset(void)`，清空临时状态、确认后台任务及线程退出后返回 0。宿主为每次初始化分配新回调标识。未提供关闭或重置函数、注册或停机失败、重置未成功的映射一律退出轮换。插件需自行保证重置契约，第三方插件默认不参与复用。

停用后启用同一构建通常只需一个副本。更新、恢复备份时，旧实例仍在提供服务，准备替换实例时同一摘要可能需要第二个副本。市场串行切换，最多保留两份可复用映射。提交失败则撤销准备并恢复旧实例。不同摘要分别计数，已退出轮换的映射也会继续占用空间。

已加载的原生库在进程退出前保持映射。停用会撤销回调并调用关闭函数，宿主不会强制调用 `dlclose`。即使注册失败，已经映射的副本也可能占用空间。管理后台通过 `marketplace.cleanup` 主题和 `GET /api/plugins/%40nexus-terminal%2Fmarketplace/manager/cleanup` 获取 `{"restartRequired":true}` 时提示「重启 Nexus 可释放空间」。管理员自行选择重启时间。进程退出释放映射，下次启动时清理旧副本，再为启用的插件生成新副本。请勿手动删除正在使用的影子目录。

## Linux amd64 历史实测

本节记录当时的安装组合和独立 SSH 包。当前 SSH 协议已并入 SSH 工具，以下数字不代表新组合。

2026-12-12 在 Linux amd64 上使用 Go 1.27.5 和 Rust 1.100.1 构建。含内嵌前端的宿主为 17,929,768 字节，本机 Docker 报告镜像为 33,745,815 字节。下表按十进制 MB 统计文件长度。通过 `TestNativeFootprint` 在临时目录安装并重启，另用 `TestNativeImage` 验证容器内安装、停启与读写。

| 安装范围         | 插件下载 | 安装文件 | 活跃影子 | 镜像加插件 |
| ---------------- | -------: | -------: | -------: | ---------: |
| 仅本体           |        0 |        0 |        0 |      33.75 |
| 工作区及五个依赖 |     8.55 |    12.00 |     6.02 |      51.77 |
| 全部十个包       |    12.90 |    19.30 |    11.64 |      64.69 |

安装后删除下载包。合计不含自建仓库、数据库、用户文件、块对齐、可选 guacd 和构建缓存。支持 reflink 的文件系统可能占用更少物理空间。

以压缩改动前同一组十个包对照，391 份浏览器资源分别核对原始响应和 gzip 解压内容。单份压缩令安装文件从 31,340,104 字节降至 19,242,724 字节，减少 38.6%。三次本机回环测试中，十个包串行下载、校验和准备的中位耗时从 247 毫秒增加到 475 毫秒。该组对照固定输入包，和上表最后一次构建的原生库略有差异。

全装后连续停启 SSH 10 次，6 个依赖它的插件也随之停启。9 份影子文件保持原位，共 11,644,688 字节。模拟缺失安装包时启用失败，补回安装包后正常恢复。再用相同构建连续覆盖安装 SSH 4 次，首次切换增加 7 个备用副本，之后稳定在 16 份、19,572,256 字节。宿主重启后回到 9 份，工作区仍可读取。

## 验证范围和限制

- 回环 SSH 使用隔离的回显终端和内存文件系统。终端保存浏览器提交的 xterm 画面及最近 128 KiB 输出。有效画面可结合后续输出与窗口变化恢复。画面过期时回放现有输出，必要时提示恢复不完整。自定义提示符无法可靠识别时，工作区拒绝自动切换目录。
- 跨连接可选 SFTP 中转、SCP（OpenSSH `-O`）、rsync 或自动选择。直传需要源机已有访问目标的独立公钥授权，并核对目标会话的主机公钥。目标密码、私钥和 SSH agent 不转交源机。只有预检确认未派发且已清理时才允许回退。执行失败或结果未知时先核对两端文件。
- ZIP、加密 ZIP、tar.gz、tar.bz2 由 SSH 服务器上的工具处理，缺少依赖时需手动安装。远端归档没有固定的整包容量或项数上限。解压检查路径、重名、覆盖和文件类型，仅接受普通文件和目录。取消时已发布的文件可能保留。工具要求与暂存空间见[SSH 工具](../../plugin/plugins/ssh-tools/README.md)。插件市场安装包另有独立的[下载与解包规则](plugin-architecture.md)。
- OIDC 使用回环 HTTPS 身份服务，通行密钥使用本地签名和注册流程测试。桌面测试覆盖 noVNC 画面、Guacamole 与 IronRDP 证书和 TLS 握手。真实 Windows 登录、外部 guacd、实体认证器和 arm64 运行仍需对应环境验证。
- 仅使用本版宿主和插件数据格式。跨机恢复范围及预装要求见[部署说明](host-guide.md#数据与功能范围)。

## 回归测试

```sh
export NEXUS_TEST_CATALOG="$PWD/../plugin/dist/native/catalog.json"
(cd sdk/go && go vet ./... && go test -race ./...)
(cd backend/integration/testdata/ssh && go vet ./... && go build ./...)
bash ../plugin/scripts/check-rust.sh
pnpm --dir ../plugin test:unit
go test -count=1 -v -run '^TestNativeFootprint$' ./backend/integration
cargo test --manifest-path sdk/rust/Cargo.toml
go test -race -count=1 ./...
pnpm exec playwright install --with-deps --only-shell chromium
pnpm build:frontend && pnpm build:backend
NEXUS_TEST_PASSKEY_CATALOG="$NEXUS_TEST_CATALOG" NEXUS_TEST_OIDC_BROWSER=1 go test -count=1 -run '^(TestNativeOIDC|TestPasskeyLogin)$' ./backend/integration
node ../plugin/plugins/workspace/tests/browser.mjs
node ../plugin/plugins/remote-desktop/tests/browser.mjs
docker build -t nexus-terminal:go-local .
NEXUS_TEST_IMAGE=nexus-terminal:go-local go test -count=1 -run '^TestNativeImage$' ./backend/integration
```

测试只使用可信的本地构建目录、临时账号和随机回环端口。容器测试需要 Linux Docker，使用 host 网络从临时仓库安装全部十个包，验证读写与停启，结束时删除测试容器及其数据卷。

直传与远端归档另有[隔离集成用例](../backend/integration/direct_linux_test.go)，需要 Linux 测试机、回环专用网络命名空间和创建临时 chroot 的权限。依赖和命令见测试文件开头。两个对端均使用临时账户、密钥和目录。

### 二进制帧

`plugin.stream` 的请求和响应均以小端 u32 表示 JSON 元数据字节数，紧跟元数据和可选原始块。元数据沿用普通 RPC 的请求与响应结构。请求可增加 `upload` 移交本次 HTTP 输入，或增加 `forward: true` 直接把依赖的响应块转发给当前输出。移交输入和内联块互斥。每次调用仅允许拥有者写一次输出，句柄不能跨实例或请求使用。

`stream.pipe` 在 Linux 上返回小端 u32 文件描述符。管道中的每块为小端 u32 长度和对应字节，长度零表示正常结束。提前关闭或短帧表示失败。进程内缓冲区所有权见 [nexus.h](../sdk/native/nexus.h)。传输协议变更需要同时升级宿主、SDK 和相关插件。
