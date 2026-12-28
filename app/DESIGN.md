# Farrier — Project Lucent UI Contract

Core version: 0.3.0-draft  
Token schema: 1  
Project: **Farrier**（本机软件更新器）  
Platforms: **macOS 桌面（MyGo 原生 `ui`，Go）**；Windows / Linux 复用同一份 `app/` 视图  
Resolved token SHA256: `8cd21c20725b48360e727a369511e334ccb586796ab8028f1a46e1381a6e4cb9`

Farrier 的界面遵循 lucent-ui 0.3.0-draft 的设计语言，但保持原生：不是 Web 页面，不使用任何第三方商标、素材或图标。所有玻璃/色彩语言都来自 `app/tokens.resolved.json` → `app/lucent_tokens_gen.go`（由 `scripts/gen_lucent_go.py` 确定性生成，禁止手改）。

## 1. Product frame

- **Primary users and tasks**：macOS 普通用户与开发者；打开窗口后一眼看清「有几个 App 可更新」，选中某个 App 查看版本/体积/上次检查时间/更新说明/历史，然后「更新到 X」「跳过此版本」或「全部更新」；遇到 ad-hoc 身份拒绝时可在风险说明后选择是否继续安装；权限缺失时在「设置」里完成引导；日常偏好（外观明暗/跟随系统、登录启动、启动自动检查、更新后重开、使用系统代理、临时目录、保留旧版本备份）和诊断都在「设置」与「更新记录」。
- **Brand attributes and protected identity assets**：Farrier（蹄铁匠）——稳、克制、可靠；品牌标记是自绘马蹄铁 `icoMark` + 靛蓝/鸢尾品牌色（`brand.fill`/`brand.text`，浅色 `#4640B8`、深色 `#BDB8FF`）。应用图标为同一身份的自绘 SVG 渲染图（`app/resources/icon.svg` → `app/resources/icon.png` 1024×1024）：靛蓝渐变圆角方块 + 淡紫白马蹄铁 + 4 个钉孔，由 MyGo 构建自动生成 `.icns`。不借用 Apple 或任何第三方商标、图标、文案。
- **Content/data density**：`regular`（桌面窗口 1060×700 默认，最小 860×600）。
- **Inputs**：鼠标指针（hover / 右键上下文菜单 / 滚轮）、键盘（列表方向键、`Cmd+R` 检查更新、`Cmd+Shift+U` 全部更新）、触控板；菜单栏托盘（打开 / 检查更新 / 退出）。
- **Supported viewports/windows**：默认 1060×700，最小 860×600；侧栏固定 304 DIP（内容区 272），右侧内容区自适应。
- **Localization and RTL requirements**：当前文案为简体中文；布局使用逻辑方向（Row 顺序），未做 RTL 镜像验证（见 §7）。
- **Accessibility requirements**：遵循 `core/accessibility.md` 的角色对比度（token 审计 PASS）；状态绝不只靠颜色（状态徽章 = 实色底 + 符号 + 文字）；所有可交互控件有可读标签（`Label`）；列表、搜索框、按钮支持键盘焦点；`Reduce Motion` / `Reduce Transparency` 有替代路径。

## 2. Information architecture

- **Navigation model**：窗口使用 `mygo.TitleBarHidden` 隐藏系统标题栏，Air 根层通铺到窗口顶部（含红绿灯背后）；红绿灯通过 `mygo.WindowOptions.TrafficLightPosition` 定位在距窗口左、上边缘各 **16 DIP**（对齐 lucent-ui `regular` 的 `screenMargin`，与侧栏 16 DIP 内容边距同一条网格；按钮为系统原生 12 DIP 圆形与系统间距），不再贴角落。左侧栏与右侧页面仍通过 `c.TitleBar()` 动态顶部内边距避让红绿灯（`TitleBar.Bottom + 8`），侧栏空白区、右侧页面顶部空白区与页面标题均可拖窗（`DragWindow()` 覆盖三个页面根 Column）。左侧栏常驻 = 「待更新」概览卡（侧栏顶部 48 DIP 留白避开红绿灯；品牌名/版本移到「关于与诊断」） + 搜索框 + 三段筛选（全部 / 已跳过 / 可更新，带计数与滑动选择透镜；透镜无左右内缩，与列表选中/悬浮行同宽对齐）+ 列表工具条（计数 + 排序菜单）+ App 列表 + 底部两个页面入口（更新记录 / 设置；设置仅在 App 管理权限或安装助手异常时显示状态圆点）。右侧为主工作区。
- **Primary screens**：
  - **更新中心**（`pageMain`）：顶部标题 + 摘要行 + 「检查更新」+「全部更新 (N)」；下方 = 选中 App 详情（Hero 卡、进度卡、更新说明、该 App 更新记录）或空态卡。
  - **更新记录**（`pageHistory`）：全部 App 的最近更新尝试（返回更新；侧栏按钮再次点击也返回）。
  - **设置**（`pageSettings`）：采用响应式双列卡片布局（`Columns(RepeatAutoFit(Fr(1).Min(320)))`，默认 1060 窗口并排、窄窗自动单列）——**通用**与**存储与清理**并排（每张卡 16 DIP 内边距、20 DIP 圆角、小图标标题；行间只用留白与 4 DIP 间距分组，不再绘制横贯细线）；下方通栏**权限与助手**健康条，再下方通栏**关于与诊断**。**通用**：外观三段选择（跟随系统 / 白天 / 黑夜，`SegmentedBase` + 品牌滑动透镜）与登录时启动 / 启动后自动检查更新 / 更新完成后重新打开 App / 使用系统代理四个开关，改动即保存；**存储与清理**：临时文件目录标题行内联占用、目录栏（路径 + 默认/自定义标签）、更改… / 恢复默认（仅自定义）/ 打开 / 清理；旧版本备份设计为卡内 `surface.soft` 圆角 12 DIP 的独立分组块：首行「保留旧版本备份」+ 开关，次行 `3 份 · 356.0 MB` / `暂无备份` + 清理备份，替代原来的细线分隔；**权限与助手**：两列 `surface.soft` 状态磁贴（28 DIP 图标色块 + 名称 + 24 DIP 徽章，三者共用同一垂直中心线），正常时只显示名称与「已就绪」不显示路径等技术细节，异常时在项内显示失败说明；App 管理权限失败时额外展开单行引导条与「打开系统设置 / 重新检查」；**关于与诊断**：版本、GPL 说明、复制诊断信息 / GitHub 仓库按钮与 token 指纹；不再展示完整 8 项自检或展开/收起控件，仅当其它 doctor 检查出现 warn/fail 时才在卡底以 `surface.soft` 分组块列出「需要处理」项（权限与助手不重复，同样不使用细线）。权限状态异常时启动仍直接落到本页，通栏权限卡在默认窗口首屏可见。
- **Global primary action**：`全部更新 (N)`（品牌实底按钮）；次主操作 `检查更新`（中性按钮）。
- **Independent task regions and local actions**：详情 Hero 的 `更新到 X` / `跳过此版本` / `取消跳过`；失败进度卡仅在 `AdHocIdentityRefusal()` 为真时显示「继续安装…」，点击弹 `ui.AlertDialog`（取消 / 仍然继续安装，破坏性样式），确认后以 `AllowUnverifiedIdentity=true` 重试；行右键菜单（更新到 / 跳过 / 取消跳过 / 上次检查 / 复制 Bundle ID）；设置页通用开关、`更改…` / `恢复默认` / `打开` / `清理` / `保留旧版本备份` / `清理备份`；权限卡 `打开系统设置` / `重新检查`；关于卡 `复制诊断信息` / `打开 GitHub 仓库`（无完整自检明细）。

## 3. Overrides

差异只声明在 [`app/lucent.overrides.json`](lucent.overrides.json)，由 lucent-ui 的 `scripts/resolve_tokens.py` 解析并跑完整对比度审计（含组合对比度）。

| Role/group | Project value/reason | Core role preserved? |
|---|---|---|
| `brand.text` / `brand.fill` / `brand.onFill` | 浅色：text/fill `#4640B8`（鸢尾靛蓝）、onFill `#FFFFFF`；深色：text/fill `#BDB8FF`（淡紫）、onFill `#17181D`。替换原棕色，保持品牌色选中行/主按钮的辨识度，并通过解析器的完整对比度审计 | Yes |
| `air.base/ice/warm/mint` | 浅色微调 `air.warm #F1EEFA`、`air.mint #E9F2F1`（去掉米棕/绿偏色）；深色 `air.base #0E1017`、`air.ice #131C2E`、`air.warm #181727`、`air.mint #111F27`（冷调墨蓝/紫黑空气层，去掉原棕/绿斑驳）。均为背景层角色，不影响文本对比度审计 | Yes |
| Typography | 不覆盖，沿用 core desktop 角色（Display/ScreenTitle/Section/CardTitle/Body/Caption/DenseMetadata/Metric） | Yes |
| Density | 不覆盖，`regular` | Yes |
| Radius | `hero 24 / card 20 / panel 16 / tile 12 / small 8`——比默认更圆润的桌面卡片层级 | Yes |
| Business status colors | 不覆盖；positive/negative/warning/info 全部来自 core 语义色 | Yes |
| `x-` extensions | 未使用 | — |

受保护的无障碍阈值、弹簧/缓动规范与 Reduce Motion 行为不是项目可覆盖项。dark 主题的 `selection.fill`（浅色透镜 `#E8EBF2`、`onFill #17181D`）是 core 声明的角色，项目不覆盖。

## 4. Layer mapping

- **Air surfaces**：窗口根层 `styleAir` = 135° Oklab 线性渐变（`air.base → air.ice → air.mint`）+ 三个大范围径向柔光（`air.warm` / `air.ice` / `air.mint`）；静态绘制一次，不参与动画。系统标题栏隐藏后根层覆盖整个窗口（包括顶部红绿灯区域，作为「通铺」底色）。
- **Opaque/nearly opaque Content surfaces**：内容卡（Hero、说明、进度、更新记录、空态、设置卡等）使用 `surface.content`（`cSurface`，直接不透明）；小控件/标签用 `surface.raised`（`cSurfaceSoft`）。详情 Hero 与空态卡使用 `surface.content @ 0.94` 的近不透明底——这是「近不透明」允许的下限，下面没有嵌套玻璃。
- **Translucent Control/overlay surfaces**：仅侧栏使用 `surface.overlay`（`cOverlay`，浅色 0.72 半透明），并且只有这一层；控件状态使用 `control.hover/pressed/disabledFill/disabledText`；选中行使用品牌角色 `brand.fill/onFill`（浅色靛蓝 `#4640B8`、深色淡紫 `#BDB8FF`，均通过对比度审计；不再用 core 近黑 selection.fill）；行 hover 是独立绝对定位半透明层，只在未选中时显示，选中行悬浮不再叠灰；浮层菜单/提示由 MyGo 原生 popover 绘制，消费映射后的 `ui.Theme`。
- **Reduce Transparency substitutions**：`a.material(solid, translucent)` 读取 `ctx.Preferences().ReduceTransparency`；开启时侧栏回退为不透明 `cOverlay` 实色，不再透出 Air。
- **Places where nesting glass is explicitly avoided**：内容卡内不再包任何半透明面板；列表行 hover 用半透明色叠加但不新建材质层；更新说明 `markdown.View` 直接画在 Content 卡上（HTML 先转换为 Markdown，纯文本用 `ui.Text`，仅 URL 显示为带「查看更新说明」按钮的链接卡）；品牌 emblem/tile 是不透明渐变方块，不是玻璃。

## 5. Component inventory

| Component | Implementation | States complete | Keyboard/reader | Golden ID | Status |
|---|---|---|---|---|---|
| Button / async button | `app/theme.go` `btnPrimaryStyle`/`btnSecondary`/`btnGhostStyle`/`btnChipStyle`/`btnNavStyle`（hover/pressed/disabled/focus 走 MyGo 控件状态；`transPress` 按压反馈）；`app/detail.go` 暂停/继续下载/取消更新（32 DIP 次按钮 + Tooltip）；`app/view.go` `mainHeader` 批量暂停/继续全部/取消全部 | default / hover / pressed / disabled / busy（检查中 spinner） / 下载暂停 / 批量暂停 | MyGo 按钮原生可聚焦；标签 `Label(...)`；测试 `TestCheckUpdates`、`TestUpgradeOneWithProgress`、`TestKeyboardShortcuts`、`TestSingleUpgradePauseResumeAndCancel`、`TestBatchPauseResumeAndCancelAll` | BTN-01..07 | pass（无窗口结构/交互）；视觉 golden unverified |
| Card / metric | `app/theme.go` `styleCard`/`styleCardQuiet`/`styleSection`/`styleCardTitle`；`app/view.go` `heroCard`（通铺 `heroWash` 横向品牌淡染 + `heroHalo` 右上径向柔光，整卡圆角裁切，无独立色块边界；`lucentType.Metric` + `ContentTransition` numeric）；`app/detail.go` `detailHero`/`versionMetric`（左右各 120 DIP 定宽、内容居中，中间 24 DIP 定宽箭头容器配 18 DIP 自绘 `icoArrow`，箭头始终位于两版本块视觉中点）/`metaChip` | 有数据 / 空 / 错误 / 更新中 / 失败 / 白天·黑夜 | 语义标题层级；状态徽章带符号+文字 | CRD-01、MET-01 | pass（结构）；视觉 golden unverified |
| Input / search | `app/view.go` `searchField`（`ui.SearchField(a.query)`，Label「搜索 App」，占位「搜索 App、Bundle ID 或来源」）；标签样式 | 空 / 有查询 / 无匹配（`emptyListText`、`emptyDetail`） | 可聚焦输入；`TestSearchFiltersList` | INP-01..03 | pass |
| Navigation | `app/view.go` `sidebarFooter`/`navButton`/`toggleNav`；`app/pages.go` `pageSubHeader`（返回更新） | 默认 / 当前页高亮（`a.page` 绑定色）/ 设置异常圆点 | 按钮标签；再次点击当前入口返回更新；`TestHistoryPage`、`TestSettingsPageOnboarding` | NAV-01..03 | pass |
| List / table | `app/view.go` `appList`（`ui.List` 虚拟列表，`.Select(a.selected)` 键盘导航，`.RowLabel`，`.Scrollbars(false)` 隐藏滚动条滑块但保留滚轮/键盘滚动）、`appRow`（选中态用 `brand.fill/onFill`；hover 半透明层仅在未选中时显示；34 DIP 真实 App 图标，读不到 bundle 图标才回退首字母；`RowStyle` 无水平内边距，使选中透镜与悬浮层占满 271 DIP 列表宽度，与上方搜索框、三段筛选控件及卡片左右边齐平；行 `OnClick` 在设置/历史页点击任意 App 都切回更新中心并定位详情，包括已选中行）、`app/appicon.go`（`internal/appicon` 解析 Info.plist / `.icns` 的 PNG，legacy 用 sips，按路径缓存 128px 位图）、`rowTrailLabel`、`rowMeta`；`filterTabs`（`SegmentedBase` + 真实滑动透镜；顺序 全部 / 已跳过 / 可更新，默认选中「可更新」；组内无左右 padding，透镜宽 271/3=90.33 DIP，`tab*filterSegmentWidth` 定位，覆盖三段外边缘时与列表行左右边完全对齐）；排序 popover（按钮直接显示当前规则 + 升/降序图标，再次选择同一规则切换方向；左侧只保留 App 数量）；行尾状态固定 78 DIP 右对齐并启用等宽数字；行上下文菜单；`app/pages.go` `historyPage`/`historyPageRow` | 全部 / 已跳过 / 可更新 / 搜索无匹配 / 空检查 / 行更新中 / 行失败 / 排序 4 种 | 方向键切换选中（`TestKeyboardListNavigation`）；`RightClick` + `ChooseMenuItem`（`TestRowContextMenu`）；`RowLabel`（名称+版本行）；`TestAppIconFromBundleWithFallback`、`TestBuildRowsCarriesBundlePath`、`TestFilterOrderAndRowAlignment`、`TestSourceLabelOnlyWhenRelevant` | LST-01..08 | pass（结构/键盘/菜单）；视觉 golden unverified |
| Settings | `app/settings_view.go` `settingsPage`/`settingsCard`/`settingsDivider`/`settingsAppearanceRow`；`app/theme.go` `styleSwitchRow` 等；`app/system.go` 登录项/目录选择/打开目录/原生外观 `SetAppearance` 抽象；`app/settings_actions.go`（`applyThemeForAppearance`/`applyAppearance`/`onAppearanceChange`/`onUseSystemProxyChange`） | 默认 / 自定义目录 / 权限异常引导（权限卡前置） / 自检折叠·展开 / 清理中·完成 / 登录项切换 / 外观：跟随系统·白天·黑夜 / 系统代理开关 | `ui.Switch` 带 Label；`ui.Button` 标签；`SegmentedBase` 带 Label「外观」；`TestSettingsPageOnboarding`、`TestSettingsDiagnosticsFold`、`TestSettingsGeneralToggles`、`TestSettingsLaunchAtLogin`、`TestSettingsStorageCard`、`TestSettingsBackupsToggleAndClean`、`TestSettingsClickAppOpensDetail`、`TestSettingsAutoCheckOnLaunch`、`TestSettingsAppearanceMode`、`TestSettingsDarkPreferenceAppliesOnOpen`、`TestSettingsUseSystemProxy`、`TestAppIconFromBundleWithFallback`、`TestBuildRowsCarriesBundlePath` | SET-01..05 | pass（结构）；视觉 golden unverified |
| Chart | 未使用 | — | — | — | not applicable |
| Toast / dialog | 原生 `ctx.Toast`（检查完成、已复制 Bundle ID、已复制诊断信息、已清理缓存等）；原生 `ui.AlertDialog` 用于 ad-hoc「仍然继续安装」破坏性确认；popover 菜单与提示气泡走 MyGo 原生 | 信息 / 确认 | `TestSortMenu`、`TestRowContextMenu`、`TestContinueAfterAdhocIdentityRefusal`、`TestSettingsStorageCard` | FDB-01..03 | pass（结构）；视觉 golden unverified |
| Loading / empty / error | `app/theme.go` `Spinner` 映射；`app/view.go` `banner`、`emptyDetail`、`bigEmptyCard`；`app/detail.go` `progressArea`/`stepChip`/`progressSteps` + ad-hoc 失败「继续安装…」+ 单 App 暂停/继续下载/取消更新控件 + 批量头部「暂停全部 / 继续全部 / 取消全部」；`app/errors.go` `friendlyError` 统一把原始报错映射为简短中文原因（详情卡、活动区、更新记录） | 初始未检查 / 检查中 / 空 tab / 搜索无匹配 / 无数据库 / 升级中 / 下载暂停 / 批量暂停 / 取消中·已取消 / 升级失败 / ad-hoc 可继续失败 / 硬失败 / 权限异常引导 / 自检就绪 | 文案与符号并存；`TestCheckUpdates`、`TestNoDatabase`、`TestSettingsPageOnboarding`、`TestSettingsShowsOnlyActionableIssues`、`TestUpgradeAllOneFails`、`TestContinueAfterAdhocIdentityRefusal`、`TestOtherFailuresDoNotOfferContinue`、`TestSingleUpgradePauseResumeAndCancel`、`TestSingleUpgradeCancelWhileDownloading`、`TestBatchPauseResumeAndCancelAll`、`TestContinueAlertDuringRunningBatchIsQueued` | STA-01..15 | pass（结构/状态切换）；视觉 golden unverified |

状态图库（headless `ui.Tester` CPU 栅格化，非桌面截图、非桌面操控）：[`docs/ui/gallery/`](../docs/ui/gallery/)（20 张，见 `docs/ui/golden-manifest.json`）。生成命令：

```sh
cd app && FARRIER_GALLERY_DIR=../docs/ui/gallery go test -count=1 -run TestGallery .
```

## 6. Motion mapping

五类共享语义的一一落点（时长来自解析后的 motion token：press / hover / value / expand / toast / reveal / hero / ambient / spinner / skeleton）：

- **Selection lens**：① 三段筛选的滑动透镜——单个真实 `ui.Box` 绝对定位，宽 `filterSegmentWidth = 271/3`，用 `ui.AnimateTo(float32(tab)*filterSegmentWidth, transLens)` + `ui.LivePose`，spring 280ms / bounce 0.14，切换 tab 时从旧段滑到新段，不是三段各自闪一下；透镜与筛选控件无左右内缩，与列表选中/悬浮层左右边对齐；② 设置页外观三段选择复用同一透镜（74 DIP 段宽、spring 280ms/bounce 0.14）；③ App 列表选中行——`ui.List.Select(a.selected)` + `SelectionColor/SelectionTextColor`（`brand.fill/onFill`：浅色靛蓝透镜、暗色淡紫透镜），行内容通过 `lr.Selected()` 在选中时翻为 `brand.onFill`，让选中行读作一整块品牌色透镜；hover 层在选中时隐藏。
- **Press light**：所有按钮样式带 `ui.Animate(transPress)` + `s.Pressed(s.Scale(0.97), s.Y(0/+1))`（主/次按钮上浮 -1 → 按下回 0 并缩到 0.97），hover 用 `transHover` 变色；卡片不假装可点击（详情卡无 hover 反应）。
- **Numeric morph**：侧栏「待更新」大数字与详情 Hero 的版本号、进度百分比、阶段文本使用 `ui.ContentTransition{Numeric:true}` / `{Morph:true}`（`animValue` spring 300ms / bounce 0.10），只在数值变化时对变化区域做数字形变，不重播整页入场。
- **Hero continuity**：详情 Hero 的 App 名称 `ContentTransition(contentHero)` + `ui.Animate(detailTitleTransition)`（`Match:"detail-title"`，`animHero` spring 420ms / bounce 0.05）；切换选中 App 时标题作为同一身份从旧位置形变到新位置；被中断（连续快速切换）由 MyGo 动画系统接管。
- **Local ambience**：仅侧栏「待更新」卡的两层通铺品牌光——`heroWash`（90° 线性渐变，0 → 0.035 → 0.07 品牌色 alpha）与 `heroHalo`（中心 `(0.86, 0.18)`、半径 215 DIP 的径向渐变，0.12 → 0.045 → 0，均在层内收敛到透明，不会出现矩形裁切边界）；两层铺满整张卡片并由 `s.Overflow(Clip)` + `s.Radius(lucentRadius.Panel)` 按卡形裁切；颜色全部来自 `cBrandFill` 角色而非硬编码，浅色靛蓝淡染、深色淡紫柔光，两个模式都自然融入 `cSurface` 卡面。仅 `heroHalo` 用 `ui.LiveOpacity(ambientPulse(loop))` 改变 opacity（`ui.Loop(seconds(AmbientMs), EaseInOut)`，只影响重绘、不改布局/几何）；`Reduce Motion` 时 `ui.Loop` 停在终点，柔光静止——信息与任务不变。
- **Settings / confirm feedback**：`ui.Switch` 与 `ui.Button` 沿用 MyGo 原生控件过渡（开关滑块、按钮按压 `transPress`、`AlertDialog` 原生入场）；本轮没有新增自定义动画，设置页只复用既有 token，不引入新的时长/弹簧。
- **Decorative degradation order**：先去掉/静止局部柔光与渐变光晕 → 缩短/取消弹簧改为淡入（Reduce Motion 由 MyGo 统一接管）→ 去掉 hover 颜色过渡；语义反馈（选中、进度、错误、焦点环）始终保留。
- **Reduce Motion behavior**：`ui.Loop` 停在终点；`ui.AnimateTo`/`ContentTransition`/弹簧在 Reduce Motion 下由 MyGo 变成即时或淡化；`TestReduceMotionAndDarkStillWork` 在 `ReduceMotion:true` 下验证全部关键信息与操作可达。
- **Reduce Transparency behavior**：侧栏从 0.72 半透明 `surface.overlay` 切换为实色 `surface.overlay`（`a.material`），内容层级不变。

120fps 是工程目标，不是已认证结果：本机尚未采集 Release 设备帧时间/掉帧轨迹，详见 [`docs/ui/motion-benchmark.md`](../docs/ui/motion-benchmark.md)（状态 `unverified`）。

## 7. Verification record

| Layer | Command/evidence | Result |
|---|---|---|
| Token resolution + audit | `python3 /Users/eason/.agents/skills/lucent-ui/scripts/resolve_tokens.py --overrides app/lucent.overrides.json --check` → `PASS: override is compatible; sha256=8cd21c20…e4cb9`（品牌与空气层新色通过审计）；`audit.py --self-check` → `PASS: 733 static checks; minimum contrast 4.54:1 (light.control.disabledText)`；`resolve_tokens.py` 重复输出与仓库文件逐字节一致 | **pass**（静态令牌审计；不代表视觉/无障碍认证） |
| Generated drift | `python3 scripts/gen_lucent_go.py --check` → `PASS: … matches tokens`；CI `ci.yml` 已加同命令 | **pass** |
| Platform compile/typecheck | `gofmt -l cmd internal app recipes` 干净；`go vet ./...`；`(cd app && go tool mygo vet .)`（MyGo 原生 lint：禁止 view body 内读信号、禁止 Hover 内绑定函数等）；`go test -count=1 ./...`（`app` 35 个无窗口测试 + 1 个可选状态图库渲染测试；`internal/unpack` 新增 tar.xz / tar.gz 解包测试；另含 `internal/changelog`、`internal/appicon`、`internal/settings`（含外观/系统代理默认值）、`internal/sysproxy`（scutil HTTP/HTTPS/SOCKS/PAC 解析与传输层）、`verify` 放行、`engine` 设置/缓存/备份清理与代理客户端选择单测、`update` 清理单测）；三端交叉编译 | **pass** |
| Visual goldens | 状态图库 20 张由 `ui.Tester.Image()`（CPU 栅格化、固定时钟）生成并人工目检，含通铺标题栏、无品牌头侧栏（48 DIP 顶部留白）、靛蓝/淡紫品牌色选中行与新暗色空气层（暗色英雄卡柔光收敛）、定宽版本列与垂直居中箭头、ad-hoc 继续安装（简洁中文原因 + 短说明）与确认弹窗、存储与清理（临时文件 + 备份占用）、HTML 更新说明渲染、网页更新说明链接卡、纯文本换行、暗色设置页外观选择与系统代理开关（GAL-17）、单 App 暂停与批量暂停（GAL-18/19）、排序控件降序状态（GAL-20）；未建立跨机器像素 golden 对照与阈值；hover 指针态无桌面截图，运行时目检 unverified | **unverified**（图库为评审证据，不是像素认证） |
| Keyboard + screen reader | 键盘：方向键列表导航、`Cmd+R`、`Cmd+Shift+U` 有无窗口测试；VoiceOver/NVDA 实机朗读未测 | **unverified**（键盘结构 pass，读屏实机 unverified） |
| 200% text/zoom + RTL/long text | 未做缩放/长英文/RTL 实机验证 | **unverified** |
| Reduce Motion/Transparency | 无窗口测试覆盖 `ReduceMotion:true`、`Dark:true`、`ReduceTransparency:true` 的信息与操作可达；真机系统开关未人工确认 | **pass（无窗口） / 真机 unverified** |
| Rich motion / 120fps | 未采集 Release 设备 trace / P95 / 掉帧 | **unverified** |

## 8. Migration

- **Previous core version**：无（Farrier 首次接入 lucent-ui 0.3.0-draft；此前 UI 是临时手写主题，无 token 来源）。
- **Token diff reviewed by**：项目所有者（本轮）；覆盖 `brand.*`（靛蓝/淡紫）、`air.*`（浅色/深色冷调空气层）与 `radius.*`，其余继承 core；选用新品牌色后用 `resolve_tokens.py` 重新生成并审计通过。
- **Component behavior changes**（旧 → 新）：
  - 布局：单栏「左侧列表 + 右侧详情」保留，但窗口 880×580 → 1060×700（最小 700×460 → 860×600）；新增侧栏概览卡、搜索、排序、底部两个页面入口。
  - 分段筛选：旧原生分段 → `SegmentedBase` 三段 + 真实滑动选择透镜 + 计数。
  - 详情：旧纯文本块 → Hero 卡（品牌 tile、标题 morph、版本度量、体积/时间芯片、状态徽章、主次按钮）+ 进度卡（4 步 chip + 进度条）+ 更新说明卡 + 该 App 更新记录卡。
  - 权限：旧独立「权限」顶栏按钮 → 侧栏「权限与自检」页 → 侧栏「设置」页：响应式双列卡片（通用 / 存储与清理 / 权限与助手 / 关于与诊断），完整自检不再展示、只列待处理问题；权限异常时仍直接落到设置页引导。
  - 窗口：显示系统标题栏 → `mygo.TitleBarHidden` 通铺，Air 背景到顶部，可拖窗；红绿灯 `TrafficLightPosition{16,16}` 对齐 16 DIP 窗口边距网格。
  - 列表：首字母占位 → 真实 App 图标（bundle `.icns` → PNG，128px 缓存，详情 Hero 54 DIP 同源）；隐藏列表滑块；选中透镜水平铺满列表，与卡片左右边对齐（去掉 RowStyle 水平 padding）。
  - 图标：MyGo 默认占位图标 → 自绘马蹄铁应用图标（`app/resources/icon.png` / `icon.svg`）；本轮随品牌色更新为靛蓝渐变底 + 淡紫白马蹄铁。
  - 校验：ad-hoc 无源签名 identity 拒绝保持默认 fail；仅此一项失败时 UI 提供风险确认后「继续安装…」，CLI 提供 `--allow-unverified-identity`；其余硬校验失败仍不可绕过。
  - 新增设置存储：`internal/settings` 读写 `config.DataDir()/settings.json`（JSON，原子写入；缺失/损坏回默认；旧文件缺字段时保持新默认值），`engine.Open` 应用 `cache_dir` / `auto_check_on_launch` / `relaunch_after_upgrade` / `keep_backups` / `appearance` / `use_system_proxy`；外观（跟随系统/白天/黑夜）立即切换 MyGo 主题与原生外观并在下次启动保持；「使用系统代理」默认开启，引擎每次检查/升级按开关构造带 `internal/sysproxy` 传输层的源/下载客户端（macOS 读 `scutil --proxy` 的 HTTP/HTTPS/SOCKS 代理，PAC 自动配置暂不解析；关闭则直连）；「清理」只清 downloads/staging，保留 github ETag 缓存；升级成功默认删除旧版本备份（`--keep-backup` 或设置开关可保留最近一份），下载/暂存目录在成功、失败或校验失败后自动清理。
  - 新增页面「更新记录」：全部 App 的最近更新尝试（来自 `store.AllHistory` / `engine.HistoryAll`，只读）。
  - 新增交互：搜索（名称/Bundle ID/来源）、4 种排序、行右键菜单、`Cmd+R`/`Cmd+Shift+U` 快捷键、上下文菜单复制 Bundle ID。
  - 业务逻辑：`internal/engine` 追加 `History`/`HistoryAll`（M9）、`Settings/SaveSettings/CacheUsage/CleanCache/DoctorAt`（本轮）；`verify`/`update`/`engine`/`cli` 增加显式 `AllowUnverifiedIdentity` 传递；升级、跳过、校验、helper 替换主路径不变。
- **Regenerated files**：`app/tokens.resolved.json`、`app/lucent_tokens_gen.go`（sha256 `8cd21c20…e4cb9`；生成文件，不手改）；应用图标 `app/resources/icon.png` 由 `icon.svg` 经 `rsvg-convert` 重渲染。
- **Evidence invalidated by this upgrade**：旧 `app/view_test.go` 的界面断言全部重写（fakeBackend 补 `History`/`HistoryAll`）；旧截图/旧视觉证据作废；本轮未发版（版本号、tag、Release 均未动）。
- 更新说明归一化（2026-12-26）：新增 `internal/changelog.Prepare`：Markdown 原样渲染（保留软换行），HTML 片段/完整文档（含 `<meta>`/`<style>`、内联 `font-weight:500` 小标题）经 `x/net/html` 解析后转为 Markdown；纯文本走 `ui.Text` 保留换行；仅 URL 渲染为网页链接卡并可打开浏览器；混合 Markdown + HTML 块由 `markdown.Options.HTML` 回调就地转换。`farrier info` 文本输出同步把 HTML 日志转成 Markdown。
- 暂停 / 取消与失败文案（2026-12-26）：单 App 下载/校验阶段在进度卡提供「暂停」「继续下载」「取消更新」，批量更新时头部出现「暂停全部 / 继续全部 / 取消全部」；暂停保留分片并断点续传，取消清理缓存；详情主按钮在任务进行/暂停中禁用；版本区三列定高 40 DIP、箭头居中；失败原因统一为简短中文（原始错误只留在 CLI/历史诊断），ad-hoc 说明缩短为一句；「继续安装…」在忙碌时改为排队提示，当前任务结束后自动带放行重试；更新说明增加 GitHub Release 正文抓取填坑。
- 新增状态图：GAL-18 单 App 已暂停（继续下载 / 取消更新）、GAL-19 批量已暂停（继续全部 / 取消全部、队列停住）。
- 数字防跳动与排序控件（2026-12-26）：侧栏计数、筛选计数、列表计数、行尾状态、下载进度百分比/体积、版本号、历史与设置占用等数字统一启用 `tnum` 等宽数字；行尾状态预留 78 DIP 右对齐列；下载进度拆成固定宽度百分比列与体积列；右上「全部更新 (N)」固定 134 DIP 宽；切换数字不再推动相邻内容。排序控件移除左侧规则文案，按钮直接显示所选规则与升序/降序图标（上升条形 + 上箭头 / 下降条形 + 下箭头），再次选择同一规则在升序/降序间切换，菜单项与按钮文案一致。
- 新增状态图：GAL-20 排序控件降序状态（按名称，Z→A，Tingo 在 FlClash 之前）。
- 设置页重做与继续安装复用（2026-12-26）：设置页改为响应式双列卡片（通用与存储并排、权限健康条与关于通栏，统一 Card 圆角、内边距、阴影与小图标标题）；切换器/开关行统一 `lucentDensity.ControlRow` 40 DIP 行高，存储卡把占用内联到「临时文件目录」标题、目录栏用 `surface.soft` 12 DIP 圆角块、操作按钮使用标准 `btnSecondary`；旧版本备份改为 `surface.soft` 分组块（标题+开关、份数/体积+清理备份两行）；移除全部 `settingsDivider()` 细线，权限与助手两项改为 `surface.soft` 圆角磁贴并统一垂直中心；权限卡正常态隐藏技术路径，仅异常显示详情，失败引导改为单行；移除「完整自检明细」及展开/收起状态，只在关于卡底部列出其它 warn/fail 检查（`settingsIssues`）。ad-hoc 身份拒绝后引擎把已解包 Prepared 留在 `pending`，用户点「继续安装…」带 `AllowUnverifiedIdentity=true` 重试时直接 `Reverify` 并安装，不再重新下载（`TestContinueAfterAdhocReusesPreparedWithoutDownloading` 断言 Prepare 只调用一次且不发出下载阶段），`CleanCache/CleanAppCache` 同步丢弃 pending。
- Electron feed 容错（2026-12-26）：`source.ElectronFeed` 增加自定义 `UnmarshalYAML`，当 `releaseNotes` 为空映射（`{}`）或非文本节点时忽略正文而不让整份 `latest-mac.yml` 解析失败；修复 Qoder CN 0.5.17 → 0.6.12 检查误报「检查失败」。
- 筛选对齐与设置页精简（2026-12-26）：筛选段顺序改为 全部 / 已跳过 / 可更新（默认仍选中「可更新」，tab 常量 `filterTabAll/filterTabSkipped/filterTabUpdates` 统一模型与空态）；筛选控件去左右 padding、透镜宽 `271/3`，选中/悬浮行与其左右边精确对齐（`sidebarContentWidth = 304-1-32`），新增 `TestFilterOrderAndRowAlignment`；设置页移除页面副标题、外观/四个开关/临时目录的说明文案，`settingsToggleRow` 简化为标题+开关，旧版本备份数量与体积改为标题后内联显示（`N 份 · X MB` / `暂无备份`）。

- 来源标签降噪（2026-12-28）：详情 Hero 元信息行只保留更新包大小与上次检查时间；普通更新/已是最新/未检查状态不再显示「Sparkle 更新源 / GitHub Releases / Electron 更新源」等技术渠道名，仅在手动覆盖源时显示「手动指定 · 源」，检查失败时显示来源便于排查；列表第二行同步收敛为仅保留操作相关的 App Store 标记、更新包体积与无源提示「没有更新源」，不再重复渠道名；`buildRows` 为每行记录 `Overridden`；搜索仍可按来源关键词匹配；新增 `TestSourceLabelOnlyWhenRelevant`。
