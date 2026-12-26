# Farrier

**Keep every app well-shod.**

Farrier（蹄铁匠）是一个开源的、跨平台的本机软件更新器：扫描本机已安装的 App，向软件自带的更新源（Sparkle appcast / GitHub Releases）询问有没有新版，严格校验签名后替你完成下载与替换。

> 状态：P0 开发中，macOS 首发（M0–M6 已落地，下一步 M7 打包发布）

## 设计要点

- **用软件自己的更新源**：有 `SUFeedURL` 的 App 直接读它的 Sparkle appcast；没有的用配方（`recipes/*.yaml`）映射到 GitHub Releases
- **分级校验**：bundle id 相同、版本更新、minOS 兼容、`codesign --verify --deep --strict` 全架构有效；源侧签名（Sparkle EdDSA / GitHub digest）有则必验；身份连续性按已装 App 的签名形态决定（team id / 公证 / ad-hoc 需 EdDSA 或 digest）
- **安全替换**：独立 `farrier-helper` 等目标 App 退出后原子替换，失败回滚，成功后重启
- **CLI 一等公民**：`farrier list` / `check` / `verify` / `upgrade`（含 `--all`） / `skip` / `info` / `doctor`，全部支持 `--json`
- **三端 UI**：MyGo（`github.com/egoist/mygo`），纯 Go、无 cgo

## 仓库结构

```
cmd/farrier/          CLI 入口
cmd/farrier-helper/   替换助手（等目标退出 → 备份 → 替换 → 重启 / 回滚）
internal/model/       共享数据模型：InstalledApp、UpdateCandidate
internal/version/     版本比较（对齐 Sparkle SUStandardVersionComparator）
internal/scan/        本机 App 扫描（macOS：/Applications、~/Applications、Info.plist、codesign）
internal/store/       SQLite（modernc.org/sqlite）持久化
internal/config/      数据 / 缓存 / 日志目录
internal/host/        宿主信息（macOS 版本）
internal/source/      Sparkle appcast 解析、选版与 EdDSA 签名
internal/check/       并发检查调度（farrier check）
internal/download/    下载器（仅 HTTPS、重试、流式 sha256）
internal/unpack/      解包（dmg 挂载拷出 / zip）
internal/verify/      EdDSA 验签 + 分级校验链（Bundle）
internal/update/      Prepare 管道：下载 → 解包 → 校验 → staging
internal/install/     替换：job 文件、启动 helper、换包 / 回滚 / 崩溃自愈
internal/engine/      CLI 与 UI 共用的核心：Check / Upgrade（带进度回调）/ Skip / Doctor
app/                  MyGo 桌面 UI（原生 ui 组件：主窗口 + 权限引导 + 托盘）
docs/                 架构选型（architecture.md）与开发计划（roadmap.md）
recipes/              内置更新配方（YAML + schema.json，go:embed，Go 包）
scripts/              签名证书等维护脚本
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
go run ./cmd/farrier info iina     # 查看一个 App 的全部已知信息与历史
go run ./cmd/farrier doctor        # 自检：helper / 权限 / 目录 / 数据源

# upgrade 需要 helper 与 farrier 在同一目录（或设置 FARRIER_HELPER）
go build -o /tmp/farrier-bin/ ./cmd/farrier ./cmd/farrier-helper
/tmp/farrier-bin/farrier upgrade iina --relaunch=false

go test ./app                  # UI 无窗口测试（ui.NewTester，不弹窗）
cd app && go tool mygo build   # 构建 Farrier.app（MyGo）
cd app && go tool mygo vet .   # MyGo 专用静态检查
```

数据默认放在：

- macOS：`~/Library/Application Support/Farrier/`、`~/Library/Caches/Farrier/`、`~/Library/Logs/Farrier/`
- 设置 `FARRIER_HOME` 可整体重定向（测试 / 便携用）

## 文档

- 架构选型：[docs/architecture.md](docs/architecture.md)
- 开发计划：[docs/roadmap.md](docs/roadmap.md)

## 许可证

[GPL-3.0](LICENSE)