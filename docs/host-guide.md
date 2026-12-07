# Nexus Terminal 本体

## 简介

Nexus Terminal 在浏览器中提供桌面、窗口和插件市场。SSH 终端、文件管理、远程桌面和扩展登录方式通过插件安装。 [插件仓库](https://github.com/0honus0/nexus-plugin)

## 功能

- **桌面与窗口**。排列、固定和调整应用卡片，在窗口中打开应用与标签页。编辑桌面时，把卡片拖到左右边缘稍作停留即可翻到相邻页，松手后放到对应格位附近。聚焦移动按钮后也可以用 `Page Up`、`Page Down` 跨页移动。
- **账户与设置**。设置管理员密码，选择界面语言和主题，保存桌面偏好。窗口与弹窗的标题栏高度可分别调节。通行密钥与 OpenID Connect 由插件提供。
- **插件市场**。浏览官方或自定义仓库，按清单预览安装、更新及其依赖，管理已安装插件的启用状态。
- **备份与恢复**。使用密码导出插件声明的数据，预览恢复涉及的数据表和插件版本，再确认恢复。
- **日志**。浏览和筛选当前浏览器会话的日志。宿主负责显示操作通知。

## 部署与开发

使用 Docker Compose 启动正式镜像。默认端口为 `18111`，数据存放在 `./data`。首次打开页面时创建管理员账户。通过支持 WebSocket 的 HTTPS 反向代理对外提供服务。当前首版部署使用空数据目录。 [Compose 配置](../docker-compose.yml)

```sh
docker compose up -d
```

自定义镜像或端口时，将 `.env.example` 复制为 `.env` 后修改对应变量。 [环境变量示例](../.env.example)

启用远程桌面插件的 Guacd 模式时，取消 Compose 文件中 `guacd` 服务的注释，在 `.env` 中设置 `NEXUS_GUACD_HOST=guacd`，再执行 `docker compose up -d`。Guacd 通过 Compose 网络提供 `4822` 端口。接入已有 Guacd 时，在 `.env` 中填写 Nexus 容器可访问的 `NEXUS_GUACD_HOST` 和 `NEXUS_GUACD_PORT`。

本地开发使用 Node.js 26.13.1 和 pnpm 12.18.0。安装依赖后，在两个终端分别启动后端和前端，默认端口为 `9999` 和 `9998`。

```sh
pnpm install --frozen-lockfile
pnpm start:backend
pnpm start:frontend
```

两仓使用同一套 Prettier 和 ESLint 规则。运行 `pnpm check` 进行类型和格式检查，修改公共规则后用 `pnpm pack:format` 更新插件仓的工具包。

### 本地目录插件

测试 Node 插件时，先构建插件，再通过 `PLUGIN_DIRECTORIES` 启动后端。该变量是插件目录的 JSON 数组。目录可用绝对路径或相对于后端工作目录的路径，目录中的 `package.json` 声明 `nexus.entry.backend`。

```sh
pnpm --dir ../nexus-plugin/plugins/passkey build
DATA_DIRECTORY=.data/passkey-dev \
  PLUGIN_DIRECTORIES='["../nexus-plugin/plugins/passkey"]' \
  pnpm start:backend
```

示例使用独立数据目录和默认端口 `9999`。后端接口、状态和插件间依赖可直接用开发目录验证。把待测插件及所需依赖的目录一并传入，改动后重新构建并重启后端。

验证桌面应用或登录界面时，将本地构建产物打成插件包，通过本地测试仓库在市场安装。宿主根据安装记录发布浏览器入口。

### 窗口操作提示

通过 `view.registerActions` 登记顶栏按钮时，可以为说明按钮提供 `tooltip.text`。本体在悬停、键盘聚焦或点击时展示文字，按换行分隔多项信息，并使用 `label` 作为无障碍名称。插件可通过 `tooltip.onOpenChange` 跟随提示的可见状态更新数据。 [SDK 契约](../src/window/browser/window-plugin-api.ts)

### 浏览器恢复

`ctx.app.lifecycle.state` 提供只读的前台与联网状态。用 `ctx.app.lifecycle.onResume(恢复函数, view.signal)` 订阅页面回到前台且联网的时机。关闭窗口或停用插件会解除订阅。插件根据自己的会话状态决定恢复动作。 [SDK 契约](../src/app/browser/app-lifecycle-api.ts)

浏览器插件可以在 `ctx.app.log.report` 的可见读取失败事件中传入 `retry: { signal, run }`。由本体通知显示「重试」，每次点击执行一次 `run`，再次读取失败时抛出异常即可重新显示通知。使用本次读取所属的视图或依赖信号，释放后通知会自动撤下。 [SDK 契约](../src/log/browser/log-api.ts)
