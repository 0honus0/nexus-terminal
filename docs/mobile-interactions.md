# 手机交互设计与验收清单

本文记录当前实现和回归验收目标。宿主路径相对本仓库根目录，插件小节相对插件仓库的 `plugins/<插件名>/src/browser/`。验收条目包含需要实体设备复测的场景，不能直接当作测试结果。

## P0 避免误操作和任务丢失

### 窗口与桌面

紧凑窗口使用全屏布局，标题栏提供最小化和关闭按钮，标签和插件动作沿用 dev 布局。宽屏窗口另有最大化或还原按钮。桌面通过停靠栏启动应用和切换窗口。

- **定位** `frontend/desktop/window/WindowFrame.vue`、`WindowTitleControls.vue`、`frontend/desktop/home/DesktopDock.vue` 和 `desktop-history.ts`。
- **验收** 打开文件列表和两个预览，编辑其中一个，分别返回桌面后能逐个恢复，草稿和滚动位置保留。系统返回先收起抽屉，再退出详情，最后回桌面。背景窗口不接收输入。关闭一个窗口不影响同一应用的其他窗口，未保存内容仍触发关闭检查。

### 终端输入与会话切换 · workspace

搜索期间辅助键应与远端输入隔离。切换会话后保留各自的搜索状态，关闭或挂起当前会话时优先回到最近使用的可用会话，同名会话保留稳定编号。

- **定位** `TerminalPane.vue` 的 `inputChange`、`presentation/WorkspaceSurface.vue` 的输入与辅助键状态、`use-workspace-sessions.ts` 的标签编号及最近访问记录。
- **验收** 打开搜索后按辅助键，远端收到的输入为零，关闭搜索后恢复输入。依次访问同名会话 1、3、2，关闭 2 后回到 3，编号仍为 3。返回桌面再恢复时，正常连接保持在线。

### 文件多选 · file-manager

进入多选后，底栏显示数量和批量操作入口。操作对象取自已选集合，长按未选项不隐式替换目标。删除前显示对象数量和可展开的文件名。

- **定位** `FilePane.vue` 的 `toggleMultiSelect`、`prepareContext`、`targets` 和 `entryItems`。
- **验收** 选中 A、B 后长按 C，底栏和批量确认都只显示 A、B。取消后选择保留，退出多选才清空。普通用户无需长按也能找到批量操作。

### 连接与凭据 · connections、credentials

终端、独立文件管理和远程桌面缺少认证时，在当前窗口挂载连接编辑器。保存后复核目标，取消直接回到原页面。目标和代理可分别选择或新建凭据，按协议过滤，重名时明确选择。删除时列出可辨识的连接地址或凭据名称、用户名与类型。

- **定位** connections 的 `ConnectionEditor.vue`、`ConnectionsApp.vue`，credentials 的 `CredentialPicker.vue`、`CredentialsApp.vue`。
- **验收** 两份凭据的用户名相同时不会默认取第一项。取消选择后草稿不变。同名连接仅主机尾部不同也能在确认前辨认，返回不执行删除。

### 备份恢复

选择文件后使用「预览恢复范围」，展示涉及的插件、将覆盖的表和行数，明确标出恢复后为空的表。预览不会安装插件，需预先安装同版本插件。只有最终确认使用「确认覆盖并恢复」。

- **定位** `frontend/app/backup/BackupApp.vue` 的 `inspect`、`plan.preview.tables` 和 `restore`。
- **验收** 选含零行表的备份，预览中可看清表名、行数和覆盖后果。预览、返回、取消均不提交恢复，连续点确认只提交一次。

## P1 让核心操作在窄屏和键盘弹起时可用

### 公共弹窗、菜单与安全区

窗口按宿主分档，弹窗与菜单跟随原生全屏挂载点。终端辅助键分两行显示，每行九个。

- **定位** `frontend/platform/viewport/viewport-api.ts` 的 `useVisibleViewport`、`frontend/desktop/window/WindowLayer.vue`、`frontend/ui/components/ui-dialog-geometry.ts` 和公共弹窗、选择器、菜单。
- **验收** 在 639、640、699、700 px 间调整宽度，安全区无缺失或重复。全屏中可打开下拉菜单，返回只关闭最上层并恢复焦点。320 px 下打开 RDP 证书确认，指纹可读，三项操作不截断，永久信任与单次信任可清楚区分。

### 终端手势与软键盘 · workspace

轻点普通 HTTP(S) 网址打开新标签。带显示名的 OSC 8 链接先确认实际地址。长按、拖动和远端鼠标接管时不打开链接。轻点空白仍可输入。横拖选择手柄时应保持当前行。Android 16 模拟器已覆盖 Gboard 英文连续输入、退格及换行。输入法候选词和 iOS 仍需实测。

普通滚动、文本选择和顶部下拉历史由同一处判定，识别后只分派一次。系统输入法弹出和收起时保留底部导航、辅助键盘开关和 Fn 页。辅助键盘由用户手动开关。Android Chrome 同时收缩布局和可视视口时，终端参考聚焦前的布局高度，宽度变化重置基准。双指缩放保留原输入焦点。断线后保留自动恢复，手动重连使用明确按钮。OSC 52 写入先查看来源与内容，再由用户确认本次复制。

- **定位** `input/input-gesture-api.ts`、`terminal/use-terminal-interactions.ts`、`terminal/TerminalKeyboard.vue` 和 `WorkspaceApp.vue` 的 `updateKeyboard`。
- **验收** 有历史记录时滚到顶部下拉只打开一次历史，普通滚动或选区拖动不触发。横屏中文输入时光标和最后一行可见，收键盘后恢复原高度。

### 文件浏览与编辑 · file-manager

工具栏保留新建、上传等入口。独立文件管理器的搜索入口位于状态栏。列表根据可用宽度逐列显示大小、权限、类型和修改时间。预览工具栏显示模式和编码选项。

- **定位** `FilePane.vue` 的工具栏与搜索区、`files/FileList.vue`、`FilePreview.vue` 的预览工具栏。
- **验收** 能返回上级目录。320 px 下可分辨长文件名的扩展名，工具栏不折成多行。输入时能保存，切换预览再返回，草稿仍在。

### 远程桌面 · remote-desktop

将触控模式、键盘、更多放入可移位的控制栏，断开单独分组。输入时收起顶部栏，按可视高度显示一排常用键，特殊键按需展开。键盘造成的临时画面尺寸不写入会话偏好。

- **定位** `DesktopApp.vue` 的 `hideToolbar`、`keyboardOpen` 和 `peer.resize`，`desktop.css` 的手柄与键盘定位，`RdpCertificateDialog.vue` 的信任选项。
- **验收** 能点到远端顶栏，切换全屏不误断开。360 × 800 及横屏可输入中文、发送 Esc 和 Ctrl+V。收键盘、重连后恢复原画面比例。

## P2 改善辨识、导航与操作效率

- **连接编辑**　`connections` 的 `TagPicker.vue` 和 `ConnectionRouteFields.vue`。扩大移除标签热区，区分解除关联与全局删除。按连接顺序编号跳板，提供上移、下移。验收时移除一个标签不影响其他连接，调整两级跳板后重新打开，顺序与保存前一致。
- **远程桌面缩放**　`desktop-tools` 的 `adapters/desktop-touch.ts` 中 `handle` 和 `movePointer`。双指间距变化控制本地缩放，平移控制远端滚动，越过阈值后锁定手势，提供「适应屏幕」。验收时缩放不产生滚轮或右键事件，放大后点击命中正确位置，取消手势无残留拖动。
- **市场**　`frontend/app/marketplace/MarketplaceInstalledCard.vue` 和 `MarketplaceApp.vue`。检查发现、已安装和仓库列表，确认版本、插件状态、更新和管理入口显示正常。切页或取消安装后仍能返回原条目。
- **设置**　`frontend/app/settings/SettingsApp.vue` 的 `themeOptions` 和 `frontend/ui/theme/ui-theme-api.ts`。将当前生效的主题样本与用户的明暗偏好分开标识。验收时外部主题指定深色、偏好为浅色，页面准确展示生效效果，切回内置主题后恢复偏好。
- **日志**　`frontend/app/log/LogApp.vue` 与 `LogRow.vue` 的详情区。列表突出级别、来源、时间和事件，详情接入统一返回逻辑。验收时筛选后打开长日志，返回一次回到原条目，搜索词、过滤条件与滚动位置保留。

## 自动化与设备验证

宿主运行 `pnpm test:browser`。官方插件按 `DEVELOPMENT.md` 构建，以 `plugins/workspace/tests/browser.mjs` 和 `plugins/remote-desktop/tests/browser.mjs` 检查实际安装后的界面。覆盖 320、390、639、640、699、700 px 以及桌面布局。Android 16 模拟器复测系统返回、Gboard、辅助键和文件抽屉。发布前仍需用实体设备检查 iOS Safari、Android Chrome、横屏安全区、中文候选词、多指手势、读屏焦点和放大字号。
