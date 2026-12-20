# H09 本体目录与测试归属

生效 · 2026-12-20

## 背景

原来的 Go 服务装配分散在根包与 `internal/`，浏览器 SDK 入口混在前端插件框架中。按端划分后，Go 的内部包规则也能约束命令入口和测试的依赖。

## 决策

保留根目录的 Go 模块。`cmd/nexus` 管理进程并调用 [backend](../../backend/host.go) 的公开入口。服务装配、开发资源读取和发布版资源嵌入归后端，私有实现归 `backend/internal/{app,platform,plugin}`。前端源代码在 `frontend/`，对外契约在 `sdk/`。[浏览器入口](../../sdk/browser/) 显式导出现有前端契约，沿用原 npm 导入路径。

Go 包测试紧邻实现。需要导入内部包并共用完整宿主的测试在 [backend/integration](../../backend/integration/)，测试用 SSH 服务随该套件维护。前端、工具链和独立 SDK 消费方的测试按运行方式放在 [tests](../../tests/)。跨端共用的契约样例放在 `tests/fixtures/`。

## 取舍和复审

Go 的嵌入路径不能向上访问。开发站点继续读取 `dist/frontend`，打包脚本将压缩资源写入 `backend/dist/bundle`，本地构建与镜像复用该目录。调用 Go 宿主的代码需从模块的 `/backend` 包导入。验证[后端依赖](../../backend/architecture_test.go)、[前端与 SDK 边界](../../tests/unit/tooling/module-boundaries.test.ts)、[测试入口](../host-guide.md#验证)和两仓 CI 的打包路径。
