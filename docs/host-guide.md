# Nexus Terminal 本体

## 使用开发镜像

在 Go 工作树根目录执行，默认从本地源码构建。浏览器打开 <http://127.0.0.1:18111>，首次访问创建管理员。先在可信网络完成初始化。

```sh
docker compose up --build -d
docker compose logs -f nexus-terminal
```

[Compose](../docker-compose.yml) 默认仅绑定回环地址，数据存放在独立的 `nexus-go-data` 命名卷。停止并保留数据可执行 `docker compose down`。容器使用 UID/GID 1000，挂载自有目录时需保证可写。**使用新的数据目录，每个目录仅运行一个宿主**。宿主不会迁移原 Node 实例的数据，检测到 `nexus.sqlite` 会拒绝启动。

镜像最后一层使用 scratch，交付程序、glibc 加载器和必要的共享库、CA 证书与数据目录。前端由 Go 内嵌，JS、CSS 等文本只存 gzip 副本，浏览器不接受压缩时由服务器流式解压。本体和插件的压缩资源共用响应逻辑，字节范围请求按解压后的内容返回。带哈希的本体资源可长期缓存，插件文件使用私有缓存，每次复用前验证版本。编译阶段需要 Node 和 Go，运行阶段无需安装 Node、Nginx 或 SQLite 服务。认证采用 scrypt，一次计算约需 128 MiB 工作内存。口令计算串行执行，每次结束后请求 Go 运行时立即回收空闲内存。此操作会触发进程级垃圾回收。设置容器内存限制时仍须为计算峰值预留空间。

新版插件登记表为 `plugin_installations` 和 `plugin_retained`。旧版 Go 数据目录不兼容。重建测试实例时请使用新的数据目录，启动清理会移除当前登记表未引用的插件包。

## 本地开发

使用 Go 1.27.5、Node.js 26.13.1 和 pnpm 12.18.0。Go 模块的最低语言版本由 `go.mod` 声明。另行[打包官方插件](native-plugins.md#构建和安装)需要 Rust、Cargo、本机 C 工具链、Bash 和 Python 3.11 或更高版本。Rust 工具链只在构建插件时使用。分开启动后端和 Vite，浏览器访问 <http://127.0.0.1:9998>。Vite 开发代理转发 API 和 WebSocket。

```sh
pnpm install --frozen-lockfile
pnpm start:backend
# 在另一个终端执行
pnpm start:frontend
```

通过 HTTPS 反向代理调试通行密钥或 OIDC 时，在两个终端都设置相同的 `PUBLIC_ORIGIN=https://nexus.example.com`，并让反向代理保留原始 Host 和 Origin。Vite 允许该域名并将这两个请求头原样转交宿主。此时请通过配置的域名访问，直接使用本机地址的 API 请求会被拒绝。仅设置 `DEV_EXTERNAL_ORIGIN` 时，开发代理仍会把来源转换为后端监听地址。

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

### 增删内置应用

Go 包在 `backend/internal/app/<name>/module.go` 自行调用 `builtin.Register`。增删包执行 `go generate ./backend`，生成文件随代码提交。常用 pnpm 启动和构建命令自动刷新链接，直接执行 Go 或 Docker 构建使用已生成的文件。浏览器在 `frontend/app/<name>/module-api.ts` 导出 `register`，由 Vite 自动发现。两端都无需编辑宿主入口。详见 [H12](decisions/12-plugin-registration.md)。

## 构建渠道与平台

Go 宿主及其浏览器 SDK 的首发候选版本为 `0.0.1`。普通源码构建、本地 Docker 构建及开发镜像在首次启动时登记 `dev/catalog-dev.json`。正式分支的 CI 传入 `RELEASE_CHANNEL=latest`，使用 Go 构建标签 `nexus_release`，首次启动登记 `main/catalog.json`。切换构建不会覆盖已保存的仓库配置，也不会重新添加已删除的源。开发目录尚无包时可使用[本地插件仓库](native-plugins.md#构建和安装)。

| 运行方式                                          | 能力和限制                                                                                                                                                         |
| ------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Linux amd64 或 arm64，glibc、CGO                  | 使用同架构的 ABI 1 原生包和纯浏览器包。正式和开发镜像均覆盖两个架构。                                                                                              |
| Windows amd64 或 Android arm64 本机嵌入，关闭 CGO | 可交叉编译 Go 入口与嵌入程序，仅支持内置能力和纯浏览器包。不会加载 Linux 动态库。Windows 桌面集成和 Android APK、WebView、文件选择器及后台服务需要嵌入方另行适配。 |
| Windows 或移动设备的浏览器访问 Linux 宿主         | 原生插件、会话和后台任务运行在 Linux 端。远端任务受服务和插件生命周期约束。选择本机文件由浏览器和操作系统授权。                                                    |

推送到 `dev`、`main` 或向两者提 PR 时，[CI](../.github/workflows/ci.yml) 并行检查前后端、测试浏览器与 SDK 消费方，并在两台原生架构的运行器上分别验证镜像。两端共用一次构建的前端资源。普通 Docker 构建仍自行编译前端。

在 Actions 手动运行 [Release](../.github/workflows/publish-ghcr.yml)，选择要发布的分支。它只提取该分支当前提交成功的推送或手动 CI 产物，核对镜像架构、提交和 SDK，保留镜像来源证明。产物保存 14 天，缺失时先重新运行 CI。推送标签不会触发发布。

| 分支   | GitHub Release                                 | 镜像标签                                |
| ------ | ---------------------------------------------- | --------------------------------------- |
| `dev`  | `v<package.json 版本>-dev.<CI 运行 ID>` 预发布 | `dev`、带开发后缀的版本号、`sha-<提交>` |
| `main` | `v<package.json 版本>` 正式发布                | `latest`、版本号、`sha-<提交>`          |

SDK 沿用源码版本。已存在的标签必须指向同一提交，已上传的 SDK 必须与 CI 产物逐字节一致。手动发布沿用默认分支已登记的 `publish-ghcr.yml` 入口，实际执行所选分支的工作流。

Go 嵌入方导入 `github.com/0honus0/nexus-terminal/backend`，给 `backend.Host` 传入专用的 `Directory` 及静态文件系统 `StaticFiles`，绑定随机回环端口后调用 `Host.Serve(ctx, listener)`。退出时取消上下文并等待返回。启动失败也由宿主关闭监听器。系统结束本机宿主进程会中断会话，不能据此保证移动端后台常驻。离线安装需让宿主能通过本机或局域网 HTTP 服务访问可信目录及其全部依赖包。目录内下载地址需指向可达位置。离线环境仍需满足平台和版本约束。

以下命令只验证程序能在对应目标编译，使用外置前端资源。编译通过不代表已在目标设备上完成安装或实机验证。

```sh
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o dist/nexus.exe ./cmd/nexus
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build -o dist/nexus-android-arm64 ./cmd/nexus
```

## 数据与功能范围

- 修改密码会撤销旧会话。退出登录会断开对应的 WebSocket。设置写入后通过修订号发布到其他页面，重新连接先收取完整快照。
- 桌面与窗口支持卡片布局、拖动、缩放、切换和最小化。内置日志只保留本次网页会话最近 500 条，刷新或注销清空。浏览器使用 Pino，Go 服务使用标准库 slog 输出结构化 JSON。
- 桌面分页和卡片格位按窄、中、宽三档保存在服务端，加载时读取，保存冲突时合并无冲突的改动。应用窗口和弹窗的位置与大小仅保存在当前浏览器。详见[设置持久化决策](decisions/03-settings.md)。
- 市场可以刷新官方源或增加自定义源。安装前先解析依赖并预览。支持有完整性摘要的纯浏览器包和 [Linux 原生插件](native-plugins.md)。原生代码与宿主共享进程权限，停用或升级后可按提示重启释放空间。带 Node 后端的旧包不可安装。浏览器插件在页面内执行，只安装可信来源。
- 加密备份包含本体设置和所有已安装原生插件通过 SDK 写入的服务端数据，包括登录绑定、登记信息和密钥。停用的插件仍在备份范围内，卸载后保留的数据不在范围内。归档使用独立密码、scrypt 和 AES-GCM，解压后上限为 16 MiB。读取本地快照时单独按 32 MiB 限制采集量。请妥善保管备份密码。
- 设置、插件存储和引用取自同一 SQLite 快照。平台用来源机的主密钥解开加密记录，将内容封装在受备份密码保护的归档中，恢复时再用目标机的主密钥加密。主密钥本身不随文件转移。归档使用第 2 版插件存储声明，`references` 数组在没有引用时为空。开发期旧版插件数据归档不能导入，切换前请保留完整数据目录副本。
- 目标机需预装对应版本及依赖。预览检查密码、完整性、版本、存储格式、引用两端和覆盖范围，列出受影响的插件、逻辑表和行数。凭据、布局、连接和收藏等私有内容由对应插件读取时检查。预览成功无法保证每个插件都能使用其数据。解密并验证归档后，若缺少目标插件或版本不符，预览返回 409，错误的 `details` 只列出插件标识 `pluginId`、需要版本 `required` 和已安装时的当前版本 `installed`。不返回确认令牌或业务内容，也不会自动安装。
- 成功预览返回五分钟内可使用的一次性确认令牌 `token` 和独立的恢复作业编号 `jobId`。确认时只提交原文件、密码和令牌；宿主受理后的 `id` 以及 `backup.status` 和 `GET /status` 中的 `job.id` 与该编号一致。预览过期或目标变更后须重新预览。回执中断时客户端仅核对同一编号，不自动重发。宿主重启会清空预览和临时作业状态，不会清空已提交数据；若结果未确认，请先核对恢复后的数据。
- 确认恢复会断开相关远程会话。宿主暂停受影响的插件和消费者，在一次事务内覆盖包内数据并重建引用，提交后再激活。写入失败会回滚并恢复原实例。包内外有跨范围引用时拒绝覆盖。目标机的本体账户、会话、主密钥和插件启用状态保持不变。登录插件的配置和登记记录会被覆盖，可能改变可登录的身份。只恢复可信来源的备份，恢复后核对登录方式和访问域名。插件安装包、浏览器本地数据及认证器保管的私钥不会进入归档。
- 整个数据目录备份应在停机后进行，包含 `host.sqlite`、`backend.key` 和 `packages/`，无需保存可重建的 `.shadow/`。请勿将旧 Node 数据库复制到本体数据目录。

## 验证

测试按运行方式和依赖范围组织，详见 [H09](decisions/09-source-layout.md)。

| 位置                                               | 用途                                           | 常用命令                        |
| -------------------------------------------------- | ---------------------------------------------- | ------------------------------- |
| `backend/`、`cmd/nexus/` 各包的 `*_test.go`        | 单个包的行为、依赖方向与入口                   | `go test ./...`                 |
| `backend/integration/`                             | 启动完整宿主，验证插件、登录、备份、重启和传输 | `go test ./backend/integration` |
| `tests/unit/`                                      | 前端逻辑、构建工具和模块边界                   | `pnpm test:unit`                |
| `tests/components/`、`tests/integration/frontend/` | Vue 组件和跨模块交互                           | `pnpm test:component`           |
| `tests/browser/`                                   | Playwright 浏览器端到端流程                    | `pnpm test:browser`             |
| `tests/integration/sdk/`                           | 独立项目安装 SDK 并交付插件                    | `pnpm test:sdk`                 |
| `tests/fixtures/`                                  | 测试用宿主启动器、插件样例和跨语言契约数据     | 由对应测试加载                  |

`go test ./...` 会收集后端集成测试。需要真实插件包和容器的用例按环境变量启用。Go SDK 有独立的模块，在 `sdk/go` 运行 `go test ./...`。Rust SDK 通过 `cargo test --manifest-path sdk/rust/Cargo.toml` 验证。

Go 宿主的进程测试会在本机回环地址分配随机端口，使用临时目录、独立测试账户和本地插件仓库。测试会主动终止并重启自己的子进程，无需启动开发服务。

```sh
go test -count=1 -v ./cmd/nexus ./backend/integration
go test -shuffle=on -count=10 ./...
```

第一条命令中，`cmd/nexus` 在子进程调用实际命令入口，检查启动参数、健康检查和停机。`backend/integration` 在独立子进程运行 `Host.Serve`，通过 HTTP 和 WebSocket 验证以下恢复场景。第二条命令打乱测试顺序并重复执行全套 Go 测试，便于排查偶发失败。

- 两个独立登录会话各打开 8 条状态连接，并发写入不同设置，核对每次推送的修订号和内容。一个会话退出后，所属连接全部关闭，另一个会话仍可写入和接收更新。重启后能读到最后提交的设置。
- 浏览器插件升级包下载到一半时终止宿主。重启后旧版本资源仍可读取，市场记录中断状态，重试成功后清理旧包和中断记录。
- 备份预览后重启宿主，确认旧预览失效且设置未变。重新预览并恢复后，再次重启核对持久化结果。

单独复测并发订阅和文件传输时可使用以下命令。文件测试需要 Linux、CGO 和[已构建的原生插件包](native-plugins.md)。未指定 `NEXUS_TEST_CATALOG` 时跳过文件测试。

```sh
go test -count=1 -v -run '^TestConcurrentSubscribers$' ./backend/internal/system/state
NEXUS_TEST_CATALOG="$PWD/../plugin/dist/native/catalog.json" NEXUS_TEST_FILE_LOAD=90s \
  go test -count=1 -timeout=6m -v -run '^TestNativeFileLoad$' ./backend/integration
```

订阅测试让 32 个客户端同时连接、接收更新、撤销订阅并重连。协程和堆内存统计包含回环客户端。文件测试将终端和文件面板绑定到同一目标，两者各自建立 SSH 连接。测试在内存对端分页读取 4,100 个条目，记录实际枚举次数，检查传输取消、并发上传和下载、终端回显、面板重连和独立关闭。RSS、文件描述符和 CPU 时钟滴答只统计宿主子进程。

省略 `NEXUS_TEST_FILE_LOAD` 时只跑一轮并发传输。设置时按指定时长连续传输，并比较任务历史清空及积累后的快照大小、接收耗时和空闲轮询开销。指定时长达到 90 秒时还会单独测试一次超过 90 秒的持续上传，因此总用时更长。性能数值用于本机对照。

完整检查还包括竞态检测、前端、SDK 和容器测试。

```sh
gofmt -l cmd backend sdk/go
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
