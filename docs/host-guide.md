# Nexus Terminal 本体

## 使用开发镜像

在 Go 工作树根目录执行，默认从本地源码构建。浏览器打开 <http://127.0.0.1:18111>，首次访问创建管理员。先在可信网络完成初始化。

```sh
docker compose up --build -d
docker compose logs -f nexus-terminal
```

[Compose](../docker-compose.yml) 默认仅绑定回环地址，数据存放在独立的 `nexus-go-data` 命名卷。停止并保留数据可执行 `docker compose down`。容器使用 UID/GID 1000，挂载自有目录时需保证可写。**使用新的数据目录，每个目录仅运行一个宿主**。宿主不会迁移原 Node 实例的数据，检测到 `nexus.sqlite` 会拒绝启动。

镜像最后一层使用 scratch，交付程序、glibc 加载器和必要的共享库、CA 证书与数据目录。前端由 Go 内嵌，JS、CSS 等文本只存 gzip 副本，浏览器不接受压缩时由服务器流式解压。本体和插件的压缩资源共用响应逻辑，字节范围请求按解压后的内容返回。带哈希的本体资源可长期缓存，插件文件使用私有缓存，每次复用前验证版本。编译阶段需要 Node 和 Go，运行阶段无需安装 Node、Nginx 或 SQLite 服务。认证采用 scrypt，一次计算约需 128 MiB 工作内存。口令计算串行执行，每次结束后请求 Go 运行时立即回收空闲内存。此操作会触发进程级垃圾回收。设置容器内存限制时仍须为计算峰值预留空间。

## 本地开发

使用 Go 1.27.5、Node.js 26.13.1 和 pnpm 12.18.0。Go 模块的最低语言版本由 `go.mod` 声明。另行[打包官方插件](native-plugins.md#构建和安装)需要 Rust、Cargo、本机 C 工具链、Bash 和 Python 3.11 或更高版本。Rust 工具链只在构建插件时使用。分开启动后端和 Vite，浏览器访问 <http://127.0.0.1:9998>。Vite 开发代理转发 API 和 WebSocket。

```sh
pnpm install --frozen-lockfile
pnpm start:backend
# 在另一个终端执行
pnpm start:frontend
```

构建完整程序时，前端资源随编译嵌入。下面的命令用于安装了 C 编译器和 glibc 开发文件的 Linux。使用 `CGO_ENABLED=0` 构建时仍可运行本体和纯浏览器插件，原生后端不可用。

```sh
CGO_ENABLED=1 pnpm build:host
DATA_DIRECTORY=.data/local ./dist/nexus
```

| 变量            | 本地默认值 | 用途                                                             |
| --------------- | ---------- | ---------------------------------------------------------------- |
| HOST            | 127.0.0.1  | Go 监听地址                                                      |
| PORT            | 9999       | 设为 0 时操作系统分配端口，日志 HTTP_LISTENING 给出实际地址      |
| DATA_DIRECTORY  | .data      | SQLite 和已安装包根目录                                          |
| PUBLIC_ORIGIN   | 空         | 反向代理的外部源，包含协议、主机以及非默认端口，不带路径和尾斜杠 |
| NEXUS_HTTP_PORT | 18111      | Compose 在宿主机上绑定的端口                                     |

外部访问时使用 HTTPS 反向代理，配置 `PUBLIC_ORIGIN=https://nexus.example.com`，保留浏览器的 Host 和 Origin，并转发 `/api/state/ws` 及 `/api/plugins/` 下的 WebSocket 升级请求。启用 HTTPS 外部源时会话 Cookie 使用 Secure。宿主按直接连接的对端限流，共用反向代理的客户端也会共享限额。健康检查使用 `GET /healthz`，应用接受请求后返回 204。

## 数据与功能范围

- 修改密码会撤销旧会话。退出登录会断开对应的 WebSocket。设置写入后通过修订号发布到其他页面，重新连接先收取完整快照。
- 桌面与窗口支持卡片布局、拖动、缩放、切换和最小化。内置日志只保留本次网页会话最近 500 条，刷新即清空。浏览器使用 Pino，Go 服务使用标准库 slog 输出结构化 JSON。
- 市场可以刷新官方源或增加自定义源。安装前先解析依赖并预览。支持有完整性摘要的纯浏览器包和 [Linux 原生插件](native-plugins.md)。原生代码与宿主共享进程权限，停用或升级后可按提示重启释放空间。带 Node 后端的旧包不可安装。浏览器插件在页面内执行，只安装可信来源。
- 加密备份包含本体设置以及已安装的凭据、连接、工作区、文件管理器和远程桌面数据。归档使用独立密码、scrypt 和 AES-GCM，凭据转换后的归档解压上限为 16 MiB。读取本地快照时单独按 32 MiB 控制占用。跨机恢复时凭据使用目标实例的主密钥重新加密。请妥善保管备份密码。
- 同一 SQLite 快照包含设置、上述已获授权插件的存储行及其引用。连接和工作区等插件的备用块也可能包含在内，插件按自己的已提交索引读取。凭据是例外，宿主仅转换当前索引下的密文。归档必须包含 `references` 数组，即使没有引用也需使用空数组。开发期旧格式不能导入，切换前请保留完整数据目录副本。
- 目标机需预装对应版本及依赖。预览检查密码、完整性、版本、存储格式、引用两端和覆盖范围，列出受影响的插件、数据表和行数。布局、连接和收藏等私有内容由对应插件读取时检查。预览成功无法保证每个插件都能使用其数据。
- 确认恢复会断开相关远程会话。宿主暂停受影响的插件和消费者，在一次事务内覆盖包内数据并重建引用，提交后再激活。写入失败会回滚并恢复原实例。包内外有跨范围引用时拒绝覆盖。目标机的账户、通行密钥、OIDC 配置、会话身份、主密钥和启用状态保持不变。归档不包含插件安装包、浏览器本地数据和第三方插件数据。
- 整个数据目录备份应在停机后进行，包含 `host.sqlite`、`backend.key` 和 `packages/`，无需保存可重建的 `.shadow/`。请勿将旧 Node 数据库复制到本体数据目录。

## 验证

Go 宿主的进程测试会在本机回环地址分配随机端口，使用临时目录、独立测试账户和本地插件仓库。测试会主动终止并重启自己的子进程，无需启动开发服务。

```sh
go test -count=1 -v ./cmd/nexus
go test -shuffle=on -count=10 ./...
```

第一条命令单独验证启动参数、健康检查、停机和以下恢复场景。第二条命令打乱测试顺序并重复执行全套 Go 测试，便于排查偶发失败。

- 两个客户端并发写入不同设置，核对每次推送的修订号和内容。一个客户端退出后，另一个仍可写入，重启后能读到最后提交的设置。
- 浏览器插件升级包下载到一半时终止宿主。重启后旧版本资源仍可读取，市场记录中断状态，重试成功后清理旧包和中断记录。
- 备份预览后重启宿主，确认旧预览失效且设置未变。重新预览并恢复后，再次重启核对持久化结果。

完整检查还包括竞态检测、前端、SDK 和容器测试。

```sh
gofmt -l cmd internal *.go
go vet ./...
go test ./...
go test -race ./...
pnpm check
pnpm test:unit
pnpm test:component
pnpm exec playwright install --with-deps --only-shell chromium
pnpm test:browser
pnpm test:sdk
docker build -t nexus-terminal:go-local .
bash scripts/docker/smoke.sh nexus-terminal:go-local
```

竞态检测需要支持 CGO 的 C 工具链。浏览器和 SDK 集成测试为每个宿主创建临时目录，使用随机端口。容器检查验证静态文件、同源、认证、限流、内置接口、健康检查和退出。浏览器测试还覆盖订阅、插件装卸、设置及恢复。
