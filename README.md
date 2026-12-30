# Farrier

Farrier（蹄铁匠）是一个开源的跨平台本机软件更新器：扫描本机已安装的 App，从多个更新渠道检查新版本，校验签名后完成下载与替换；App Store 应用交回 App Store 更新。

当前版本：**0.0.3** · [Releases](https://github.com/gexiaosen/Farrier/releases) · [更新说明](docs/releases/v0.0.3.md)

## 功能

- **多渠道检查更新**：支持 Mac App Store、Sparkle、GitHub Releases、Electron（`latest-mac.yml` / `app-update.yml`）、Homebrew Cask 与内置更新源；手动可覆盖单个 App 的更新源，外部管理的应用只读展示。
- **校验与安全替换**：检查 Bundle ID、版本、最低系统版本与代码签名；无法确认发布者身份的更新默认拒绝，确认后才继续。由独立 helper 等待应用退出后原子替换，失败自动回滚。
- **Farrier 自更新**：设置 → 关于可直接检查并更新 Farrier 自己，复用下载校验与替换链路，退出后自动重新打开；Release 仍保持 6 个单文件安装包。
- **三端支持**：macOS 完整更新链；Windows 支持便携 EXE、MSI、NSIS 更新与 winget 兜底检查；Linux 支持 AppImage 自更新，并可检测 dpkg、rpm、Flatpak、Snap 管理状态。
- **桌面界面**：明暗主题、搜索与排序、多任务下载与断点续传、排队安装（支持暂停、继续、取消）、更新记录、更新说明渲染、设置与诊断。
- **CLI**：`list`、`check`、`verify`、`upgrade`、`skip`、`source`、`info`、`doctor`，全部支持 `--json`。

## 系统要求

| 平台 | 最低支持版本 | 架构 | 运行依赖 |
| --- | --- | --- | --- |
| macOS | macOS 15.0+ | arm64 / x86_64（分别提供安装包） | 无 |
| Windows | Windows 10 1809（OS build 17763）+ | arm64 + x86_64 | 无（winget 兜底需系统带 App Installer / winget） |
| Linux | Ubuntu 24.04 LTS / Debian 13 / Fedora 40+ | arm64 + x86_64 | GTK 4.14+（不需要 WebKitGTK） |

## 安装

### macOS

从 [Releases](https://github.com/gexiaosen/Farrier/releases) 下载对应架构的安装包：Apple Silicon 用 `farrier-<version>-macos-arm64.dmg`，Intel 用 `farrier-<version>-macos-x86_64.dmg`，打开后把 Farrier 拖进「应用程序」。

> 安装包使用免费的 Apple Development 证书签名，**未公证**；首次打开请在「应用程序」里右键 Farrier → 打开。
> 替换其他 App 需要「App 管理」权限（系统设置 → 隐私与安全性 → App 管理），应用内会引导。

### Windows

- 安装版：ARM64 用 `farrier-<version>-windows-arm64.exe`，x86_64 用 `farrier-<version>-windows-x86_64.exe`，默认安装到 `%LOCALAPPDATA%\Programs\Farrier`。
- 命令行用法与 macOS 一致（如 `Farrier.exe doctor`）；`winget` 仅作为检查兜底，不自动安装。

### Linux

- 单文件 AppImage：`farrier-<version>-linux-arm64.AppImage` 或 `farrier-<version>-linux-x86_64.AppImage`，`chmod +x` 后直接运行；依赖 GTK 4.14+。

## CLI 快速使用

命令行入口就是应用可执行文件（macOS 为 `/Applications/Farrier.app/Contents/MacOS/Farrier`，Windows / Linux 同理）。

```sh
farrier list                  # 列出本机 App
farrier check                 # 检查可更新项
farrier verify <app>          # 下载、解包并校验，不安装
farrier upgrade <app>         # 更新单个 App
farrier upgrade --all         # 更新全部
farrier skip <app>            # 跳过当前待装版本
farrier source <app> --cask <token>   # 手动指定更新源
farrier info <app>            # 查看 App 信息与历史
farrier doctor                # 检查 helper、权限、目录与数据源
```

## 开发

需要 Go 1.27+。常用命令：

```sh
go build ./...
go test ./...
go vet ./...
cd app && go tool mygo vet .
```

- 架构与目录结构见 [docs/architecture.md](docs/architecture.md)。
- UI 设计契约见 [app/DESIGN.md](app/DESIGN.md)。
- 发版由 `v*.*.*` tag 触发 `.github/workflows/release.yml`，CI 在 macOS、Windows、Linux 构建产物并上传到 draft GitHub Release 供检查后发布；发布说明在 `docs/releases/`。

## 文档

- [架构选型](docs/architecture.md)
- [开发计划](docs/roadmap.md)
- [UI 设计契约](app/DESIGN.md)
- [发布说明](docs/releases/)

## 许可证

[GPL-3.0](LICENSE)