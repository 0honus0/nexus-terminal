# 手机交互设计与验收清单

从[手机桌面](/dist/mobile-apps.html)或[终端](/dist/mobile-apps.html?app=terminal)进入设计预览。建议先走一遍「打开终端 → 切换会话 → 返回桌面 → 恢复任务 → 关闭指定会话」，确认返回、切换和关闭的区别。

以下是待评审的交互提案，大范围改版暂缓。当前实现沿用原有桌面和操作入口，手机标题栏按设置使用 44、48 或 52 px，支持标签横向滚动，后台窗口不接收输入。终端搜索期间辅助键误发已有独立逻辑修复，仍待界面验证。其余方案待确认，验收项均未实测。源码位置以本体仓库为根，插件小节内的文件相对 `../plugin/plugins/<插件名>/src/browser/`。

## P0 避免误操作和任务丢失

### 窗口与桌面

手机采用 52 px 单行标题栏，顶部安全区另计。左侧返回桌面并保留任务，中间显示当前标题，有会话时点按切换，右侧「更多」打开底部抽屉。关闭操作单独分组，明确写「关闭会话」或「关闭窗口」。桌面任务栏只列已打开的窗口，按窗口 ID 区分同一应用的多个窗口，最近使用的排在前面。应用内不再叠加任务栏。

- **定位** `src/window/browser/WindowFrame.vue` 的标题栏、`WindowTitleControls.vue` 的标签操作、`window-api.ts` 的 `toggle`，以及 `src/desktop/browser/DesktopDock.vue` 的 `keys` 和 `DesktopShell.vue` 的 `useDesktopHistory`。
- **验收** 首次进入任务栏为空。打开文件列表和两个预览，编辑其中一个，分别返回桌面后能逐个恢复，草稿和滚动位置保留。系统返回先收起抽屉，再退出详情，最后回桌面。背景窗口不接收输入。关闭一个窗口只移除对应任务，未保存内容仍触发关闭检查。

### 终端输入与会话切换 · workspace

搜索期间辅助键应与远端输入隔离。切换会话后保留各自的搜索状态，关闭或挂起当前会话时优先回到最近使用的可用会话，同名会话保留稳定编号。

- **定位** `TerminalPane.vue` 的 `searchChange`、`presentation/WorkspaceSurface.vue` 的 `updateSearch` 和键盘 `enabled`，以及 `use-workspace-sessions.ts` 的 `removeTabs`、`reconcileSessions` 和 `WorkspaceApp.vue` 的 `tabLabels`。
- **验收** 打开搜索后按辅助键，远端收到的输入为零，关闭搜索后恢复输入。依次访问同名会话 1、3、2，关闭 2 后回到 3，编号仍为 3。返回桌面再恢复时，正常连接保持在线。

### 文件多选 · file-manager

进入多选后，底栏显示数量和批量操作入口。操作对象取自已选集合，长按未选项不隐式替换目标。删除前显示对象数量和可展开的文件名。

- **定位** `FilePane.vue` 的 `toggleMultiSelect`、`prepareContext`、`targets` 和 `entryItems`。
- **验收** 选中 A、B 后长按 C，底栏和批量确认都只显示 A、B。取消后选择保留，退出多选才清空。普通用户无需长按也能找到批量操作。

### 连接与凭据 · connections、credentials

粘贴地址匹配到多份同用户名凭据，或从管理页返回时新增多项，均要求明确选择。保留已有选择，候选项显示名称、用户名和类型。删除连接时显示完整主机与端口，删除凭据时显示用户名和类型，不展示密钥内容。

- **定位** connections 的 `ConnectionEditor.vue` 中 `applyQuickAddress` 和管理页返回监听，`ConnectionsApp.vue`、credentials 的 `CredentialsApp.vue` 中的删除确认框。
- **验收** 两份凭据的用户名相同时不会默认取第一项。取消选择后草稿不变。同名连接仅主机尾部不同也能在确认前辨认，返回不执行删除。

### 备份恢复

将选文件后的操作命名为「预览恢复范围」。预览分列要安装的插件与要覆盖的表，明确标出恢复后为空的表。只有最终确认使用「确认覆盖并恢复」。

- **定位** `src/backup/browser/BackupApp.vue` 的 `inspect`、`plan.preview.tables` 和 `restore`。
- **验收** 选含零行表的备份，预览中可看清表名、行数和覆盖后果。预览、返回、取消均不提交恢复，连续点确认只提交一次。

## P1 让核心操作在窄屏和键盘弹起时可用

### 公共弹窗、菜单与安全区

按 `src/layout/layout-api.ts` 的统一分档决定窗口布局，控件按容器宽度排版，触控热区至少 44 × 44 CSS px。短确认用底部抽屉，长表单全屏，紧凑布局禁用拖动和缩放。页脚按钮等宽，放不下时纵排。最靠屏幕边缘的一层负责安全区，输入时根据可视视口调整页脚。弹窗与菜单共用浮层挂载点，进入和退出原生全屏时同步切换。

- **定位** `src/window/browser/WindowLayer.vue` 的 `syncVisibleViewport` 和 699 px 媒体查询，`src/ui/browser/ui-dialog-geometry.ts` 与 `components/` 下的 `UiDialog.vue`、`UiSelect.vue`、`UiDropdownMenu.vue`、`UiContextMenu.vue`。
- **验收** 在 639、640、699、700 px 间调整宽度，安全区无缺失或重复。全屏中可打开下拉菜单，返回只关闭最上层并恢复焦点。320 px 下打开 RDP 证书确认，指纹可读，三项操作不截断，永久信任与单次信任可清楚区分。

### 终端手势与软键盘 · workspace

普通滚动、文本选择和顶部下拉历史由同一处判定，识别后只分派一次。系统键盘弹起时折叠次要工具，仅保留常用辅助键，底部导航与键盘共用一份安全区。

- **定位** `input/input-gesture-api.ts` 的 `useInputGestures`、`TerminalPane.vue` 的 `beginHistoryGesture` 和 `endHistoryGesture`、`workspace.css` 的底部导航与 `.workspace-keyboard`。
- **验收** 有历史记录时滚到顶部下拉只打开一次历史，普通滚动或选区拖动不触发。横屏中文输入时光标和最后一行可见，收键盘后恢复原高度。

### 文件浏览与编辑 · file-manager

固定上级目录入口，工具栏保留路径、搜索和更多。文件名占主行，大小、时间放次行，权限和类型移至详情。编辑时保存始终可见，模式和编码合并进更多操作。

- **定位** `FilePane.vue` 的工具栏与搜索区、`files/FileList.vue` 的 `tableLayout`、`FilePreview.vue` 的 `touchFooter` 和 `modeOptions`。
- **验收** 在长目录末尾无需回顶即可返回上级。320 px 下可分辨长文件名的扩展名，工具栏不折成多行。输入时能保存，切换预览再返回，草稿仍在。

### 远程桌面 · remote-desktop

将触控模式、键盘、更多放入可移位的控制栏，断开单独分组。输入时收起顶部栏，按可视高度显示一排常用键，特殊键按需展开。键盘造成的临时画面尺寸不写入会话偏好。

- **定位** `DesktopApp.vue` 的 `hideToolbar`、`keyboardOpen` 和 `peer.resize`，`desktop.css` 的手柄与键盘定位，`RdpCertificateDialog.vue` 的信任选项。
- **验收** 能点到远端顶栏，切换全屏不误断开。360 × 800 及横屏可输入中文、发送 Esc 和 Ctrl+V。收键盘、重连后恢复原画面比例。

## P2 改善辨识、导航与操作效率

- **连接编辑**　`connections` 的 `TagPicker.vue` 和 `ConnectionRouteFields.vue`。扩大移除标签热区，区分解除关联与全局删除。按连接顺序编号跳板，提供上移、下移。验收时移除一个标签不影响其他连接，调整两级跳板后重新打开，顺序与保存前一致。
- **远程桌面缩放**　`remote-desktop` 的 `adapters/desktop-touch.ts` 中 `handle` 和 `movePointer`。双指间距变化控制本地缩放，平移控制远端滚动，越过阈值后锁定手势，提供「适应屏幕」。验收时缩放不产生滚轮或右键事件，放大后点击命中正确位置，取消手势无残留拖动。
- **市场**　`src/marketplace/browser/MarketplaceInstalledCard.vue` 和 `MarketplaceApp.vue` 的 `setManaging`、`finishInstallation`。卡片直接展示启用状态、当前版本和带目标版本的更新按钮。发现页与已安装页分别保存搜索和滚动位置。验收时无需悬停即可比较版本，切页或取消安装后回到原条目。
- **设置**　`src/settings/browser/SettingsApp.vue` 的 `themeOptions` 和 `src/ui/browser/ui-theme-api.ts`。将当前生效的主题样本与用户的明暗偏好分开标识。验收时外部主题指定深色、偏好为浅色，页面准确展示生效效果，切回内置主题后恢复偏好。
- **日志**　`src/log/browser/LogApp.vue` 与 `LogRow.vue` 的详情区。列表突出级别、来源、时间和事件，详情接入统一返回逻辑。验收时筛选后打开长日志，返回一次回到原条目，搜索词、过滤条件与滚动位置保留。

## 确认后的验证范围

先在 iOS Safari、Android Chrome 上覆盖 320、360、390 CSS px 的窄屏场景及横屏，再用桌面窄窗检查分档边界与键盘操作。重点路径同时覆盖中英文、125% 字号、深色、减少动画、系统返回及软键盘。记录设备与浏览器、复现步骤和实际结果，区分预览评审与正式页面验收。
