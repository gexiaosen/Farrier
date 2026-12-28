# Farrier

**Keep every app well-shod.**

Farrier（蹄铁匠）是一个开源的、跨平台的本机软件更新器：扫描本机已安装的 App，从多个渠道（Mac App Store / Sparkle / GitHub Releases / Electron `latest-mac.yml` / Homebrew Cask）询问有没有新版，严格校验签名后替你完成下载与替换；App Store 应用交回 App Store 更新。

> 状态：macOS **0.1.0 已发布** → [Releases](https://github.com/gexiaosen/Farrier/releases/tag/v0.1.0)；**0.2.0** 起统一提供 macOS、Windows、Linux 三平台构建，由 `Release` 工作流打包到 draft Release 审核后发布。三端能力：macOS 完整更新链，Linux（AppImage 自更新），Windows（便携 EXE / MSI / NSIS 自更新、winget 兜底检查）。
> `main` 分支的桌面 UI 已按 Lucent UI 重做（见 [app/DESIGN.md](app/DESIGN.md) 与 [状态图库](docs/ui/gallery/)）。

## 系统要求

| 平台 | 最低支持版本 | 架构 | 运行依赖 |
| --- | --- | --- | --- |
| macOS | macOS 15.0+ | arm64 + x86_64（universal） | 无 |
| Windows | Windows 10 1809（OS build 17763）+ | arm64 + x86_64 | 无（winget 兜底需系统带 App Installer / winget） |
| Linux | Ubuntu 24.04 LTS / Debian 13 / Fedora 40+ | arm64 + x86_64 | GTK 4.14+（原生 UI，不需要 WebKitGTK） |

## 设计要点

- **多渠道检查更新**：优先级为「手动覆盖 > App Store > Sparkle > 内置配方 > Electron 自动发现 > Homebrew Cask」。有 `SUFeedURL` 的读 Sparkle appcast；带 Mac App Store 收据的走 iTunes Lookup 并交回 App Store（不覆盖商店副本）；没有的按配方（`recipes/*.yaml`）映射到 GitHub Releases / Electron `latest-mac.yml`，再读 bundle 内 `app-update.yml`，最后用 Homebrew Cask 目录（`url + sha256`）兜底；Setapp / Adobe / Microsoft AutoUpdate 标记为「外部管理」不直接替换；都没有的保持「未覆盖」不瞎猜。手动覆盖用 `farrier source <app> --cask/--github/--sparkle/--electron/--appstore`，写入 SQLite `source_overrides`
- **分级校验**：bundle id 相同、版本更新、minOS 兼容、`codesign --verify --deep --strict` 全架构有效；源侧签名（Sparkle EdDSA / GitHub digest）有则必验；身份连续性按已装 App 的签名形态决定（team id / 公证 / ad-hoc 需 EdDSA 或 digest）。ad-hoc 且无源侧签名时默认拒绝自动安装，只提供下载链接；用户确认信任来源后可在界面弹窗里「仍然继续安装」，或 CLI 显式传 `--allow-unverified-identity`，其余硬门槛仍不可绕过。失败提示只显示简短中文原因（如发布者身份无法确认、App 仍在运行、网络或权限问题），不暴露原始英文报错
- **安全替换**：独立 `farrier-helper` 等目标 App 退出后原子替换，失败回滚，成功后重启（macOS `.app`、Linux `.AppImage`、Windows 便携 `.exe`）；Windows 的 MSI/NSIS 安装项校验后交给系统安装器静默升级
- **CLI 一等公民**：`farrier list` / `check` / `verify` / `upgrade`（含 `--all`） / `skip` / `source` / `info` / `doctor`，全部支持 `--json`
- **三端 UI**：MyGo（`github.com/egoist/mygo`），纯 Go、无 cgo；界面按 [Lucent UI](app/DESIGN.md) 设计语言重做——轻盈空气层 Air/Content/Control 分层（靛蓝/淡紫品牌色）、明暗主题与跟随系统、语义令牌（`app/tokens.resolved.json` 由 resolver 审计，`app/lucent_tokens_gen.go` 确定性生成，CI 检查漂移）
- **桌面窗口功能**：隐藏系统标题栏通铺窗口（自绘 Air 背景、红绿灯按 Lucent regular 16 DIP 边距定位并支持拖窗）、自有品牌应用图标（靛蓝渐变马蹄铁，随品牌色更新）、扫描到的 App 显示其真实应用图标（读取 bundle 的 `.icns`，读不到才回退首字母）、搜索（名称 / Bundle ID / 来源）、4 种排序（排序按钮直接显示当前规则与升降序图标，再次选择同一规则切换升降序）、无滑块列表（选中/悬浮底色与上方搜索框、筛选三段等宽对齐）、筛选三段（全部 / 已跳过 / 可更新）、行右键菜单、`Cmd+R` 检查更新 / `Cmd+Shift+U` 全部更新、四步进度卡（下载→校验→安装→完成）、单 App 与批量更新的暂停 / 继续 / 取消（下载保留部分文件并断点续传，取消清理缓存）、ad-hoc 身份拒绝后的「继续安装…」确认流（保留已解包产物，确认后直接复用安装不再重新下载；批量进行中点击会排队，当前任务结束后自动继续）、App Store 更新行提供「在 App Store 更新」入口（一键打开商店，不进入批量自动更新），外部管理 App 显示「外部管理」徽章与原因；检查失败持久化（`last_error`），重开应用不会被误判成已是最新；更新说明支持 Markdown / HTML / 纯文本 / 网页链接并在 Sparkle 指向 GitHub Release 时抓取 Release 正文、App 更新记录卡、全局「更新记录」页、「设置」页（响应式双列卡片：通用外观跟随系统/白天/黑夜与四个开关；存储与清理的临时目录、占用与清理、旧版本备份份数/体积内联与清理；权限与助手健康条仅异常时展示详情并给出处理入口；关于与诊断去掉完整自检清单，只列出需要处理的问题，保留复制诊断信息与 GitHub 入口）、Reduce Motion / Reduce Transparency 适配

## 安装

### macOS

从 [Releases](https://github.com/gexiaosen/Farrier/releases) 下载 `farrier-<version>.dmg`（macOS 15+，universal：arm64 + x86_64），打开后把 Farrier 拖进「应用程序」。

> 没有付费 Apple 开发者账号：安装包用免费的 Apple Development 证书签名，**未公证**，首次打开请在「应用程序」里**右键 Farrier → 打开**。
> 替换其他 App 需要「App 管理」权限（系统设置 → 隐私与安全性 → App 管理），应用内会引导。

命令行版下载 `farrier-<version>-macos-universal.tar.gz`（universal：arm64 + x86_64），解压后把 `farrier` 和 `farrier-helper` 放在同一目录（或加进 `PATH`）：

```sh
./farrier doctor
./farrier check
./farrier upgrade --all
./farrier upgrade <app> --allow-unverified-identity   # 仅在确认信任 ad-hoc 更新来源时显式放行身份连续性
```

`SHA256SUMS` 用于校验下载文件。

也可以用 Homebrew 装（自建 tap：[gexiaosen/homebrew-tap](https://github.com/gexiaosen/homebrew-tap)；Homebrew 7 对第三方 tap 要显式信任）：

```sh
brew tap gexiaosen/tap
brew trust gexiaosen/tap
brew install --cask gexiaosen/tap/farrier
```

### Windows（Windows 10 1809+，arm64 / x86_64）

- 安装版：下载并运行 `farrier-setup-<version>-arm64.exe` 或 `farrier-setup-<version>-amd64.exe`，按用户安装到 `%LOCALAPPDATA%\Programs\Farrier`。
- 便携版：解压 `farrier-<version>-windows-<arch>-portable.zip` 后运行 `Farrier.exe`。
- 命令行：`Farrier.exe --version`、`Farrier.exe doctor`、`Farrier.exe check` 等与 macOS CLI 一致；`winget` 只作为无源应用的检查兜底，不自动安装。

### Linux（arm64 / x86_64，GTK 4.14+）

- Debian / Ubuntu：安装 `farrier_<version>_<arch>.deb`（依赖 `libgtk-4-1 >= 4.14`）。
- Fedora / RHEL 系：安装 `farrier-<version>-1.<arch>.rpm`。
- 通用压缩包：下载 `farrier-<version>-linux-<arch>.tar.gz`，与 `install.sh` 放在同一目录后执行 `sh install.sh farrier-<version>-linux-<arch>.tar.gz`（安装到 `~/.local/farrier.app`，不需要 root）。
- 支持基线：Ubuntu 24.04 LTS / Debian 13 / Fedora 40+；MyGo 原生 UI 需要 GTK 4.14+，不依赖 WebKitGTK。

## 仓库结构

```
cmd/farrier/          CLI 薄包装（桌面版二进制在解析参数后前置分发，无显示环境可用）
cmd/farrier-helper/   替换助手（等目标退出 → 备份 → 替换 → 重启 / 回滚；支持 .app、.AppImage 与 .exe）
internal/cli/         CLI 实现（list / check / verify / upgrade / skip / info / doctor / source）
internal/model/       共享数据模型：InstalledApp、UpdateCandidate
internal/version/     版本比较（对齐 Sparkle SUStandardVersionComparator）
internal/scan/        本机 App 扫描（macOS：/Applications、~/Applications、Info.plist、codesign；Linux：XDG .desktop、Flatpak/Snap/APT/RPM、AppImage；Windows：开始菜单快捷方式 + Uninstall 注册表 + 便携 EXE 目录，识别 MSI/NSIS/Inno 安装类型）
internal/store/       SQLite（modernc.org/sqlite）持久化
internal/config/      数据 / 缓存 / 日志目录
internal/host/        宿主信息（macOS 版本）
internal/source/      Sparkle appcast 解析、选版与 EdDSA 签名、GitHub Releases、Electron latest-mac.yml 与 app-update.yml 自动发现、App Store iTunes Lookup、Homebrew Cask 目录
internal/check/       并发检查调度与多源优先级（farrier check）
internal/download/    下载器（仅 HTTPS、重试、暂停/续传 Range+If-Range、取消清理、流式 sha256）
internal/unpack/      解包（macOS：dmg 挂载拷出 / zip / tar.xz·tar.gz；Linux：AppImage 暂存；Windows：单 EXE、含单个顶层 EXE 的 ZIP，或 MSI/NSIS 安装包暂存）
internal/verify/      EdDSA 验签 + 分级校验链（Bundle）
internal/update/      Prepare 管道：下载 → 解包 → 校验 → staging
internal/install/     替换：job 文件、启动 helper、换包 / 回滚 / 崩溃自愈（Linux/Windows 替换单文件 AppImage / EXE）；Windows MSI 走 msiexec /qn、NSIS 走 /S 静默安装
internal/engine/      CLI 与 UI 共用的核心：Check / Upgrade（带进度回调）/ Skip / Doctor
app/                  MyGo 桌面 UI（原生 ui 组件；Lucent UI：DESIGN.md、lucent.overrides.json、tokens.resolved.json、lucent_tokens_gen.go、theme/icons/view/detail/pages/model/actions）
docs/                 架构选型（architecture.md）、开发计划（roadmap.md）、发布说明（releases/）
recipes/              内置更新配方（YAML + schema.json，go:embed，Go 包）
scripts/              打包与签名脚本：build-helper.sh、package-cli.sh、render-cask.sh、upload-signing-cert.sh；以及 Lucent token → Go 生成器 gen_lucent_go.py
```

## 开发

需要 Go 1.27+（本机 `go1.27.5`）。国内网络拉依赖需要代理：

```sh
go env -w GOPROXY=https://goproxy.cn,direct
```

```sh
go build ./...                 # 构建 CLI 与 UI
go test ./...                  # 单测
go vet ./...
go run ./cmd/farrier list      # 扫描并列出本机 App
go run ./cmd/farrier --json list
go run ./cmd/farrier check     # 检查有更新的 App
go run ./cmd/farrier verify iina   # 下载 + 解包 + 校验，不安装
go run ./cmd/farrier skip iina     # 跳过 iina 当前待装的版本（--clear 取消）
go run ./cmd/farrier source WhatCable --cask whatcable   # 手动指定/覆盖一个 App 的更新源（--clear 取消）
go run ./cmd/farrier info iina     # 查看一个 App 的全部已知信息与历史
go run ./cmd/farrier doctor        # 自检：helper / 权限 / 目录 / 数据源

# upgrade 需要 helper 与 farrier 在同一目录（或设置 FARRIER_HELPER）
go build -o /tmp/farrier-bin/ ./cmd/farrier ./cmd/farrier-helper
/tmp/farrier-bin/farrier upgrade iina --relaunch=false

go test ./app                  # UI 无窗口测试（ui.NewTester，不弹窗）
cd app && go tool mygo vet .   # MyGo 专用静态检查

# UI 令牌：差异只在 app/lucent.overrides.json；改完重新解析并生成 Go 层（CI 会检查漂移）
#   （需要本机有 lucent-ui 技能目录，脚本路径按实际位置替换）
python3 <lucent-ui>/scripts/resolve_tokens.py --overrides app/lucent.overrides.json --output app/tokens.resolved.json
python3 scripts/gen_lucent_go.py            # 重新生成 app/lucent_tokens_gen.go；--check 只检查不写
cd app && FARRIER_GALLERY_DIR=../docs/ui/gallery go test -count=1 -run TestGallery .   # 无窗口渲染状态图库

# 本地打包（helper 按平台构建，也可不带参数构建全部；CI 统一由 Release 工作流出包）
./scripts/build-helper.sh                                  # farrier-helper：macOS universal + Linux/Windows arm64/amd64 → app/resources/*/bin/
(cd app && go tool mygo build -platform darwin/universal)  # app/build/darwin-universal/Farrier.app + farrier-0.2.0.dmg（最低 macOS 15）
(cd app && go tool mygo build -platform linux/arm64,linux/amd64)   # 需要 GTK 4.14+ 运行时；生成 tar.gz / deb / rpm
(cd app && go tool mygo build -platform windows/arm64,windows/amd64 -skip-dmg)  # 便携 EXE + NSIS 安装器（本地需 makensis）
./scripts/package-cli.sh 0.2.0 dist                        # CLI：farrier + farrier-helper → farrier-0.2.0-macos-universal.tar.gz
./scripts/render-cask.sh 0.2.0 dist/farrier-0.2.0.dmg      # Homebrew cask 片段
```

**发版**：`app/mygo.json` 的 `version` 与 tag 一致（如 `v0.2.0`）→ `git tag v0.2.0 && git push origin v0.2.0` → `.github/workflows/release.yml` 在 CI 里并行构建 macOS（证书签名并核对 DR 含 `anchor apple generic`）、Windows（NSIS 安装器 + 便携 ZIP）、Linux（tar.gz + deb + rpm），统一上传到一个 **draft Release**（含 `SHA256SUMS`），检查后手动发布。发布说明在 `docs/releases/v<version>.md`。

数据默认放在：

- macOS：`~/Library/Application Support/Farrier/`、`~/Library/Caches/Farrier/`、`~/Library/Logs/Farrier/`
- Linux：`~/.local/share/farrier/`、`~/.cache/farrier/`、`~/.local/state/farrier/`
- Windows：`%APPDATA%\Farrier\`（数据）、`%LOCALAPPDATA%\Farrier\cache`、`%LOCALAPPDATA%\Farrier\logs`
- 设置 `FARRIER_HOME` 可整体重定向（测试 / 便携用）

**Linux 说明**：扫描 XDG `.desktop` 条目与常见 AppImage 目录；Flatpak、Snap、APT、RPM 安装的软件标为外部管理、只读展示不直接替换；AppImage 作为可自更新格式，按更新源摘要或 Ed25519 签名校验后由 `farrier-helper` 原地替换并支持回滚，升级成功后版本记录在 AppImage 旁的隐藏 sidecar（`.<文件名>.farrier.json`）。打包后的 `farrier` 二进制可直接在 SSH/无显示环境运行 `list`、`check`、`doctor`、`upgrade` 等命令，不会初始化图形界面。

**Windows 说明（Windows 10 1809+，arm64 / x86_64）**：

- **扫描**：同时读取开始菜单快捷方式（`%APPDATA%` 与 `%ProgramData%` 的 Start Menu，解析 `.lnk`、过滤卸载/帮助/系统工具噪音）和机器/用户 Uninstall 注册表（HKLM/HKCU 64/32 位视图），并扫描 `%LOCALAPPDATA%\Programs`、`%USERPROFILE%\Apps`、`%USERPROFILE%\PortableApps` 下的便携 EXE；自动识别 MSI（Windows Installer）、NSIS、Inno 安装类型，补全安装目录、卸载命令与主 EXE。应用图标优先读取快捷方式/注册表图标（`.ico` 解析或 `PrivateExtractIconsW` 提取 EXE 图标）。
- **检查**：静态源（GitHub Releases / Electron / 内置配方等）之后，对没有匹配源的 Win32 应用批量调用一次 `winget upgrade --include-unknown --disable-interactivity --accept-source-agreements`，按名称与已装版本匹配作为兜底候选；winget 只检查不安装，界面显示「复制 winget 命令」并复制 `winget upgrade --id "<ID>"`。
- **安装**：便携 `.exe` 与单个顶层 `.exe` 的 ZIP 仍由 `farrier-helper.exe` 原子替换并支持回滚；MSI 与 NSIS 应用（`InstallKind` 为 `msi`/`nsis`）校验摘要/Ed25519/Authenticode 后，以 `Mode=installer` 交给 helper：MSI 执行 `msiexec /i <包> /qn /norestart`（日志写到 `%LOCALAPPDATA%\Farrier\logs`，处理 3010/1641 重启码，1603/1925 提示需管理员权限），NSIS 执行 `<安装器>.exe /S`，成功后重扫注册表刷新版本。Inno 或其他 Win32 包装器、winget 候选仍标记为手动更新。
- **打包**：MyGo 生成按用户的 NSIS 安装器 `farrier-setup-<version>-<arch>.exe`（安装到 `%LOCALAPPDATA%\Programs\Farrier`，带开始菜单快捷方式与卸载器）；`.github/workflows/release.yml` 在 `windows-latest` 构建 arm64/amd64 安装器与便携 ZIP，连同 macOS 与 Linux 产物统一上传 draft Release。

## 文档

- UI 契约：[app/DESIGN.md](app/DESIGN.md)
- UI 一致性证据：[docs/ui/conformance.md](docs/ui/conformance.md)、[状态图库](docs/ui/gallery/)、[动效基准](docs/ui/motion-benchmark.md)
- 架构选型：[docs/architecture.md](docs/architecture.md)
- 开发计划：[docs/roadmap.md](docs/roadmap.md)
- 发布说明：[docs/releases/v0.2.0.md](docs/releases/v0.2.0.md)、[docs/releases/v0.1.0.md](docs/releases/v0.1.0.md)
- 本机覆盖率实测：[docs/coverage.md](docs/coverage.md)

## 许可证

[GPL-3.0](LICENSE)

> 更新说明兼容：Markdown（含混合 HTML 块）、HTML 片段/完整文档（自动去样式转成小标题、列表、表格、代码块）、纯文本（保留换行）以及只提供 release-notes 网页链接的 Sparkle 源（显示「查看更新说明」按钮）；链接指向 GitHub Release 标签页时自动抓取该 Release 正文，失败保留链接兜底。
