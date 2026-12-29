# Farrier 架构选型

> 状态：v0.3 · 2026-12-26 · 技术栈 Go + MyGo
> 仓库 github.com/gexiaosen/Farrier · module github.com/gexiaosen/farrier · 本机 Go 1.27.5 ✓ · 协议 GPL-3.0（LICENSE 已入库）
> 范围：P0（macOS 首发）→ 三端

## 1. 一句话定位

把本机已安装的 App 扫描出来，通过软件自带的更新源判断有没有新版，校验签名后替用户完成替换——**开源、跨平台、本地优先，不上传任何清单**。

## 2. 设计原则

1. **安全优先**：硬校验失败一律拒绝，宁可让用户手动装，也不放行可疑包；唯一的显式例外是 ad-hoc App 缺少源侧签名的身份连续性拒绝——默认拒绝自动安装，用户明确确认信任来源后可由界面弹窗或 CLI `--allow-unverified-identity` 降级为警告，bundle id、版本、minOS、代码签名、源侧签名校验不因此放宽。
2. **本地优先**：无账号、无服务端、无遥测。
3. **核心只有一份**：扫描 / 判断 / 校验 / 替换逻辑全部在 `internal/`，CLI 与三端 UI 共用。
4. **可脚本化**：CLI 是一等公民，`--json` 输出是 UI 与外部集成的稳定契约。
5. **少造轮子**：平台能力（ditto / hdiutil / codesign / spctl）先调系统自带工具。
6. **UI 做薄**：UI 只做展示与触发，决策和动作都在 core——将来换 UI 框架零成本。
7. **UI 设计语言统一（Lucent UI）**：视觉与动效契约写在 `app/DESIGN.md`，令牌只在 `app/lucent.overrides.json` 声明差异，`app/tokens.resolved.json` 由 lucent-ui resolver 审计，`app/lucent_tokens_gen.go` 由 `scripts/gen_lucent_go.py` 确定性生成（CI 检查漂移）；组件只消费语义角色，不复制原始色值；原生 MyGo 控件保持原生，不引入 Web 前端。

## 3. 关键选型（决策表）

| # | 决策点 | 选型 | 备选 | 理由 |
|---|---|---|---|---|
| D1 | 核心语言 | **Go 1.27+** | Rust | 编译秒级、`CGO_ENABLED=0` 任意机器交叉编译、单文件静态二进制 |
| D2 | 三端 UI | **MyGo**（github.com/egoist/mygo，MIT） | Wails / Fyne / SwiftUI | 一套 Go 覆盖 mac/Win/Linux；纯 Go 无 cgo；系统 WebView 网页前端或 Go 原生 UI 可混用；自带托盘 / 菜单 / 通知 / 全局快捷键；自带打包、签名、公证、自动更新 |
| D3 | UI ↔ 核心 | **同进程直调 `internal/` 包** | 子进程 JSON | UI 与 core 编进同一个 Go 二进制，少一层桥接 |
| D4 | CLI | **cobra** + `--json` 契约 | stdlib flag | 子命令结构清晰，用户熟 |
| D5 | 并发 / 网络 | **goroutines + net/http（stdlib）** | — | 并发检查、下载不需要第三方库 |
| D6 | 存储 | **modernc.org/sqlite**（纯 Go） | mattn/go-sqlite3（cgo） | 保持 `CGO_ENABLED=0`，交叉编译零障碍 |
| D7 | XML / plist | **encoding/xml + howett.net/plist** | — | 标准库 + 成熟的 plist 库 |
| D8 | 验签 / 哈希 | **crypto/ed25519 + crypto/sha256 + crypto/sha512（stdlib）** | — | Sparkle EdDSA、Tauri/JSON Ed25519 与 sha256/sha512 直接用标准库，零依赖 |
| D9 | 系统能力 | **os/exec 调系统工具**：codesign / spctl / ditto / hdiutil / open | cgo + Security.framework | 不用 cgo；输出透明可复现 |
| D10 | 替换执行 | **独立 `farrier-helper` 可执行文件** + JSON job | 同二进制隐藏子命令 | 替换运行中的 App 必须外部进程 |
| D11 | 配方 | YAML + JSON Schema，`go:embed` 内置；P1 远程 `farrier-recipes` | — | 离线可用 |
| D12 | 自更新 | P1 用 **MyGo 自带签名自动更新**；P0 手动 | 自举 | 不自造 |
| D13 | 分发 | 三平台各出 arm64 / x86_64 两个单文件包：macOS DMG、Windows NSIS 安装 EXE、Linux AppImage；**不公证**（没付费账号） | — | 每个平台/架构只有一个安装包，命名统一为 `farrier-<version>-<os>-<arch>.<ext>` |
| D14 | 许可证 | **GPL-3.0** | GPL-3.0-only | LICENSE 已在仓库 |
| D15 | 签名身份 | **免费 Apple Development 证书**（复用 MiscKit 同一身份）+ Secrets `FARRIER_SIGNING_CERT_P12` / `FARRIER_SIGNING_CERT_PASSWORD`；缺失时回退 ad-hoc | ad-hoc（Selected 做法） | 固定证书让 DR 是 `anchor apple generic + leaf CN`，App Management 等 TCC 授权跨版本有效；ad-hoc 的 DR 是 cdhash，每发一版都变，更新一次要重新授权 |

## 4. 系统架构

```
┌──────────────────────────────────────────────────────┐
│ MyGo 应用（三端同一个 Go 程序）                           │
│  macOS / Windows / Linux：主窗口 + 通知（macOS 仅 Dock）  │
│  app/：mygo/ui 原生组件（ui.View + signal 绑定）         │
└──────────────┬────────────────────────────────────────┘
               │ 直接 import internal/engine（同进程）
┌──────────────▼────────────────────────────────────────┐
│ internal/engine  共享核心：Check / Upgrade(Progress) / │
│                  Skip / Doctor / RecipeList            │
├───────────────────────────────────────────────────────┤
│ internal/   scanner → source → verifier → installer   │
│             store(SQLite) · version · recipes · config │
└──────┬───────────────────────────────┬────────────────┘
       │                               │ job file
┌──────▼─────────┐           ┌─────────▼──────────┐
│ 更新源          │           │ farrier-helper     │
│ Sparkle appcast │           │ 等退出→替换→回滚→重启│
│ GitHub Releases │           └────────────────────┘
└────────────────┘
┌──────────────────────────────────────────────────────┐
│ farrier（CLI，同一 module 另一个 main）                 │
│  list / check / upgrade / skip / doctor · --json      │
└──────────────────────────────────────────────────────┘
```

## 5. 目录结构

```
Farrier/
├─ go.mod                       # module github.com/gexiaosen/farrier
├─ cmd/
│  ├─ farrier/main.go           # CLI 薄包装（入口经 internal/cli）
│  └─ farrier-helper/main.go    # 替换 helper
├─ internal/
│  ├─ cli/                      # CLI 子命令实现，无图形依赖
│  ├─ model/                    # InstalledApp / UpdateCandidate / SourceKind / Job
│  ├─ scan/                     # scan_darwin.go · scan_linux.go · scan_other.go
│  ├─ version/                  # Sparkle 语义版本比较
│  ├─ source/                   # sparkle.go · github.go · electron.go · recipe.go
│  ├─ verify/                   # verify.go · darwin.go
│  ├─ install/                  # staging · job 文件 · 调 helper
│  ├─ engine/                   # CLI 与 UI 共用核心：check / upgrade 进度 / skip / doctor
│  ├─ sysproxy/                 # 系统代理传输层（macOS scutil --proxy，HTTP/HTTPS/SOCKS）
│  ├─ settings/                 # 持久化偏好（外观模式、系统代理、临时目录、备份策略等）
│  ├─ store/                    # SQLite + migrations
│  ├─ config/                   # 目录约定、设置
│  └─ recipes/                  # go:embed 内置配方
├─ app/                         # MyGo 桌面 UI（main.go 入口 · model.go 状态 · actions.go 动作 · view.go 界面）
├─ recipes/                     # 内置配方（Go 包：YAML + schema.json 一起 go:embed；社区可 PR）
├─ scripts/                     # upload-signing-cert.sh · export-identity-p12.py
├─ docs/
├─ .github/workflows/
├─ LICENSE                      # GPL-3.0
└─ README.md
```

## 6. 关键数据模型

```go
type InstalledApp struct {
	BundleID      string
	Name          string
	Path          string
	ShortVersion  string
	BuildVersion  string
	TeamID        string
	SigningID     string
	SparkleFeed   string // SUFeedURL
	SparklePubKey string // SUPublicEDKey
	MinOS         string
	AppStore      bool   // Contents/_MASReceipt 或 Wrapper/iTunesMetadata.plist
	ManagedBy     string // Setapp / Adobe Creative Cloud / Microsoft AutoUpdate
}

type SourceOverride struct {
	BundleID string
	Kind     SourceKind // sparkle | github | electron | appstore | homebrew
	Value    string     // feed URL、owner/repo，或 cask token / appstore 可为空
	Asset    string     // github / electron 可选 asset 正则
}

type UpdateCandidate struct {
	App          InstalledApp
	Version      string
	DownloadURL  string
	Size         int64
	SHA256       string
	EdSignature  string
	ReleaseNotes string
	Source       SourceKind // Sparkle | GitHub | Electron | Tauri | JSON | AppStore | Homebrew | Recipe
}
```

SQLite `schema v6`（v2 加 `apps.latest_size`；v3 加 `app_store` / `managed_by` 与 `source_overrides`；v4 加 `apps.last_error`；v5 加 `check_success` 成功检查缓存；v6 加 `source_overrides.public_key` 用于 Tauri/JSON 源 Ed25519 验签；`store.migrate` 支持 v0–v5 → v6 并拒绝更新版本）：

```sql
CREATE TABLE apps (
  bundle_id TEXT PRIMARY KEY, path TEXT NOT NULL, name TEXT,
  short_version TEXT, build_version TEXT, team_id TEXT,
  feed_url TEXT, public_key TEXT, source TEXT,
  latest_version TEXT, latest_url TEXT, latest_notes TEXT,
  latest_size INTEGER NOT NULL DEFAULT 0,
  skipped_version TEXT, ignored INTEGER DEFAULT 0,
  last_scanned_at INTEGER, last_checked_at INTEGER,
  app_store INTEGER NOT NULL DEFAULT 0, managed_by TEXT NOT NULL DEFAULT '',
  last_error TEXT NOT NULL DEFAULT ''
);
CREATE TABLE check_success (
  bundle_id TEXT PRIMARY KEY REFERENCES apps(bundle_id) ON DELETE CASCADE,
  checked_at INTEGER NOT NULL DEFAULT 0,
  installed_version TEXT NOT NULL DEFAULT '',
  latest_version TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL DEFAULT '',
  candidate_json TEXT NOT NULL DEFAULT ''
);
CREATE TABLE source_overrides (
  bundle_id TEXT PRIMARY KEY, kind TEXT NOT NULL,
  value TEXT NOT NULL DEFAULT '', asset TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL
);
CREATE TABLE history (
  id INTEGER PRIMARY KEY, bundle_id TEXT, from_version TEXT, to_version TEXT,
  status TEXT, error TEXT, at INTEGER
);
CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT);
```

Helper job 文件（`~/Library/Application Support/Farrier/jobs/<job_id>.job.json`）：

```json
{
  "job_id": "…",
  "bundle_id": "com.example.foo",
  "target_path": "/Applications/Foo.app",
  "staged_path": "…/Caches/Farrier/staging/com.example.foo/2.0/Foo.app",
  "backup_path": "…/Application Support/Farrier/backups/com.example.foo/1.9/Foo.app",
  "wait_pid": 1234,
  "wait_timeout_seconds": 30,
  "relaunch": true,
  "result_path": "…/Application Support/Farrier/jobs/<job_id>.result.json"
}
```

Helper 结果（原子写入 `result_path`）：

```json
{
  "job_id": "…",
  "status": "ok | timeout | rolled_back | failed",
  "error": "…", "warning": "…",
  "rolled_back": false, "relaunched": true,
  "backup_path": "…", "at": 1798267366
}
```

## 7. 核心流程

**检查（check）**
1. `scan`：发现 App → 读 plist / 签名信息 → 入库
2. 匹配源（只取最高优先源）：`source_overrides` 手动覆盖 → 带 Mac App Store 收据 → `SUFeedURL` Sparkle appcast（自家 App 即 GitHub Releases 托管的 appcast，走这条；若 releaseNotesLink 指向 GitHub Release 标签页，再抓取 Release 正文替换链接）→ 内置配方（`github` 走 `/releases/latest`，`electron` 读 `latest-mac.yml`，`tauri` 读 Tauri updater JSON，`json` 读通用 JSON Feed 并支持 `version_path` / `url_path` / `sha256_path` / `sha512_path` / `size_path` / `notes_path` / `signature_path` 自定义字段路径，缺省用顶层 `version/url/sha256/sha512/size/notes/signature`）→ bundle 内 `app-update.yml` 自动发现（generic/s3/github）→ Homebrew Cask 目录（仅当还有未覆盖、未托管 App 时拉取 `formulae.brew.sh/api/cask.json`，按 `.app` artifact 名匹配（多个同名 cask 时按已装版本精确匹配、唯一稳定通道、token 同名消歧），`url + sha256` 进校验链）。Setapp / Adobe Creative Cloud / Microsoft AutoUpdate 标记为「外部管理」，不直接替换也不参与批量更新；都没有 → 无源/未覆盖（不报错、不猜）
3. 各源并发（≤8）拉取 → 选最高兼容版本 → 与已装版本比较；App Store 只查询版本并给出 store URL，检查错误会持久化到 `apps.last_error`，下一次成功检查或清空最新版本时清除
4. 每次成功检查写入 `check_success`（含完整 candidate JSON：下载地址、sha256/sha512、EdDSA/Ed25519 签名与公钥、说明等）；10 分钟内同一已装版本（`short|build`）再次检查直接复用成功结果，不发起网络请求且不刷新时间戳；安装版本变化、清空最新版本、修改/删除覆盖源或重新扫描移除 App 时缓存失效；失败记录不覆盖上次成功记录，错误不缓存
4. 写回 `apps.latest_*` / `last_error`，输出候选列表

**升级（upgrade）**
1. 发起 upgrade（CLI / UI）；App Store 应用不下载，返回 `ErrHandoff` 并打开/提示商店 URL；外部管理应用被拒绝并提示管理方
2. 下载到 `~/Library/Caches/Farrier/downloads/<bundle_id>/<version>/`（重试 3 次，仅 HTTPS；下载中写 `.part` 与 `.meta` 记录 URL/ETag/Last-Modified/总长，暂停时保留，继续时带 `Range` + `If-Range` 续传并校验 206 `Content-Range`，源站不支持或文件变化则自动重下；取消时删除 `.part` 与缓存目录）
3. 过校验链（第 8 节），任何一步失败 → 终止并报人话
4. 写 job 文件 → 启动 `farrier-helper`（detached，独立会话，日志追加 `~/Library/Logs/Farrier/helper.log`）→ 轮询 result 文件
5. helper：校验 job →（上次被 kill 留下的状态：目标缺失且备份还在 → 先把备份挪回）→ 等目标主进程退出（按 `CFBundleExecutable` 精确匹配，嵌套 helper 不算；超时放弃且不动文件）→ 清掉该 App 的旧备份（只留 1 份）→ `rename(target → backup)` → `rename(staged → target)` → 失败回滚 → `open -a` 重启（失败仅记 warning）→ 写结果 JSON
6. farrier：写 history；成功则刷新该 App 的扫描列、清 `latest_*`；helper 给出明确结果（成功/失败/回滚）后清理 downloads 与 staging；成功时默认删除旧版本备份（`keep_backups` 开启或 CLI `--keep-backup` 则保留最近一份，失败/回滚保留备份供恢复）
7. 暂停 / 取消（UI 与 engine）：单 App 下载中可暂停（`ErrPaused` 保留部分文件，stage=`paused`）、继续（重试同一目标续传）或取消（清理该 App 该版本的 downloads/staging，stage=`canceled`）；批量队列可暂停全部（当前项暂停后停住队列）、继续全部或取消全部（取消当前项并清空剩余队列）；校验与安装阶段不可暂停，取消只在校验/下载阶段生效。UI 失败信息统一经 `friendlyError` 映射为简短中文原因，原始错误仍保留在 history/CLI 诊断中

状态机：

```
Idle → Checking → UpdateAvailable → Downloading → Verifying → Ready
  → QuittingApp → Replacing → Relaunching → Done
                        ↘ Failed（自动回滚）
```

**Farrier 自更新（self-update）**
1. `Engine.CheckSelf` 直接请求 GitHub `gexiaosen/Farrier` 的 `releases/latest`（带 ETag 缓存），用 tag 版本与 `mygo.App.Version()` 比较，并按当前 OS/架构精确匹配 6 个规范包名之一（`farrier-<version>-macos-arm64.dmg` / `...-macos-x86_64.dmg` / `-windows-arm64.exe` / `-windows-x86_64.exe` / `-linux-arm64.AppImage` / `-linux-x86_64.AppImage`）。
2. `Engine.UpgradeSelf` 以当前运行的 Farrier 为 `InstalledApp`（macOS `.app`、Windows NSIS、Linux AppImage），把 GitHub asset 的 `sha256` digest 带入现有 `update.Prepare` 与校验链；安装沿用 `farrier-helper`，`WaitPID` 固定为当前进程 PID。
3. helper 启动后通过 `UpgradeOptions.OnHelperStarted` 通知 UI 退出 Farrier；helper 等到退出后替换并重新打开，失败回滚。`Engine.Scan` / `Apps` / `Check` 排除 `app.farrier.desktop`，自更新记录不写入受管应用列表和历史；关于卡显示检查状态、发现版本、进度与暂停/继续/取消。

## 8. 安全模型

- **信任根是已装 App 自己**：`CFBundleIdentifier` + 现有代码签名的 team id + App 自带 `SUPublicEDKey`（在 Info.plist 里）。
- 候选包先过**硬门槛**（缺一不可）：
  1. bundle id == 已装 App
  2. 版本严格大于已装（防降级）
  3. `LSMinimumSystemVersion` ≤ 当前系统
  4. 全架构代码签名有效（`codesign --verify --deep --strict`）
  5. 源侧完整性：Sparkle 源用已装 App 的 `SUPublicEDKey` 验 `edSignature`（Sparkle 源缺失即失败）；Tauri / 通用 JSON 源在配方或手动覆盖配置了 `public_key` 时对归档字节验 Ed25519 `signature`（配了公钥就必验：缺签名或不匹配即失败；未配公钥则 `source_signature` 记 skip，由 HTTPS 与 Apple 代码签名延续兜底）；sha256 与 sha512（GitHub / Homebrew / Electron `latest-mac.yml` / JSON）有则必验，sha512 接受 hex 或 base64，失配属硬失败。走 Homebrew 更新但带 `SUPublicEDKey` 的 App（OrbStack、WeChat 等）不被误判为缺少 EdDSA，由 cask sha256 认证来源
- 再按**已装 App 自己的签名形态**决定身份连续性：

| 已装 App 的情况 | 候选包额外要求 |
|---|---|
| 有 team id（Developer ID / Apple Development） | 候选 team id 必须相同 |
| 有 team id 且公证过（`spctl` → Notarized Developer ID） | 候选也必须公证 |
| ad-hoc（无 team id，如 Downie / Selected） | 没有签名延续可验 → 默认必须过源侧签名（EdDSA、Ed25519 或 digest），否则拒绝自动安装；该 identity 拒绝是唯一可被用户显式确认放行的检查（UI 弹窗「仍然继续安装」/ CLI `--allow-unverified-identity`），放行后 identity 记为 warn，其余硬门槛仍须通过 |

  > 免费分发的 App（比如 MiscKit：Apple Development 证书、未公证）落在第二档：只校验同 team id，不要求公证。
- **下载**：仅 HTTPS；重定向后 scheme 仍须为 https；最大大小限制。
- **不信任更新源给的路径**：target 只能是扫描得到的已装 App 路径，绝不能由 feed 指定。
- **权限**：不常驻 root；替换时依赖 macOS TCC 的 App Management；helper 继承 App 权限。
- **隐私**：只对更新源发请求；不上传任何本机清单；无遥测。

## 9. 目录约定

| 用途 | macOS | Linux | Windows |
|---|---|---|---|
| 数据（db、`settings.json`、backups、jobs） | `~/Library/Application Support/Farrier/` | `~/.local/share/farrier/` | `%APPDATA%\Farrier\` |
| 缓存（downloads、staging；可在设置页改到自定义绝对目录） | `~/Library/Caches/Farrier/` | `~/.cache/farrier/` | `%LOCALAPPDATA%\Farrier\` |
| 日志 | `~/Library/Logs/Farrier/` | `$XDG_STATE_HOME/farrier/` | `%LOCALAPPDATA%\Farrier\logs\` |

## 10. 编译与分发

- 构建：`CGO_ENABLED=0 go build ./cmd/farrier` → 单文件，秒级；版本通过 `-X github.com/gexiaosen/farrier/internal/cli.version=...` 注入
- 交叉编译：`GOOS=darwin|windows|linux GOARCH=arm64|amd64 go build`
- 打包：`scripts/build-helper.sh` 把 `farrier-helper` 按架构放到 `app/resources/darwin-arm64|darwin-amd64/bin/`，同时交叉编译 Linux/Windows arm64/amd64 静态 helper 到 `app/resources/<os>-<arch>/bin/` → `cd app && go tool mygo build -platform <targets>` 产出各平台产物；macOS 出 `farrier-<version>-arm64.dmg` / `-amd64.dmg`（发布时重命名为 `-macos-arm64.dmg` / `-macos-x86_64.dmg`），Windows 出 NSIS 安装器（重命名为 `-windows-arm64.exe` / `-windows-x86_64.exe`），Linux 通过 `linux.formats: ["appimage"]` 出 `farrier-<version>-linux-<arch>.AppImage`（`amd64` 文件名即 `x86_64`）
- CI：`ci.yml`（gofmt / go mod tidy / go vet / `mygo vet` / `go test ./...` / 三端六架构交叉编译 / macOS arm64+amd64 打包冒烟并校验 `LSMinimumSystemVersion`）；`release.yml` 在 push `v*.*.*` 时校验 tag == `app/mygo.json` version → 并行构建 macOS（导入证书、`mygo build -sign`、核对每包单架构/版本/最低系统版本/`codesign`/DR）、Windows（arm64/amd64 PE 架构与 subsystem 10.0 校验、NSIS 安装器）、Linux（arm64/amd64 AppImage 架构校验、amd64 Xvfb 冒烟）→ 只上传 6 个单文件安装包到 draft Release
- 发布说明：`docs/releases/v<version>.md`（当前版本 `v0.0.2.md`，含「未公证，首次打开需右键 → 打开」）；Release 发布前人工检查 draft
- 版本：SemVer；0.x 阶段每 minor 约两周
- 仓库 `farrier`，LICENSE = GPL-3.0，源文件头 `SPDX-License-Identifier: GPL-3.0-or-later`

**签名（免费路线，无付费开发者账号）**

- 复用 MiscKit 的 **Apple Development** 身份（`Apple Development: gexiaosen@outlook.com (AK52JP2G5T)`），已写入本仓 Secrets：`FARRIER_SIGNING_CERT_P12`、`FARRIER_SIGNING_CERT_PASSWORD`
- CI：base64 解码 → 建临时 keychain → `security import` → `codesign` → 删 keychain；**校验 DR 含 `anchor apple generic`**（证书签名，不是 cdhash），否则直接失败
- 不公证（没有 Developer ID，`notarytool` 用不了）→ Release 注明「未公证，首次打开需右键 → 打开」
- 不用 ad-hoc 的原因：ad-hoc 的 DR 就是 cdhash，每版都变 → Farrier 要改别的 App，App Management 授权每版失效；固定证书身份跨版本有效
- Secret 缺失时 CI 回退 ad-hoc 并发 warning；证书一年到期，重跑 `scripts/upload-signing-cert.sh` 重传

## 11. 风险说明

- **MyGo 很新**：1.0 beta 2026-12-04 才发（0.x 仅几个月历史），API 可能变。对策：UI 做薄、只调 `internal/`；MyGo 不给力时可整体换 Wails（Go + WebView，成熟）或 macOS 退回 SwiftUI，core / CLI / helper 一行不用改。
- **MyGo 要求 Go 1.27+**（本机 1.27.5 ✓）。
- **签名证书一年到期**：到期前重跑 `scripts/upload-signing-cert.sh` 重传；换身份那一次 TCC 授权会再问一轮。
- **纯 Go SQLite** 性能略逊 CGO 版：本场景（几百个 App）无感。

## 12. 非目标（明确不做）

- 不做应用商店 / 卸载器（P0）
- App Store 应用只检查和交回商店更新，不下载、不覆盖 MAS 副本；不处理 MSIX 商店应用
- P0 不支持 `.pkg` 安装包
- 不做服务端、账号、遥测、云同步
- 不做依赖解析，不替代 brew / winget
## 更新日志归一化

各更新源给到的 `release notes` 形态不同：GitHub Release body 多为 Markdown，Sparkle `<description>` 可能是带内联样式的 HTML 片段（甚至整份含 `<meta>/<style>` 的 HTML 文档），也有纯文本或只有 `releaseNotesLink` URL。`internal/changelog.Prepare` 负责分类：Markdown 原样交给 `markdown.View`（保留软换行，文档内 HTML 块由 `markdown.Options.HTML` 回调就地转 Markdown）；HTML 片段/整份文档用 `x/net/html` 解析后转换成 Markdown（跳过 script/style/meta，保留标题、列表、表格、代码块、details，过滤 javascript:/data: 链接）；纯文本用 `ui.Text` 保留换行；仅 URL 显示为链接卡并用系统浏览器打开。`farrier info` 文本输出同样把 HTML 日志转成 Markdown，JSON 仍保留原始 `latest_notes`。
