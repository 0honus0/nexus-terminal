# Nexus Terminal · Go 宿主

这个开发分支将 Vue 桌面与 Go 服务构建为单个程序。首次启动使用独立数据目录。内置账户、桌面与窗口、市场、偏好设置、加密备份和会话日志。支持纯浏览器插件和 Linux 原生后端插件。SSH、SFTP、远程桌面、OIDC 和通行密钥按需从插件市场安装。九个官方插件后端使用 Rust，通过 [C ABI](docs/native-plugins.md) 独立加载，主题只包含浏览器资源。官方插件位于同级的 [plugin 仓库](../plugin/README.md)，由 `../plugin/scripts/package-all.sh` 构建。本体可以单独构建和运行。

- [构建、部署和验证](docs/host-guide.md)
- [原生插件开发、安装和空间回收](docs/native-plugins.md)
- [本体与插件边界](docs/plugin-architecture.md)
- [共享组件与独立升级](docs/ui-distribution.md)
- [内置应用与手机交互提案](docs/mobile-design.md)
