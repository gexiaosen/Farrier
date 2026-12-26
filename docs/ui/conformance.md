# Farrier UI — Lucent UI Conformance Record

> 状态日期：2026-12-26 · core `0.3.0-draft` · resolved token sha256 `8cd21c20725b48360e727a369511e334ccb586796ab8028f1a46e1381a6e4cb9`
> 契约原文：[`app/DESIGN.md`](../../app/DESIGN.md) · 令牌源：[`app/lucent.overrides.json`](../../app/lucent.overrides.json) → [`app/tokens.resolved.json`](../../app/tokens.resolved.json) → [`app/lucent_tokens_gen.go`](../../app/lucent_tokens_gen.go)
> 证据状态只用 `pass` / `fail` / `unverified`；静态检查不等于视觉、无障碍或 120fps 认证。

## 1. 认证等级（按 lucent-ui `core/conformance.md`）

| Level | 含义 | 本项目状态 | 依据 |
|---|---|---|---|
| L0 Token-ready | 令牌与项目差异可解析、可审计、生成物无漂移 | **pass** | resolver `--check` PASS；`audit.py --self-check` PASS（733 项静态检查，最低组合对比度 4.54:1）；`gen_lucent_go.py --check` PASS；CI 已加漂移检查 |
| L1 Component-complete | 共享组件契约已实现且有状态矩阵/键盘/读屏/编译证据 | **部分 pass** | 状态矩阵与键盘/菜单/设置/外观/代理/继续安装/暂停取消交互有无窗口测试（35 个）；MyGo 原生读屏（VoiceOver）实机朗读未测 → unverified |
| L2 Cross-project | 同一 core 在两种产品形态上验证 | **unverified** | 仅 Farrier 单项目接入；未做第二产品或跨项目 golden 对照 |
| L3 Production | 真机无障碍 + Release 设备动效 + 生产 golden | **unverified** | 未采集 VoiceOver、真机 Reduce Motion/Transparency 人工确认、Release 帧轨迹 |

## 2. 状态矩阵（无窗口 `ui.Tester`，非桌面操控）

命令：

```sh
gofmt -l cmd internal app recipes        # 空
go vet ./...
go test -count=1 ./...
(cd app && go tool mygo vet .)           # MyGo 原生 lint，0 issue
GOOS=darwin|windows|linux GOARCH=amd64 go build ./...
cd app && FARRIER_GALLERY_DIR=../docs/ui/gallery go test -count=1 -run TestGallery .
```

| 维度 | 覆盖证据 | 结果 |
|---|---|---|
| 令牌解析 + 对比度审计 | `resolve_tokens.py --overrides app/lucent.overrides.json --check` → `PASS: override is compatible`；`--output` 与仓库 `tokens.resolved.json` 逐字节一致；`audit.py --self-check` → `PASS: 733 static checks; minimum contrast 4.54:1 (light.control.disabledText)` | pass |
| 生成物漂移 | `python3 scripts/gen_lucent_go.py --check` → `PASS: … matches tokens`；`app/lucent_tokens_gen.go` 首行标注生成来源与 sha256 | pass |
| 平台编译 / 类型检查 | gofmt / `go vet ./...` / `go tool mygo vet .` / 三端交叉编译（darwin·windows·linux）全部通过；`internal/unpack` 覆盖 tar.xz / tar.gz 解包（TablePro 类型更新包） | pass |
| 核心渲染不变量 | 每个测试末尾断言 `tt.Untracked() == 0`：不存在「视图外读一次信号」的失效绑定 | pass |
| 初始 / 选中 / 详情 | `TestViewShowsUpdates`（更新数、版本行、来源、体积、更新说明、更新记录卡）、`TestNotesFormats`（HTML 片段/HTML 文档/纯文本/URL 链接/混合 Markdown+HTML 五种更新日志）；另 `internal/changelog` 单测覆盖 HTML 结构转换（列表/嵌套列表/表格/代码块/details/安全链接）与类型识别；`TestAppIconFromBundleWithFallback`（bundle `.icns` → 128px 位图缓存，缺图标/空路径回退首字母）、`TestBuildRowsCarriesBundlePath`（行携带安装路径）；真实图标渲染见 GAL-01..16；侧栏品牌头已移除，顶部 48 DIP 留白避让红绿灯；红绿灯 16/16 DIP 由 `mygo.WindowOptions.TrafficLightPosition` 交给 MyGo（无窗口测试不可见，实机目检 unverified）；详情版本列固定 168 DIP ×2 + 16 DIP 箭头，切换 App 不跳动（视觉见 GAL-01..04） | pass（图标/结构）；红绿灯与 hover 指针态实机 unverified |
| 跳过 / 取消跳过 / 空 tab | `TestSelectSkipAndClear`（列表、摘要、空态文案） | pass |
| 升级进度 / 失败 / 全部更新 | `TestUpgradeOneWithProgress`（50% 数值、阶段文案、四步 chip）、`TestUpgradeAllOneFails`（顺序、失败保留；辅助失败不出现「继续安装…」）、`TestContinueAfterAdhocIdentityRefusal`（ad-hoc 失败 → 继续安装… → 取消不重试 → 确认弹窗 → 第二次带放行重试）、`internal/engine` `TestContinueAfterAdhocReusesPreparedWithoutDownloading`（继续安装复用已解包 staging，Prepare 只调用一次且不发下载阶段）、`TestOtherFailuresDoNotOfferContinue`、`TestKeyboardShortcuts`（`Cmd+Shift+U`）；失败原因经 `friendlyError` 映射为简短中文（详情卡/活动区/历史） | pass |
| 暂停 / 继续 / 取消 | `TestSingleUpgradePauseResumeAndCancel`（单 App 下载中暂停 → 保留进度 → 继续 → 取消清理缓存）、`TestSingleUpgradeCancelWhileDownloading`、`TestBatchPauseResumeAndCancelAll`（批量暂停停住队列、继续全部、取消全部）、`TestContinueAlertDuringRunningBatchIsQueued`（批量进行中「继续安装…」排队并在任务结束后自动放行重试）；`internal/download` 覆盖 `.part`/`.meta`、`Range`+`If-Range`、206 `Content-Range` 与取消清理；图库 GAL-18/19 | pass（无窗口）；`-race` 并发用例通过 |
| 检查更新 / 错误 / 无源 | `TestCheckUpdates`（未检查空态 → 1 个更新 + 1 个失败 → 全部 tab 状态解释） | pass |
| 搜索 / 排序 | `TestSearchFiltersList`（输入过滤、无匹配空态、清空恢复）、`TestSortMenu`（排序按钮显示所选规则、左侧不再重复规则；首次按体积为降序，再选同规则切升序；按名称升序 / 再选切降序；图标随方向切换；GAL-20） | pass |
| 更新记录页 | `TestHistoryPage`（摘要计数、成功/失败行、返回与侧栏 toggle）、`TestHistoryPageEmpty` | pass |
| Electron feed 容错 | `TestFetchElectronFeedAcceptsEmptyMapReleaseNotes`（`releaseNotes: {}` 空映射可解析、正确选中 `.zip` 与 sha256/size）；实网检查 Qoder CN 0.5.17 返回 0.6.12 | pass |
| 设置页（替代权限与自检） | `TestSettingsPageOnboarding`（权限缺失启动直落设置页 + 权限引导与重新检查）、`TestSettingsShowsOnlyActionableIssues`（不再显示完整自检/展开收起；仅列 warn/fail 待处理项；全部健康时隐藏）、`TestSettingsResponsiveGrid`（1060 宽双列、860 宽单列不重叠）、`TestDiagnosticsCopyAndRepo`（剪贴板诊断文本、GitHub 链接）、`TestSettingsGeneralToggles`（自动检查/更新后重开开关保存）、`TestSettingsLaunchAtLogin`（登录项切换与失败回滚）、`TestSettingsStorageCard`（临时目录更改/自定义/恢复默认/清理）、`TestSettingsBackupsToggleAndClean`（备份占用、保留开关持久化并透传升级、清理备份）、`TestSettingsClickAppOpensDetail`（设置页点击其他/已选中 App 都跳详情）、`TestSettingsAutoCheckOnLaunch`（启动后自动检查）、`TestSettingsAppearanceMode`（跟随系统/白天/黑夜即时切换主题、保存与原生外观同步）、`TestSettingsDarkPreferenceAppliesOnOpen`（已保存深色在首帧生效）、`TestSettingsUseSystemProxy`（代理开关保存与失败回滚）；`internal/sysproxy` 覆盖 scutil HTTP/HTTPS/SOCKS/PAC 解析，`internal/engine` 覆盖按代理开关选择源/下载客户端与超时；`internal/settings` 覆盖旧配置缺字段默认与外观归一化 | pass |
| 上下文菜单 | `TestRowContextMenu`（右键 → 复制 Bundle ID；右键 → 跳过此版本） | pass |
| 键盘 | `TestKeyboardShortcuts`（`Cmd+R` 检查更新、`Cmd+Shift+U` 全部更新）、`TestKeyboardListNavigation`（列表 ↓/↑ 切换选中并刷新详情） | pass（结构） |
| Reduce Motion / Dark / Reduce Transparency | `TestReduceMotionAndDarkStillWork`：三种 `ui.TesterOptions` 下关键信息与操作可达、`Untracked()==0`；状态图 `10-reduce-motion.jpg` | pass（无窗口）；真机系统开关人工确认 unverified |
| 无数据库降级 | `TestNoDatabase`：错误横幅、空列表、检查更新不 panic、历史空态、设置页自检未运行空态 | pass |
| 200% 文本缩放 / 长英文 / RTL | 未执行 | unverified |
| 视觉 golden 像素对照 | 图库 20 张（`golden-manifest.json`）由 `ui.Tester.Image()` 固定时钟渲染并人工目检；未建立跨机器阈值对照 | unverified |
| 真机读屏（VoiceOver） | 未执行 | unverified |
| 丰富动效 / 120fps | 未采集 Release 设备 trace | unverified（见 [`motion-benchmark.md`](motion-benchmark.md)） |

## 3. 状态图库索引

所有图片在 [`gallery/`](gallery/)，清单见 [`golden-manifest.json`](golden-manifest.json)。视口 1060×700，固定时钟；非像素级 golden。

| ID | 文件 | 状态 |
|---|---|---|
| GAL-01 | `gallery/01-updates-light.jpg` | 浅色 · 2 个更新 · Tingo 选中 |
| GAL-02 | `gallery/02-updates-dark.jpg` | 深色 · 同状态（靛蓝品牌浅色透镜、淡紫选中行、收敛柔光的新暗色英雄卡） |
| GAL-03 | `gallery/03-upgrade-progress.jpg` | 下载 50%（7.3 MB / 14.6 MB）· 四步进度 · 数字 morph 目标 |
| GAL-04 | `gallery/04-upgrade-failed.jpg` | 升级失败 · 红色描边进度卡 + 错误原因 |
| GAL-05 | `gallery/05-skipped-empty.jpg` | 已跳过空态 |
| GAL-06 | `gallery/06-search-empty.jpg` | 搜索无匹配空态 |
| GAL-07 | `gallery/07-history.jpg` | 更新记录页（1 失败 1 成功，侧栏入口高亮） |
| GAL-08 | `gallery/08-settings-permission.jpg` | 设置页 · 权限缺失引导（权限与助手卡展开引导） |
| GAL-09 | `gallery/09-settings-overview.jpg` | 设置页 · 全部就绪 · 响应式双列卡片（通用 + 存储与清理）· 权限与助手 · 关于与诊断（无完整自检） |
| GAL-10 | `gallery/10-reduce-motion.jpg` | Reduce Motion：同一信息，局部柔光静止 |
| GAL-11 | `gallery/11-upgrade-adhoc-continue.jpg` | 升级失败 · ad-hoc 身份拒绝 · 进度卡提供「继续安装…」 |
| GAL-12 | `gallery/12-settings-adhoc-confirm.jpg` | 「仍然继续安装这个更新？」确认弹窗（破坏性按钮） |
| GAL-13 | `gallery/13-settings-storage-custom.jpg` | 设置页 · 已移除冗余描述；自定义临时文件目录（24.6 MB 占用）· 旧版本备份标题后显示「3 份 · 356.0 MB」与清理入口 |
| GAL-14 | `gallery/14-notes-html.jpg` | 更新说明 · HTML 片段渲染为加粗小标题与列表，无原始标签/CSS |
| GAL-15 | `gallery/15-notes-url-link.jpg` | 更新说明 · 仅 URL（Sparkle releaseNotesLink）显示链接卡与「查看更新说明」按钮 |
| GAL-16 | `gallery/16-notes-plain-text.jpg` | 更新说明 · 纯文本保留两行换行 |
| GAL-17 | `gallery/17-settings-dark-appearance.jpg` | 设置页 · 深色外观选择器（跟随系统/白天/黑夜）+ 使用系统代理开关 + 新品牌暗色侧栏英雄卡 |
| GAL-18 | `gallery/18-upgrade-paused.jpg` | 升级中 · 单 App 下载已暂停（50% 保留，继续下载 / 取消更新；详情主按钮禁用） |
| GAL-19 | `gallery/19-batch-paused.jpg` | 批量更新已暂停（头部继续全部 / 取消全部；当前项已暂停、队列停住） |
| GAL-20 | `gallery/20-sort-descending.jpg` | 排序控件降序状态（按钮显示「按名称」+ 降序图标，左侧仅显示 App 数量） |

## 4. 已知偏差与未完成项

- **读屏**：控件有可读标签（按钮 `Label`、列表 `RowLabel`、搜索框 `Label`、popover 菜单项文本），但未做 VoiceOver 实机朗读与焦点顺序录音。
- **RTL / 200% 缩放 / 长英文**：本轮未测；`s.SingleLine(true)` 的文案在极窄宽度下会省略，但没有截图证据。
- **选中行配色**：列表/分段选中透镜统一使用品牌角色 `brand.fill/onFill`（浅色靛蓝 `#4640B8`/`#FFFFFF`，深色淡紫 `#BDB8FF`/`#17181D`），由对比度审计保护；hover 是未选中时才显示的绝对定位半透明层，避免选中行叠灰。
- **侧栏筛选与列表对齐**：三段顺序为 全部 / 已跳过 / 可更新，筛选控件无左右 padding，滑动透镜宽 271/3 DIP；选中行/悬浮层与筛选控件、搜索框共用 271 DIP 侧栏内容宽（左右边对齐），由 `TestFilterOrderAndRowAlignment` 几何断言与 `01-updates-light.jpg` 图库复核。
- **设置页重做**：响应式双列卡片（通用 + 存储与清理并排，权限与助手/关于通栏）；无横贯细线，改用留白 + 4 DIP 间距 + `surface.soft` 圆角分组块；权限与助手状态磁贴图标/名称/徽章垂直居中；旧版本备份独立软色块（标题+开关、份数/体积+清理备份）；正常态隐藏技术路径，仅异常展示详情与单行引导；移除完整自检明细，仅保留待处理问题块；图库 `08` / `09` / `13` / `17` 复核。
- **设置页精简**：移除页面副标题、外观/开关/临时目录说明文案；旧版本备份数量与体积内联在标题后（`3 份 · 356.0 MB`，无备份为 `暂无备份`）；图库 `08` / `13` / `17` 复核。
- **侧栏待更新卡与版本箭头**：待更新卡使用整卡通铺的 `heroWash` + `heroHalo`（品牌色 alpha 渐变，层内收敛到透明、按卡圆角裁切），无独立矩形渐变块；详情版本区左右各 120 DIP 定宽居中、中间 24 DIP 箭头容器居中放置 18 DIP 自绘 `icoArrow`，箭头位于两个版本块中心的中点；状态图 `01-updates-light.jpg` / `02-updates-dark.jpg` 人工复核通过（仍是 CPU 图库，非桌面截图）。
- **系统代理**：macOS 读取 `scutil --proxy` 的 HTTP/HTTPS/SOCKS 配置并每 2 秒短缓存；PAC 自动配置（ProxyAutoConfigEnable）不解析，仅 PAC 时直连；非 macOS 平台回退标准 `HTTP_PROXY`/`HTTPS_PROXY` 环境变量。
- **外观模式**：设置内提供跟随系统/白天/黑夜，`mygo.Theme.SetSource` 同步原生窗口外观，`ui.Context.SetTheme(s)` 切换视图主题；已保存偏好下次启动首帧生效。
- **像素 golden**：当前图库用于人工审查；若要升级为 CI 视觉回归，需要固定字体渲染环境再录基线。
- **指针 hover 态**：无窗口测试与 CPU 图库不模拟鼠标 hover，选中行不叠灰由「条件渲染 hover 层 + 选中行结构测试」覆盖，真实指针目检 unverified。
- **未发版**：本轮未改 `app/mygo.json` 版本号，未 tag / push / 发 Release（遵循 lucent-ui "不得因使用技能而发布" 与用户约定）。