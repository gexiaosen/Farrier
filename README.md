# Farrier

Farrier（蹄铁匠）是一个开源的跨平台本机软件更新器：扫描本机已安装的 App，从多个更新渠道检查新版本，校验签名后完成下载与替换；App Store 应用交回 App Store 更新。

当前版本：**0.0.1** · [Releases](https://github.com/gexiaosen/Farrier/releases) · [更新说明](docs/releases/v0.0.1.md)

## 功能

- **多渠道检查更新**：支持 Mac App Store、Sparkle、GitHub Releases、Electron（`latest-mac.yml` / `app-update.yml`）、Homebrew Cask 与内置更新源；手动可覆盖单个 App 的更新源，外部管理的应用只读展示。
- **校验与安全替换**：检查 Bundle ID、版本、最低系统版本与代码签名；无法确认发布者身份的更新默认拒绝，确认后才继续。由独立 helper 等待应用退出后原子替换，失败自动回滚。
- **三端支持**：macOS 完整更新链；Windows 支持便携 EXE、MSI、NSIS 更新与 winget 兜底检查；Linux 支持 AppImage 自更新，并提供 deb、rpm 与通用压缩包。
- **桌面界面**：明暗主题、搜索与排序、下载与安装进度（支持暂停、继续、取消）、更新记录、更新说明渲染、设置与诊断。
- **CLI**：`list`、`check`、`verify`、`upgrade`、`skip`、`source`、`info`、`doctor`，全部支持 `--json`。

## 系统要求

| 平台 | 最低支持版本 | 架构 | 运行依赖 |
| --- | --- | --- | --- |
| macOS | macOS 15.0+ | arm64 + x86_64（universal） | 无 |
| Windows | Windows 10 1809（OS build 17763）+ | arm64 + x86_64 | 无（winget 兜底需系统带 App Installer / winget） |
| Linux | Ubuntu 24.04 LTS / Debian 13 / Fedora 40+ | arm64 + x86_64 | GTK 4.14+（不需要 WebKitGTK） |

## 安装

### macOS

从 [Releases](https://github.com/gexiaosen/Farrier/releases) 下载 `farrier-<version>.dmg`（universal，同时支持 Apple Silicon 与 Intel），打开后把 Farrier 拖进「应用程序」。也可以按架构下载 `farrier-<version>-arm64.dmg` 或 `farrier-<version>-amd64.dmg`。

> 安装包使用免费的 Apple Development 证书签名，**未公证**；首次打开请在「应用程序」里右键 Farrier → 打开。
> 替换其他 App 需要「App 管理」权限（系统设置 → 隐私与安全性 → App 管理），应用内会引导。

也可以用 Homebrew 安装（第三方 tap 需要显式信任）：

```sh
brew tap gexiaosen/tap
brew trust gexiaosen/tap
brew install --cask gexiaosen/tap/farrier
```

命令行版下载 `farrier-<version>-macos-universal.tar.gz`（或按架构选择 `farrier-<version>-macos-arm64.tar.gz` / `farrier-<version>-macos-amd64.tar.gz`），解压后把 `farrier` 与 `farrier-helper` 放在同一目录（或加入 `PATH`）：

```sh
./farrier doctor
./farrier check
./farrier upgrade --all
./farrier upgrade <app> --allow-unverified-identity   # 确认信任 ad-hoc 更新来源时才使用
```

下载文件可用 `SHA256SUMS` 校验。

### Windows

- 安装版：运行 `farrier-setup-<version>-arm64.exe` 或 `farrier-setup-<version>-amd64.exe`（x86_64），默认安装到 `%LOCALAPPDATA%\Programs\Farrier`。
- 便携版：解压 `farrier-<version>-windows-<arch>-portable.zip` 后运行 `Farrier.exe`。
- 命令行用法与 macOS 一致（如 `Farrier.exe doctor`）；`winget` 仅作为检查兜底，不自动安装。

### Linux

- Debian / Ubuntu：安装 `farrier_<version>_<arch>.deb`（依赖 `libgtk-4-1 >= 4.14`）。
- Fedora / RHEL 系：安装 `farrier-<version>-1.<arch>.rpm`。
- 通用压缩包：下载 `farrier-<version>-linux-<arch>.tar.gz`，与 `install.sh` 放在同一目录后执行 `sh install.sh farrier-<version>-linux-<arch>.tar.gz`（安装到 `~/.local/farrier.app`，无需 root）。

## CLI 快速使用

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