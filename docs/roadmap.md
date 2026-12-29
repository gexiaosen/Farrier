# Farrier 开发计划

> 2026-12-29 · 技术栈 Go + MyGo · 当前发版基线：0.0.2（三平台统一构建 + 自更新）
> 注：此前的 0.1.0 / 0.2.0 发布记录、tag 与旧版发版说明已清除，下文历史条目中的旧版本号仅作开发过程记录。
> 仓库 github.com/gexiaosen/Farrier（GPL-3.0）· 本机 go1.27.5 ✓ · 签名复用 MiscKit 的 Apple Development 证书（已写入 Farrier Secrets）
> 之后：P1 增强（0.2–0.3）→ P2 Windows → P3 Linux

## 总览

| 里程碑 | 时间 | 内容 | 完成标志（DoD） |
|---|---|---|---|
| M0 地基 | W1 前半 | `go mod`、目录骨架、LICENSE、CI、MyGo 探路 | `go test` 绿、CI 绿；MyGo 空壳托盘能跑起来 |
| M1 扫描与模型 | W1 | scan + version + store + `farrier list` | 本机 .app 扫全，`--json` 字段齐全，有单测 |
| M2 Sparkle 源 | W1 末–W2 初 | appcast 解析 + 选版 + `farrier check` | 本机 Sparkle 应用能正确报有新版 / 已最新 |
| M3 下载 + 校验 | W2 | downloader、解包、完整校验链 | 6 类负例全部被拒，正例通过 |
| M4 替换链路 | W2 | job + helper + 回滚 + 重启 | 真机升级 3 个真实 App，失败注入能回滚 |
| M5 GitHub 源 + 配方 | W2 末–W3 初 | 配方 YAML、GitHub resolver、skip/info/doctor | ≥3 个 GitHub App 检测 + 升级通过 |
| M6 MyGo UI | W3 | 托盘 + 主窗口 + 权限引导 | 托盘里点一下完成升级 |
| M7 打包发布 | W3 末–W4 | `mygo build` 出 DMG、签名、公证、Release | 另一台 Mac 下载 DMG 安装即用 |
| M8 实测收口 | W4 | 本机 20~30 App 覆盖率、修 bug | 发 0.1.0 |

## P0 任务拆解

### M0 地基（W1 前半）
- [x] 仓库已建：github.com/gexiaosen/Farrier（GPL-3.0 LICENSE 已入库）；本地目录已接上 origin/main
- [x] 签名证书已复用 MiscKit 的 Apple Development 身份：Secrets `FARRIER_SIGNING_CERT_P12` / `FARRIER_SIGNING_CERT_PASSWORD` 已写入；`scripts/upload-signing-cert.sh`、`scripts/export-identity-p12.py` 就位
- [x] `go mod init github.com/gexiaosen/farrier`；建 `cmd/farrier`、`cmd/farrier-helper`、`internal/{model,version,scan,store,config}`、`app/`
- [x] `README.md`、`.gitignore`、`.github/workflows/ci.yml`（gofmt / go vet / `mygo vet` / `go test ./...` / `go build ./...` / darwin·windows·linux 交叉编译）
- [x] CI 首跑绿（run 51911004041：macOS vet / mygo vet / test / build + darwin·windows·linux 交叉编译全部通过；golangci-lint 暂未加）
- [x] MyGo 探路：`app/` 托盘图标 + 主窗口 + `ui.List` 200 行；`go tool mygo build` 9s 出 `Farrier.app`（8.7 MB，ad-hoc）+ arm64 DMG；`ui.NewTester` 无窗口单测通过。未打开 GUI（遵循不操控电脑约定），内存待首次打开确认
- [x] docs + scripts 已提交（`e8f1386`，待 push）

### M1 扫描与模型（W1）
- [x] `internal/model`：InstalledApp / UpdateCandidate / SourceKind
- [x] `internal/scan/scan_darwin.go`：遍历 `/Applications`、`~/Applications`（深度 ≤3）→ 读 Info.plist（howett.net/plist）→ `codesign -dvv` 取 team id / signing id；过滤 Apple 系统 App（本机实测 92 个 App，约 1s）
- [x] `internal/version`：Sparkle 语义版本比较 + 表驱动单测（含 `2.5.10 > 2.5.9`）
- [x] `internal/store`：modernc.org/sqlite，schema v1 + migration
- [x] CLI：`farrier list [--json]`

### M2 Sparkle 源（W1 末–W2 初）
- [x] `internal/source/sparkle.go`：encoding/xml 解析 appcast（`sparkle:version`、`shortVersionString`、`minimumSystemVersion`、`enclosure@url`、`edSignature`、channel）；兼容 enclosure 属性版版本号（DaisyDisk/Downie）、多语言 `releaseNotesLink`、`<changes>`、`<sparkle:deltas>` 嵌套不干扰
- [x] 选版：版本最高 + 系统兼容（`internal/host.OSVersion` 读 SystemVersion.plist）+ 非 beta 通道；`sparkle.Newer` 对齐 Sparkle（CFBundleVersion 优先，缺失回退营销版本）
- [x] `crypto/ed25519` 验签（`internal/verify.VerifyEd25519`，RFC 8032 测试向量 + 负例）
- [x] fixture：7 份真实 appcast 入 `internal/source/testdata/`（68 KB，来源见 testdata/README.md）
- [x] CLI：`farrier check [--json]`（`internal/check` 并发 6 路；结果写入 apps.latest_*）。本机实测 17 个源：9 个有更新、3 个已最新、5 个网络错误（当前网络直连 github.com 超时 ×4 + telegram 超时）

### M3 下载 + 校验（W2）
- [x] downloader（`internal/download`）：仅 HTTPS（初始 + 重定向 ≤5 次全校验）、`Content-Length` 校验、2 GiB 上限；5xx/429/408/网络错/截断指数退避重试 3 次，4xx 不重试；先写 `.part` 完成后 rename；边下边算 sha256
- [x] 解包（`internal/unpack`，darwin）：dmg → `hdiutil attach` 只读挂载 + `ditto` 拷出 + `hdiutil detach`；zip → `ditto -x -k`；挂载卷 / 解包目录必须恰好 1 个 `.app`（跳过隐藏项与 `__MACOSX`）
- [x] 校验链（`internal/verify.Bundle`）：硬门槛 bundle_id → 版本严格大于（build 优先回退营销版本，feed 版本不一致记 warn）→ min_os → `codesign --verify --deep --strict --all-architectures` → 源侧签名（EdDSA 有公钥必验 / digest 有则必验）；身份连续性：同 team id、已装公证则候选也须公证（`spctl`）、ad-hoc 无 team id 必须过 EdDSA 或 digest 否则拒绝自动安装
- [x] `internal/update.Prepare`：下载 → 解包 → 校验，staging 在 `<cache>/staging/<bundleID>/<version>/`；CLI `farrier verify <app> [--json]`（只校验不安装，失败退出非零）
- [x] 负例单测：篡改包 / 错 bundle id / 降级 / 未签名 / team id 不符 / ad-hoc 无源侧签名 / 系统不兼容 / EdDSA 不符或缺失 / digest 不符（`internal/verify`、`internal/update`）
- [x] 真机实测（2026-12-26）：`farrier verify buholaunchpad` → 14.7 MB dmg，7 项全过（EdDSA ✓、team id S7F733N4B5 ✓、双方公证 ✓），约 10s；`farrier verify daisydisk` → 8.1 MB zip 解包 + codesign 过，但本机 DaisyDisk 是 TNT 签名（无 team id）且 feed 只有旧 DSA 签名 → identity 检查正确拒绝自动安装

### M4 替换链路（W2）
- [x] `internal/install`：job 文件（`<DataDir>/jobs/<id>.job.json`，result 原子写回）→ 启动 `farrier-helper`（独立会话 detached，日志追加 `<LogDir>/helper.log`）→ 轮询 result；helper 查找顺序 `$FARRIER_HELPER` → 与 farrier 同目录 → PATH
- [x] `cmd/farrier-helper`：等目标退出（pgrep/ps 按 `CFBundleExecutable` 精确匹配主可执行文件，嵌套 helper 不算；超时放弃且不动文件）→ rename→backup → rename→target → 失败回滚 → `open -a`（失败仅 warning）→ 写结果；崩溃自愈：目标缺失而备份还在时先把备份挪回
- [x] 备份只留 1 份（`<DataDir>/backups/<bundleID>/<oldVersion>/<App>.app`，每次先清掉该 App 的旧备份树）；成功后刷新 DB 该 App 记录、清 `latest_*`，并写 `history`；M11 起升级成功默认删除该备份（`--keep-backup` / 设置「保留旧版本备份」可保留最近一份），下载与暂存目录在成功、失败、校验失败后自动清理
- [x] EPERM（缺 App Management 权限）人话报错 + 引导（`moveError`：提示 System Settings → Privacy & Security → App Management）
- [x] 失败注入单测：换包失败自动回滚 / 回滚也失败（备份仍在 + 明确报错）/ 权限不足（chmod 0555，提示 App Management 且目标未动）/ 运行中等待 + 超时 / 嵌套 helper 不误判 / 中途 kill 的恢复 / 旧备份轮换 / 非法 job / 子进程跑真实 helper（`go test ./internal/install`）
- [x] CLI：`farrier upgrade <app> [--relaunch=false] [--wait N] [--json]`
- [x] 真机实测（2026-12-26，`--relaunch=false` 不在本机打开 App）：IINA 1.5.1 → 1.5.2（112 MB dmg，7 项校验过，约 56s）；Ladybird 2026.47.7 → 2026.52.0（84 MB dmg，约 44s）。两次均：`/Applications` 已换成新版、备份留在 `~/Library/Application Support/Farrier/backups/`、DB short/build 版本刷新、`latest_*` 清空、`history` 记 `ok`、staging 清掉

### M5 GitHub 源 + 配方（W2 末–W3 初）
- [x] `recipes/`（Go 包）：`*.yaml` + `schema.json` 用 `go:embed` 内置；类型化校验（未知字段/重复 id/非法正则/非法 repo 都报错）；内置 4 条：clash-verge-rev、flclash（仓库已改名 concord-net/FlClash）、readest、tingo；支持 `asset_amd64` 给 Intel Mac 换资产名
  - 自家 App（MiscKit / Selected / Triwarden）用 GitHub Releases 托管的 Sparkle appcast，已由 Sparkle 源覆盖（有 `SUFeedURL` 优先 Sparkle），不重复加配方
- [x] `internal/source/github.go`：`GET /repos/{owner}/{repo}/releases/latest`、Accept `application/vnd.github+json`、asset 正则选资产（`PickAsset` 无匹配时列出资产名）、`digest`(sha256) 直传校验链、ETag 缓存（`<cache>/github/<owner>__<repo>.json`，304 回缓存不耗配额）、`GITHUB_TOKEN` / `GH_TOKEN` 可选、404/限流（带 reset 时间与设 token 提示）/5xx 人话错误、仅 HTTPS
- [x] `internal/check`：无 Sparkle feed 的 App 按 bundle id 匹配配方；新增 `skipped` 状态（`skipped_version` 命中 candidate）；`HasSource()` 共用于 list / upgrade / doctor
- [x] CLI：`farrier skip <app> [--clear]`、`farrier info <app> [--json]`（已装信息 / 来源与配方 / 待装更新 / skip / 更新说明 / 安装历史）、`farrier doctor [--json]`（OS、目录可写、数据库与统计、配方命中数、helper 路径、App Management 探测写 `/Applications`、GitHub token、staging 残留、备份大小）
- [x] `farrier upgrade --all` 串行版（`--json` 汇总 upgraded/up_to_date/skipped/failed；失败不中断后续；`skip` 的 App 跳过）
- [x] 真机实测（2026-12-26）：`farrier check` 21 个源（17 Sparkle + 4 配方）→ 4 个 GitHub App 全检到：Clash Verge 2.6.0 已最新、FlClash 0.9.6→0.9.7、Readest 0.12.20→0.12.26、Tingo 0.6.1→0.8.1；`farrier upgrade tingo --relaunch=false` → 14.6 MB dmg（sha256 digest ✓、team id ✓）约 17s 升级成功，备份保留、DB 刷新、history `ok`；`skip`→`check` 显示 skipped→`--clear` 正常；`doctor` 全 ✓（仅 staging 2 个 verify 残留 `!`）。`upgrade --all` 未在本机全量跑（避免一次批量改大量真实 App），逻辑复用已测的单 App 路径

### M6 MyGo UI（W3）
- [x] `internal/engine`：CLI 与 UI 共用的共享核心——`Open / Scan / Check / States / Skip / ClearSkip / Doctor / RecipeList / Upgrade`（带 `Progress` 回调：下载字节、校验、安装、完成/失败）；`farrier check / upgrade / doctor` 改为调 engine，输出不变（真机回归通过）
- [x] `internal/store` schema v2：`apps.latest_size` 记录新版本体积（`SaveCheck` 带 size、`ClearLatest` 清 0、v1→v2 迁移单测）；`internal/download` 增 `Options.Progress(done, total)`（100ms 节流）
- [x] `app/`：改用 MyGo 原生 `ui` 组件（`ui.View` + signal 绑定，不引 Web 前端）；托盘菜单「Open Farrier / Check for Updates / 退出」；窗口 880×580（最小 700×460，`StateKey: main` 记住位置尺寸）
- [x] 主窗口：「可更新 / 已跳过 / 全部」分段；列表行 = 名称、版本（旧 → 新）、来源、体积、状态（有更新 / 已跳过 / 检查失败 / 已是最新 / 无法检测）；详情 = 版本、来源、体积、状态徽章、错误信息、更新说明（`markdown.View` 渲染，无说明给空态）、「更新到 X」「跳过此版本」「取消跳过」；顶部「检查更新」「权限」「全部更新 (N)」与摘要行、检查错误提示；进度卡片（下载百分比与字节、校验中、安装中、完成 / 失败原因）；Toast 提示；升级走同进程 `engine.Upgrade`（后台 goroutine + `ctx.Post` 回到 UI 线程），`--relaunch` 等价行为 = 完成后重启被更新的 App
- [x] 权限引导页：App 管理权限卡片（状态徽章、三步指引、自检结果、「打开系统设置」直达 `x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension`、「重新检查」）与 farrier-helper 卡片；启动时 `doctor` 的 App 管理项为 fail 则直接进引导页，就绪后回主页面；顶栏「权限」可随时进入
- [x] 无窗口单测 `app/view_test.go`（`ui.NewTester` + fake backend，不启动 GUI）：初始渲染 + `Untracked()==0`、选择/跳过/取消跳过与分段切换、「更新到 X」进度 50%→完成、全部更新一成一败（顺序、失败提示、剩余计数）、检查更新（含 1 个失败 + 全部页状态）、权限页全流程（打开系统设置 URL、重新检查仍缺权 → 授权后回主页面、返回）
- [x] 验证：gofmt / `go vet ./...` / `go test -count=1 ./...` 全绿；`go tool mygo vet .` 通过；darwin·windows·linux 交叉编译通过；`go build ./cmd/farrier ./cmd/farrier-helper` 真机 CLI 复跑（doctor / check / upgrade 已是最新）正常。未打开 GUI 窗口（遵循不操控电脑约定）

### M7 打包发布（W3 末–W4）
- [x] `mygo build` 出 .app / .dmg；macOS universal（arm64 + amd64 由 MyGo 合并）：`app/mygo.json` 补 `slug: farrier` / `copyright` / `license: GPL-3.0-or-later`；`scripts/build-helper.sh` 把 `farrier-helper` 编成 arm64+amd64 再 `lipo` 成 universal，放进 `app/resources/darwin/bin/`，`mygo build` 自动带进 `Contents/Resources/bin/` 并随 app 一起签；`install.FindHelper` 增加 bundle 内 `Resources/bin/farrier-helper` 查找（单测 `TestHelperCandidates`）
- [x] `scripts/package-cli.sh`：universal 的 `farrier`（`-X main.version` 写入版本）+ `farrier-helper` 打成 `farrier-<version>-macos-universal.tar.gz`；`scripts/render-cask.sh` 生成带 sha256 的 Homebrew cask
- [x] `.github/workflows/release.yml`：push `v*.*.*` 触发；先校验 tag == `app/mygo.json` 的 version；`go test ./...`；导入 `FARRIER_SIGNING_CERT_P12` / `FARRIER_SIGNING_CERT_PASSWORD` 到临时 keychain → `cd app && go tool mygo build -platform darwin/arm64,darwin/amd64,darwin/universal -sign <身份>`；校验步骤：双架构（Farrier 与 helper）、Info.plist 版本、`codesign --verify --deep --strict`、DR 含 `anchor apple generic` 且 app 与 helper 的 Authority 都是导入的证书（签成 ad-hoc 直接失败）、DMG 签名；无 Secret 时 `::warning::` 回退 ad-hoc；产物（DMG / CLI tar.gz / `SHA256SUMS` / `farrier.rb`）上传到 **draft** Release（已发布则拒绝覆盖）；无 `docs/releases/v<version>.md` 时兜底说明也带「未公证」提示
- [x] 未公证：`docs/releases/v0.0.1.md` 写明「未公证，首次打开请右键 → 打开」、下载文件说明、权限引导、CLI 命令、已知限制；cask 的 `caveats` 同样写明
- [x] 本地验证（2026-12-26）：`./scripts/build-helper.sh` → `x86_64 arm64`；`cd app && go tool mygo build -platform darwin/universal` 16.6s → `Farrier.app`（44.6 MB，含 `Contents/Resources/bin/farrier-helper`）与 `farrier-0.1.0.dmg`（14.9 MB）；`codesign --verify --deep --strict` 通过（本地 ad-hoc，DR 是 cdhash，符合预期）；`package-cli.sh` → 解压 `farrier --version` = `farrier version 0.1.0`、两二进制均 universal、`doctor` 找到同目录 helper；`render-cask.sh` 输出 cask 文本。带证书签名 + DR 校验路径待在 CI 首跑验证；CI `test` job 增加 universal 打包冒烟（`-skip-dmg`）
- [x] GitHub Release 0.1.0（2026-12-26：`git tag v0.1.0` 触发 `release.yml`，1m45s 成功；draft 产物下载核对：`SHA256SUMS` OK、DMG 签名 `Authority=Apple Development: gexiaosen@outlook.com (AK52JP2G5T)`、app 的 DR 为 `identifier "app.farrier.desktop" and anchor apple generic and certificate leaf[subject.CN] = "Apple Development: …"`（固定证书身份，不是 cdhash）、`Contents/Resources/bin/farrier-helper` 同身份签名且 universal、CLI 包里 `farrier --version` = 0.1.0；已发布 https://github.com/gexiaosen/Farrier/releases/tag/v0.1.0 ）
- [x] Homebrew cask 进自建 tap（2026-12-26：新建 `gexiaosen/homebrew-tap`（public），`Casks/farrier.rb` 用发布 DMG 的 sha256；`brew tap gexiaosen/tap` → `brew trust gexiaosen/tap` → `brew info --cask gexiaosen/tap/farrier` 显示 0.1.0 与 caveats ✓）
- [ ] 另一台 Mac（或另一套用户环境）安装验证（用户 2026-12-26 说先放一放）

### M8 实测收口（W4）
- [x] 本机覆盖率统计（2026-12-26）：93 个 App → 21 个命中源（17 Sparkle + 4 配方，22.6%）；11 个有更新 / 9 个已最新 / 1 个超时（Telegram，网络）；72 个无源，原因分类与完整清单见 [coverage.md](coverage.md)
- [x] 文档补全：README（安装 / 发版 / 开发命令）、docs/architecture.md §10、docs/releases/v0.1.0.md、docs/coverage.md
- [x] 实测清理项：staging 2 个残留（verify 留下的 BuhoLaunchpad、DaisyDisk）已清，`doctor` 全 ✓；未发现需要改代码的 bug（Telegram 是网络超时；PlayCover 是 Sparkle 同 build 边界，判定正确）
- [x] 打 tag 发 0.1.0（2026-12-26 已发布，见 M7）

### M9 UI 重做（Lucent UI，2026-12-26，未发版）
- [x] 接入 lucent-ui 0.3.0-draft 令牌治理：`app/lucent.overrides.json`（仅品牌暖棕 + 圆角）、`scripts/resolve_tokens.py` 审计 PASS（最低对比度 4.54:1）、`scripts/gen_lucent_go.py` 从 `app/tokens.resolved.json` 确定性生成 `app/lucent_tokens_gen.go`；CI 增加 `gen_lucent_go.py --check` 漂移检查
- [x] 主题与分层（`app/theme.go`、`app/icons.go`）：token → 自适应色/字号/密度/圆角/动效；Air 渐变根层、近不透明 Content 卡、仅侧栏一层半透明 Overlay（Reduce Transparency 回退实色）；自绘 24×24 线性 SVG 图标集（无第三方素材）；`lucentTheme` 映射到 MyGo 原生控件
- [x] 重写主窗口（`app/view.go`、`app/detail.go`、`app/pages.go`）：侧栏品牌头 + 「待更新」概览卡（Metric 数字 morph + 局部柔光）+ 搜索框 + 三段筛选（`SegmentedBase` + 真实滑动选择透镜 + 计数）+ 排序菜单 + 虚拟列表（选中行反色透镜、右键菜单）+ 底部「更新记录 / 权限与自检」入口（状态圆点）；详情 Hero（标题 Hero continuity morph、版本度量、来源/体积/时间芯片、状态徽章、更新到/跳过/取消跳过）+ 四步进度卡 + 更新说明卡 + 该 App 更新记录卡；默认窗口 1060×700（最小 860×600）
- [x] 丰富功能：搜索（名称/Bundle ID/来源，无匹配空态）、4 种排序、全局「更新记录」页（`engine.History`/`HistoryAll` + `store.AllHistory` 只读扩展）、完整「权限与自检」诊断页（约 8 项自检中文化、安装助手、关于卡：版本/GPL/复制诊断信息/打开 GitHub 仓库/token 指纹）、`Cmd+R` 检查更新 / `Cmd+Shift+U` 全部更新、列表方向键导航、右键菜单（更新/跳过/取消跳过/上次检查/复制 Bundle ID）
- [x] 测试与证据：`app/view_test.go` 重写为 16 个无窗口测试（含搜索/排序/历史/诊断/右键/快捷键/方向键/Reduce Motion/Dark/Reduce Transparency/无数据库降级，全部 `Untracked()==0`）；`app/gallery_test.go` 用 `ui.Tester.Image()` 无窗口渲染 10 张状态图库到 `docs/ui/gallery/`；产出 `app/DESIGN.md`、`docs/ui/conformance.md`、`docs/ui/motion-benchmark.md`、`docs/ui/golden-manifest.json`
- [x] 验证：gofmt / `go vet ./...` / `go test -count=1 ./...` / `(cd app && go tool mygo vet .)` 全绿；三端交叉编译通过；未打开 GUI 窗口（遵循不操控电脑约定）
- [ ] 未验证项（按 lucent-ui 证据规则标 `unverified`）：VoiceOver 实机朗读、200% 文本缩放 / 长英文 / RTL、真机 Reduce Motion/Transparency 人工确认、Release 设备 120fps / 4ms P95 trace、跨机器像素 golden
- [ ] 未发版：`app/mygo.json` 版本未动，未 tag / push / 发 Release（待用户决定）

### M10 反馈修订（2026-12-26，未发版）
- [x] 窗口通铺：`app/main.go` 使用 `TitleBarHidden`，去掉系统标题栏长条；Air 根层铺满整个窗口到顶部；侧栏与各页头部通过 `c.TitleBar()` 动态避让红绿灯（全屏/测试回退）；侧栏与标题块 `DragWindow()` 支持拖窗
- [x] 自有品牌应用图标：定稿为 macOS 27 Icon Composer 模板的白底黑 U 马蹄铁（`app/resources/AppIcon.icon`，Liquid Glass 内侧高光/折射/投影，深色自动切石墨底象牙白 U，4 个钉孔居中镂空）；`app/mygo.json` 配置 `macos.icon` 指向 `.icon`，构建经 `actool` 产出 `Assets.car` + `AppIcon.icns`；`app/resources/icon.png` 为 1024 回退图；窗口 `icoMark`/`emblem` 同步白底黑 U
- [x] ad-hoc 身份拒绝可确认继续：`verify.BundleOptions.AllowUnverifiedIdentity` + `Report.AdHocIdentityRefusal()`（仅当唯一失败是 `identity` 的 ad-hoc 无源签名拒绝时为真）→ `update.Options` → `engine.UpgradeOptions` → CLI `--allow-unverified-identity`；UI 失败进度卡显示「继续安装…」→ `ui.AlertDialog` 风险说明与「仍然继续安装」破坏性确认 → 带放行标志重试；其他硬校验失败不提供入口
- [x] 「设置」页替代「权限与自检」：新增 `internal/settings`（`settings.json`：`auto_check_on_launch` / `relaunch_after_upgrade` / `cache_dir`，原子写入、默认值、校验）与 `engine.Settings/SaveSettings/CacheUsage/CleanCache/DoctorAt`；设置页四张卡：通用（登录时启动、启动后自动检查更新、更新完成后重新打开 App）、临时文件（显示/更改/恢复默认/打开/清理与占用）、权限与助手（仅保留 App 管理权限与安装助手，失败才展开提示与按钮）、关于与诊断（版本/GPL/复制诊断信息/GitHub 仓库，完整 8 项自检默认折叠为「展开/收起」）；`app/system.go` 抽象登录项/目录选择/打开目录，测试注入 fake；侧栏入口改「设置」，仅在权限或助手异常时显示状态圆点
- [x] 测试与图库：`internal/settings` 单测、`verify` 放行/不放行单测、`engine` 设置与缓存清理单测；`app/view_test.go` 扩展到 23 个无窗口测试（设置页引导/折叠/通用开关/登录项/临时目录/自启动检查/继续安装确认/硬失败不放行）；图库更新为 13 张（新增设置页、通铺顶部、ad-hoc 继续安装与确认弹窗、自定义临时目录）
- [x] 验证：gofmt / `go vet ./...` / `(cd app && go tool mygo vet .)` / `go test -count=1 ./...` / 三端交叉编译 / `mygo build -platform darwin/universal -skip-dmg`；重装 `/Applications/Farrier.app` 并打开供验证
- [ ] 未发版：`app/mygo.json` 版本仍 0.1.0，未 tag / push / 发 Release

### M11 细节修订（2026-12-26，未发版）
- [x] 红绿灯按 lucent-ui `regular` 的 `screenMargin` 对齐：`TrafficLightPosition{16,16}`，距窗口左/上边缘各 16 DIP（系统原生 12 DIP 圆形与系统间距）；页面顶部内边距继续由 `c.TitleBar()` 计算避让
- [x] 列表与详情 Hero 显示 App 真实图标：新增 `internal/appicon`（解析 `Info.plist` 的 `CFBundleIconFile` / `CFBundleIconName` → bundle `.icns`，纯 Go 从 ICNS 容器提取合适尺寸 PNG，legacy 用 sips；失败回退首字母），`app/appicon.go` 按 bundle 路径缓存 128px 位图；`row` 增加 `Path`；单元测试 `TestAppIconFromBundleWithFallback` / `TestBuildRowsCarriesBundlePath` 与 `internal/appicon` 三项
- [x] 隐藏 App 列表滚动条滑块（`Scrollbars(false)`，滚轮/键盘滚动保留）；去掉 `RowStyle` 水平 padding，选中底色透镜占满列表宽度并与上方卡片左右边对齐
- [x] 侧栏去品牌头与版本药丸，顶部 48 DIP 留白避开 16 DIP 红绿灯；列表选中行改用品牌角色 `brand.fill/onFill`，hover 改为仅未选中时显示的绝对定位层（选中行不再叠灰）；详情页版本列固定 168 DIP ×2 + 16 DIP 箭头防跳动；去掉检查按钮外重复 spinner
- [x] 设置页可点击任意 App 行跳转详情（含当前已选中行）；「临时文件」卡升级为「存储与清理」：保留旧版本备份开关（`settings.json: keep_backups`，默认关，升级选项透传 `engine.UpgradeOptions.KeepBackups` 与 CLI `--keep-backup`）、旧版本备份占用与「清理备份」；`engine.BackupUsage/CleanBackups/removeBackup`、`update.Prepared.Cleanup`；升级/校验失败/下载解包失败不再残留 downloads/staging
- [x] 测试与图库：`app` 无窗口测试 27 个（新增 `TestSettingsClickAppOpensDetail`、`TestSettingsBackupsToggleAndClean`）、`engine` 备份清理单测、`update` Prepare 清理断言；13 张图库重渲染（存储与清理卡含备份占用）
- [x] 验证：gofmt / `go vet ./...` / `(cd app && go tool mygo vet .)` / `go test -count=1 ./...` / 三端交叉编译 / 图库 13 张重渲染 / universal 构建并重装打开 `/Applications/Farrier.app`
- [x] 更新日志兼容（多格式）：新增 `internal/changelog`：Markdown（保留软换行，含 HTML 块经 `markdown.Options.HTML` 回调转换）、HTML 片段/完整文档（去 `<meta>/<style>/<script>`，保留加粗小标题、列表、表格、代码块、details，转成 Markdown）、纯文本（保留换行）、仅 URL（链接卡 + 浏览器打开按钮）；`farrier info` 文本输出同步转换 HTML 日志；新增 `x/net/html` 依赖
- [x] 更新日志测试与图库：`internal/changelog` 4 个单测、`app` 新增 `TestNotesFormats`（5 个子测试），app 无窗口测试 28 个；图库增至 16 张（GAL-14 HTML 日志、GAL-15 URL 卡片、GAL-16 纯文本）
- [ ] 检查失败复查：CLI 复跑 21 个源仅 Telegram 更新源 `osx.telegram.org/updates/versions.xml` 15s 超时 1 项失败，其余 4 个为瞬态网络错误已恢复
- [ ] 未发版：`app/mygo.json` 版本仍 0.1.0，未 tag / push / 发 Release

### M12 品牌更新、外观模式与系统代理（2026-12-26，未发版）
- [x] 新品牌色：`app/lucent.overrides.json` 从棕色改为靛蓝/淡紫（浅色 `brand.fill/text #4640B8`、深色 `#BDB8FF`），并收敛浅/深色 `air.*` 空气层偏色；`resolve_tokens.py` 重新解析并通过对比度审计（sha256 `8cd21c20…e4cb9`），重新生成 `tokens.resolved.json` 与 `lucent_tokens_gen.go`；应用图标随品牌更新为靛蓝渐变 + 淡紫白马蹄铁
- [x] 暗色左上「待更新」英雄卡：`brandGlow` alpha 0.30→0.16，去掉暗色下浑浊棕色光斑；新暗色空气层为冷调墨蓝/紫黑，英雄卡保持近不透明表面
- [x] 外观模式：设置页「通用」新增 跟随系统 / 白天 / 黑夜 三段选择（`SegmentedBase` + 品牌滑动透镜），立即切换 `ui.Context` 主题并通过 `mygo.Theme.SetSource` 同步原生外观；`settings.json` 持久化 `appearance`，旧配置缺字段默认 system，首帧按保存值生效
- [x] 使用系统代理：`settings.json` 新增 `use_system_proxy`（默认开）；新增 `internal/sysproxy`，macOS 解析 `/usr/sbin/scutil --proxy` 的 HTTP/HTTPS/SOCKS（2 秒短缓存，PAC 自动配置不解析），非 macOS 回退环境变量；`engine.sourceSnapshot` 按偏好为源检查（15s 超时）与下载（无总超时）分别构造带代理传输层的客户端，注入 Client 时保持原样
- [x] 细节对齐：详情页/设置页滚动列去掉右侧 2 DIP 内边距，使右上「检查更新 / 全部更新」与下方卡片右边缘对齐；设置页压缩留白，权限缺失时自动把「权限与助手」卡提到通用卡之后，700 高默认窗口首屏仍可点击权限操作
- [x] 测试与图库：`internal/settings` 增加旧配置默认值与外观归一化测试；`internal/sysproxy` 6 个解析/传输层单测；`engine` 增加系统代理客户端选择与超时测试；`app` 增加 `TestSettingsAppearanceMode`、`TestSettingsDarkPreferenceAppliesOnOpen`、`TestSettingsUseSystemProxy`（无窗口测试 31 个）；图库增至 17 张（新增 GAL-17 暗色设置页）
- [x] 验证：gofmt / `gen_lucent_go.py --check` / `go vet ./...` / `mygo vet .` / `go test -count=1 ./...` / 三端交叉编译 / universal 构建并重装打开 `/Applications/Farrier.app`
- [ ] 未发版：`app/mygo.json` 版本仍 0.1.0，未 tag / push / 发 Release

### M13 暂停取消、失败文案与更新源扩充（2026-12-26，未发版）
- [x] 下载暂停 / 续传 / 取消：`internal/download` 保留 `.part` + `.part.meta`（URL/ETag/Last-Modified/总长），继续时带 `Range` + `If-Range`；校验 206 `Content-Range` 起点，416 或起点变化自动重下；完成时先算已有分片 SHA256 再追加，原子重命名；取消删除分片；`internal/update` 的 `Prepare` 保留可续传分片并清理其它陈旧文件；`internal/engine` 新增 `StagePaused` / `StageCanceled` 与 `CleanAppCache` 按 App 清理 downloads/staging
- [x] 界面暂停 / 继续 / 取消：单 App 进度卡提供「暂停」「继续下载」「取消更新」（仅在下载/校验/排队阶段，安装阶段说明不可暂停取消）；批量更新时头部切换为「暂停全部 / 继续全部 / 取消全部」，当前项暂停后队列停住，继续后从断点续传；取消清理缓存并给出提示；详情页主按钮在任务进行/暂停中禁用，避免与进度卡操作重复
- [x] 失败原因精简：新增 `app/errors.go` `friendlyError`，把 ad-hoc 身份拒绝、App 仍在运行、签名/校验失败、限流、超时、连接失败、权限、磁盘空间、helper 异常、解包失败等原始英文报错映射为简短中文原因；ad-hoc 下方说明缩短为一句；详情卡、活动区与更新记录统一使用友好文案（CLI 与历史保留原始错误供诊断）
- [x] 修复「继续安装…」无反应：移除确认弹窗对忙碌状态的拦截；批量/其他更新进行中时点击会记录待续队列并把该行置为排队，当前任务结束后自动带 `AllowUnverifiedIdentity=true` 重试；`TestContinueAlertDuringRunningBatchIsQueued` 覆盖
- [x] 版本区箭头居中：已安装 / 箭头 / 最新版本三列共用 40 DIP 定高盒并垂直居中，箭头在 20 DIP 盒内居中，切换 App 不跳动
- [x] 扩充更新源：新增 GitHub Releases 配方 ChatLab、Cicada、Filee、Pulse；新增 Electron `latest-mac.yml` 源（`recipes.Recipe` 支持 `source: electron`、`feed` / `feed_amd64`，`internal/source/electron.go` 解析 feed、按 asset 正则选包并解析相对 URL 与 sha256）及配方 Qoder CN、TeleAgent、uTools；本机覆盖预计从 21/93（4 个 GitHub 配方）提升到 28/93（8 个 GitHub + 3 个 Electron），可更新从 11 增至 15
- [x] GitHub Release 更新说明：Sparkle `releaseNotesLink` 指向 `github.com/<owner>/<repo>/releases/tag/<tag>`（或 `latest`）时，抓取该 Release 正文作为更新说明；抓取失败保留链接兜底；覆盖 S2Arm 等托管在 GitHub 的 Sparkle 应用
- [x] 测试与图库：`internal/download` 新增断点续传 / 取消清理单测；`internal/source/electron_test.go`；`internal/check` 新增 Electron 配方与 GitHub 更新说明抓取单测；`recipes` 校验 Electron 配方；`app` 无窗口测试增至 35 个（单 App 暂停继续取消、下载中取消、批量暂停继续取消全部、批量中继续安装排队）；图库增至 19 张（GAL-18 单 App 暂停、GAL-19 批量暂停）
- [x] 文档同步：更新 `README.md`、`docs/architecture.md`、`docs/coverage.md`、`docs/roadmap.md`、`app/DESIGN.md`、`docs/ui/conformance.md`、`docs/ui/golden-manifest.json`
- [x] 本地验证：gofmt / `gen_lucent_go.py --check` / `go vet ./...` / `mygo vet .` / `go test -count=1 ./...` / `-race` 并发用例 / 三端交叉编译 / helper 与 universal 构建（产物仅留在 `app/build/`）
> 说明：按用户要求本轮不安装替换运行中的 `/Applications/Farrier.app`、不打开应用；不 push / tag / 发 Release；构建产物仅留在 `app/build/darwin-universal/Farrier.app`。

### M14 数字防跳动、排序控件与失败修复（2026-12-26，未发版）
- [x] 动态数字不跳动：所有随进度变化的数字启用 OpenType `tnum` 等宽数字（侧栏待更新数、筛选计数、列表计数、头部摘要、行尾状态、进度百分比与体积、版本号、历史时间与设置占用）；列表行尾预留 78 DIP 固定右对齐列；下载进度拆为固定宽度百分比列（30 DIP 右对齐）+ 固定宽度体积列（118 DIP 右对齐）；右上「全部更新 (N)」固定 134 DIP 宽，避免完成一项时按钮宽度变化推动相邻按钮
- [x] 排序控件重做：移除左侧「默认排序」规则文案，左侧仅保留 App 数量；右侧按钮直接显示所选规则（默认排序 / 按名称 / 按状态 / 按体积）+ 升降序图标（新绘：上升/下降条形与上下箭头）；再次选择同一规则在升序/降序间切换；首次选择体积默认降序（大包在前），名称/状态默认升序；菜单项与按钮文案统一；新增图库 GAL-20 与 `TestSortMenu` 升降序断言
- [x] 失败排查与修复：
  - TablePro 0.88.0 → 0.92.1：Sparkle appcast 的 enclosure 是 `.tar.xz`，`internal/unpack` 之前只支持 `.dmg` / `.zip`，报 unsupported archive type。新增 `.tar.xz` / `.txz` / `.tar.gz` / `.tgz` / `.tar` 解包（系统 `tar -xf`）与单测；用临时 `FARRIER_HOME` 实测 `farrier verify TablePro` 下载、解包、EdDSA、team id 与公证校验 7 项全过
  - DaisyDisk 4.34.2 → 4.34.5、Downie 4 4.12.8 → 4.13.9：已安装 App 无 team id（DaisyDisk 由非开发者身份签名、Downie 为 ad-hoc），更新源只有旧 DSA 或已装 App 缺 `SUPublicEDKey`，无法验证来源签名 → 按设计默认拒绝自动安装（身份连续性检查）；新界面对这两类失败只显示简短中文原因并提供「继续安装…」风险确认，批量忙碌时排队到当前任务结束后自动重试
  - MiscKit 1.3.0 → 1.3.1：helper 等待 App 退出 30 秒超时（MiscKit 正在运行）→ 不改动用户正在使用的 App；新界面精简为「MiscKit 仍在运行，请先退出后再重试。」
  - 未知包格式的友好文案补充：暂不支持这种更新包格式，请前往官网下载
- [x] 测试与图库：`app` 无窗口测试 35 个（`TestSortMenu` 覆盖升降序切换）；`internal/unpack` 新增 `TestExtractTarXZ` / `TestExtractTarGzInFolder`；图库增至 20 张（GAL-20 排序降序状态）
- [x] 文档同步：README、DESIGN.md、conformance.md、golden-manifest.json、roadmap.md
- [x] 验证与安装：全量测试、竞态、三端交叉编译、helper 与 universal 构建后，按用户明确要求退出旧 Farrier、替换 `/Applications/Farrier.app` 并打开供验收
- [ ] 未 push / tag / 发 Release（版本号保持 0.1.0）

### M15 待更新卡渐变与版本箭头居中（2026-12-26，未发版）
- [x] 侧栏「待更新」卡重做：去掉原先 190×140 独立 `brandGlow` 色块（径向渐变在盒子边缘未收敛到透明导致矩形边），改为铺满整卡的两层渐变 `heroWash`（横向品牌淡染 0→0.035→0.07）+ `heroHalo`（右上径向柔光 0.12→0.045→0，215 DIP 半径），按 `lucentRadius.Panel` 圆角裁切；颜色只用 `cBrandFill` 角色，浅色与深色模式自动适配；保留 `LiveOpacity` 呼吸柔光与 Reduce Motion 静止
- [x] 详情版本区重排：左右版本列由 168 DIP 改为 120 DIP 定宽且标签/版本号居中，中间箭头容器 24 DIP，箭头由字体字符 `→` 换成 18 DIP 自绘 `icoArrow` 并严格居中；箭头位于两版本块中心的中点，切换 App 不跳动；`versionBlockHeight` 保持 40 DIP；新增 `TestVersionArrowCentered` 几何断言（箭头容器中心 X 等于两侧版本标签中心的中点，容器 24×40 DIP）
- [x] 重新渲染 20 张图库并人工复核 `01-updates-light.jpg`、`02-updates-dark.jpg`：待更新卡渐变连续无方块边界，箭头居中；文档同步 DESIGN.md / conformance.md / roadmap.md
- [x] 验证、构建并安装新版供验收
- [ ] 未 push / tag / 发 Release（版本号保持 0.1.0）

### M17 设置页重做、继续安装复用已解包产物（2026-12-26，未发版）
- [x] 设置页改为响应式双列卡片（`RepeatAutoFit(Fr(1).Min(320))`）：通用 + 存储与清理并排、权限与助手通栏健康条、关于与诊断通栏；统一 Card 半径/阴影/16 DIP 内边距、小图标标题、`ControlRow` 40 DIP 行高；去掉全部横贯细线，用留白、4 DIP 间距与 `surface.soft` 分组块表达层次
- [x] 存储卡重构：占用内联到「临时文件目录」标题（右对齐）；路径栏用 `surface.soft` 圆角 12 块；更改/恢复默认/打开/清理单行且使用标准 36 DIP 按钮；旧版本备份改为 `surface.soft` 分组块（首行标题+开关，次行份数/体积+清理备份）；正常/自定义/无备份三态均不挤压
- [x] 权限与助手：两列 `surface.soft` 圆角磁贴，图标（28 DIP 色块）、名称、徽章统一垂直居中；正常只显示名称与「已就绪」，异常才显示详情；App 管理权限失败时显示单行引导与「打开系统设置 / 重新检查」
- [x] 移除完整自检明细与 `checksOpen` 状态；关于卡仅在其它 doctor 检查 warn/fail 时列出「需要处理」项（`settingsIssues`，不重复权限/助手），复制诊断信息仍输出完整报告
- [x] 新增 `TestSettingsShowsOnlyActionableIssues`、`TestSettingsResponsiveGrid`，调整 `TestNoDatabase` 与图库 `09-settings-overview.jpg`（原 `09-settings-diagnostics.jpg`），重渲染并复核 `08/09/13/17` 设置页图
- [x] ad-hoc 身份拒绝后保留已解包 `Prepared` 到 `engine.pending`；「继续安装…」带 `AllowUnverifiedIdentity=true` 重试时跳过检查/下载，`Prepared.Reverify` 通过后直接安装；普通重试/跳过/清理缓存会丢弃 pending；新增 `TestContinueAfterAdhocReusesPreparedWithoutDownloading`
- [x] 修复 Qoder CN 检查失败：`ElectronFeed` 兼容 `releaseNotes: {}` 非文本节点（自定义 `UnmarshalYAML`），不再整份 feed 解析失败；新增 `TestFetchElectronFeedAcceptsEmptyMapReleaseNotes`，实网复测 Qoder CN 返回 0.5.17 → 0.6.12 可更新
- [x] 全量验证（fmt / token / vet / mygo vet / 全量单测 / race / 三端交叉编译）通过，构建 universal 并替换安装到 /Applications/Farrier.app
- [ ] 未 push / tag / 发 Release（版本号保持 0.1.0）

### M16 筛选对齐、顺序调整与设置页精简（2026-12-26，未发版）
- [x] 侧栏筛选段顺序改为 全部 / 已跳过 / 可更新，默认仍选中「可更新」；新增 tab 常量统一 `visibleRows`、`tabCount`、空列表与空详情文案
- [x] 去掉 `filterTabs` 组左右 4 DIP padding，透镜宽改为 `sidebarContentWidth/3 = 271/3 = 90.33 DIP`（`sidebarContentWidth = 304 - 1 右边框 - 32 页边距`），位置 `tab*filterSegmentWidth`；最左/最右段透镜与搜索框、列表选中行/悬浮层左右边对齐；新增 `TestFilterOrderAndRowAlignment` 几何与顺序断言
- [x] 设置页精简：移除页面副标题、外观说明、四个开关说明、临时文件目录说明；`settingsToggleRow` 改为标题 + 开关；`pageSubHeader` 支持无副标题；「保留旧版本备份」份数与大小改为标题后内联（`3 份 · 356.0 MB` / `暂无备份`），移除下方长说明
- [x] 图库 20 张重渲染并人工复核 `01-updates-light.jpg`、`05-skipped-empty.jpg`、`08-settings-permission.jpg`、`09-settings-diagnostics.jpg`、`13-settings-storage-custom.jpg`、`17-settings-dark-appearance.jpg`；更新测试与文档（DESIGN / conformance / README / roadmap）
- [ ] 校验、构建并安装新版（待本轮收口）
- [ ] 未 push / tag / 发 Release（版本号保持 0.1.0）

## M14 多渠道检查更新（2026-12-26）

- [x] App Store 渠道：识别 `_MASReceipt` / `iTunesMetadata.plist`，iTunes Lookup（`cn` 优先，回退 `us`，按 bundle id 精确匹配）；更新行提供「在 App Store 更新」入口，不下载/不覆盖 MAS 副本；检查失败写入 `apps.last_error`，重开不被误判成已是最新
- [x] 多源优先级与手动覆盖：`source_overrides`（schema v4）与 `farrier source <app> --sparkle/--github/--electron/--cask/--appstore/--clear`；优先级 手动覆盖 > App Store > Sparkle > 内置配方 > Electron 自动发现 > Homebrew Cask
- [x] Homebrew Cask：读取 `formulae.brew.sh/api/cask.json`（12h 缓存 + ETag + 304 刷新），按 `.app` artifact 名唯一匹配，`url + sha256` 作为候选；`auto_updates` 解析保留（未做跳过逻辑）
- [x] Electron 自动发现：读取 `Contents/Resources/app-update.yml`（generic / s3 / github）；非法/空配置视为未覆盖不报错
- [x] 托管分类：Setapp、Adobe Creative Cloud、Microsoft AutoUpdate 标为外部管理，不批量更新、不混入已是最新；MAS 收据优先于托管判断
- [x] 真机实测：`farrier check` 命中 60/93（64.5%，原 28/93），14 个更新（6 个 App Store 交回商店 + 8 个可自动更新），3 个 App Store not-found 失败持久化；详见 [docs/coverage.md](coverage.md)
- [x] 单测：App Store / Homebrew / Electron 发现 / 多源优先级 / override / engine handoff / store schema v4 + 迁移 / UI 行状态与动作
- [ ] 待后续：App Store not-found 回退到下一候选源；Homebrew `auto_updates` 语义；Tauri/SOFA 等 P2 通道；`docs/ui` 图库新增 App Store / 外部管理态

## M15 App Store Mac 版本修正、详情页图标与升级校验修正（2026-12-26，未发版）

- [x] App Store universal purchase：iTunes Lookup 返回的是 iOS 版本（IT之家 9.56 / TencentMeeting 3.50.10），改为读取 `?platform=mac` 商店页取 Mac 版本（9.31 / 3.50.0）；候选链接改为 `macappstore://...?mt=12` 直接打开 Mac App Store；页面不可用时按 lookup 不新于本机视为最新
- [x] 详情页大图标直接用 App 原始图标，不再套阴影/外框
- [x] 升级校验修正：EdDSA 仅在 Sparkle 源强制，Homebrew 源（OrbStack / WeChat / UPDF）按 cask sha256 认证，修复「已发布 SUPublicEDKey 但 Homebrew 更新没有 edSignature」导致的多 App 升级失败；补 `ed_signature` 中文错误映射
- [x] 真机验证：`farrier verify OrbStack`、`farrier verify WeChat` 全项通过；UPDF 为 ad-hoc 且 cask 无 sha256，按设计走「继续安装…」确认
- [x] 覆盖率复核：60 个源命中，10 个可更新 + 1 个已跳过 + 3 个 App Store not-found 错误；详见 [docs/coverage.md](coverage.md)

## 排期

| 周 | 日期 | 里程碑 |
|---|---|---|
| W1 | 12/28 – 1/3 | M0（含 MyGo 探路）、M1，M2 起步 |
| W2 | 1/4 – 1/10 | M2 完成、M3、M4 |
| W3 | 1/11 – 1/17 | M5、M6，M7 起步 |
| W4 | 1/18 – 1/24 | M7、M8 → **0.1.0** |

## P1（0.2–0.3，2–4 周）

- 更多源：App Store / Homebrew Cask / Electron `app-update.yml` 自动发现已在 2026-12-26 接入（见 M14），后续补 Tauri / SOFA / 更多 Electron 配方让未覆盖 App 继续减少
- 远程配方仓 `farrier-recipes` + 客户端 ETag 拉取
- 定时检查 + 系统通知（MyGo 自带通知）
- 回滚入口、更新历史
- 自更新（MyGo 自带签名自动更新）
- 批量并行下载、全部更新

## P2 Windows（预览能力已完成，2026-12-28）

- [x] 扫描：开始菜单快捷方式（`%APPDATA%`/`%ProgramData%` Start Menu，纯 Go 解析 `.lnk`、过滤噪音）+ 注册表 Uninstall（HKLM/HKCU 64/32 位视图）+ 便携单文件 EXE 目录（`%LOCALAPPDATA%\Programs`、`~/Apps`、`~/PortableApps`）；补全 `InstallKind`（MSI/NSIS/Inno）、`InstallLocation`、`UninstallCommand`；schema 升至 V8
- [x] 校验：摘要/Ed25519 + Authenticode（PowerShell `Get-AuthenticodeSignature`，告警不阻断）；Windows 安装包按单文件校验版本
- [x] 替换：`farrier-helper.exe` 等待目标进程退出后替换单文件 EXE、失败回滚；MSI（`msiexec /i /qn /norestart`）与 NSIS（`/S`）安装器模式静默升级，成功后重扫刷新版本；跨卷/重启后延迟替换未做
- [x] 兜底源：winget 只查不装（批量 `winget upgrade --include-unknown --disable-interactivity --accept-source-agreements`，本地化表格解析、名称/版本匹配，UI 复制 `winget upgrade --id` 命令）
- [x] Windows 应用图标提取（`.ico` 解析 + `PrivateExtractIconsW` 提取 EXE 图标）
- [x] MyGo NSIS 安装器（per-user `%LOCALAPPDATA%\Programs\Farrier`）与 `release.yml` 统一三平台工作流（原 Windows Preview 已并入；arm64/amd64 安装器 + 便携 ZIP）

## P3 Linux（2–3 周）

- [x] 只读检测 dpkg / rpm / flatpak / snap，更新委派给包管理器（`ManagedBy` 由对应包管理器管理）
- [x] AppImage 自更新：XDG `.desktop` + 独立 AppImage 扫描、摘要/Ed25519 校验、helper 原地替换/回滚、版本 sidecar（zsync 增量更新暂未做）
- [x] MyGo 窗口（同一套前端；Linux `webview:false`，不依赖 WebKitGTK）与静态 Linux helper（arm64/amd64）
- [x] CLI 不依赖显示环境：`farrier` 二进制解析 CLI 子命令后直接走 `internal/cli`，SSH 下可用；默认资产规则按平台选择 `.AppImage`

## 风险与对策

| 风险 | 影响 | 对策 |
|---|---|---|
| MyGo 1.0 beta 很新，API 可能变 | UI 返工 | UI 做薄只调 `internal/`；不行就换 Wails 或 SwiftUI，core 不动 |
| `SUFeedURL` 写死在代码不在 Info.plist | 自动探测漏 | P1 用配方 / Homebrew cask 补，P0 接受 |
| GitHub API 匿名 60 次/小时 | 检查失败 | ETag 缓存 + 可选 token |
| TCC App Management 被拒 / 周期性重确认 | 无法替换 | `doctor` 自检 + 明确引导文案 |
| App 正在运行 | 替换失败 | 先请求退出，超时直接报错，不动文件 |
| 已装 App 未公证 / 是 ad-hoc（自家 App） | 公证校验不可用 | 按签名形态分级：同 team id 即可；ad-hoc 必须 EdDSA/digest |
| 签名证书一年到期 / 换身份 | CI 签名失效或 TCC 重问 | 重跑 `scripts/upload-signing-cert.sh` 重传 |
| dmg 里多个 App / 命名不一 | 找错包 | 一律按 bundle id 找，不看文件名 |
| macOS 15.1+ 权限反复 | 体验差 | 文案说明 + 失败后一键重试 |

## 已确认的输入（2026-12-26）

- **GitHub**：`gexiaosen/Farrier`（public，GPL-3.0）→ module `github.com/gexiaosen/farrier`
- **证书**：不买付费证书；复用 MiscKit 的免费 **Apple Development** 身份（`Apple Development: gexiaosen@outlook.com (AK52JP2G5T)`），已写入 Farrier Secrets
- **许可证**：仓库已有 GPL-3.0 `LICENSE`；源文件头 SPDX 用 `GPL-3.0-or-later`（要 `-only` 说一声）
- **本机 Go**：`go1.27.5 darwin/arm64` ✓（MyGo 要求 1.27+）
### M18 Linux 预览收尾与 Windows 预览能力（2026-12-28，未提交/未发版）
- [x] Linux 收尾：`scripts/build-helper.sh` 同时产出 macOS universal 与 Linux/Windows arm64+amd64 helper；非 macOS 设置页隐藏 App 管理权限，`doctor` 显示平台专属说明；CLI 无显示环境可用；AppImage 扫描 + 端到端自更新测试在 Ubuntu 24.10 aarch64 实机通过（`go test ./...` 全绿、Xvfb GUI 验证），用户确认 Linux 可出预览版
- [x] Windows 扫描/模型：`FormatExe`/`FormatWin32`；`internal/scan/scan_windows.go` 读取注册表 Uninstall（过滤系统组件/更新/补丁）与便携 EXE，PE 版本资源 + 文件名兜底，sidecar 覆盖版本；`internal/host/version_windows.go` 读取 Windows 11 版本
- [x] Windows 解包/校验：`internal/unpack/unpack_windows.go` 支持单 EXE 与单个顶层 EXE 的 ZIP（zip slip 防护、MZ 校验）；`internal/verify/authenticode_windows.go` 查 Authenticode，`bundle.go` 增加 Windows EXE 身份链（摘要/Ed25519/Authenticode，缺失身份时 `exeIdentityRefusal` 可确认继续）；默认 GitHub/Electron/recipe 资产规则为 `\.(exe|zip)$`
- [x] Windows 替换/引擎/UI：`farrier-helper.exe`（`.exe` swap 类型、MZ 防御、Windows 权限提示）；`process_windows.go`（Toolhelp32 + QueryFullProcessImageName 查进程、启动/脱离）；引擎升级成功写入 EXE sidecar；`app/errors.go` Windows 错误文案与「继续安装」说明
- [x] Windows 测试：`scan_windows_test.go`、`helper_windows_test.go`、`unpack_windows_test.go`、`bundle_exe_test.go`、`upgrade_exe_windows_test.go`；在 Parallels Windows 11 Arm64 虚拟机原生 `go test ./...` 全绿（真实 `farrier-helper.exe` 替换 EXE 端到端通过）；CLI `--version` / `doctor` / `list` 实机通过；`mygo build -platform windows/arm64 -skip-installer -skip-dmg`（另出 amd64）产出便携 `Farrier.exe` 并随包携带 `bin/farrier-helper.exe`；VM 控制台会话启动 arm64 包并用 Parallels 截屏确认主窗口正常渲染（仅首屏静态验收，未逐页交互），随后对最终包再次启动冒烟通过
- [x] Windows 收尾：开始菜单快捷方式扫描、安装信息补全、应用图标提取、winget 兜底、MSI/NSIS 安装器模式、NSIS 预览包（原 Windows Preview 工作流，现已并入统一 `release.yml`）；Windows 虚拟机原生 `go test ./...`/`go vet ./...` 全绿，真实快捷方式扫描、真实 EXE 图标提取与版本字符串解析、真实 winget 检查（匹配 Microsoft OneDrive）、NSIS 安装器静默安装/替换（Farrier 自身）与 7-Zip MSI 静默安装/重装（含 `msi-*.log`）验证；winget 详情页与主窗口实机截图验收
- [ ] 未做：Windows 逐页 GUI 交互验收（仅主窗口与 winget 详情页截图）；跨版本第三方 MSI/NSIS 升级真实样本（已用 Farrier NSIS 安装器与 7-Zip MSI 验证静默安装/重装链路）；Inno/其他包装器自动安装（保持手动更新）
