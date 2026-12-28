# 本机覆盖率实测（多渠道检查 · 2026-12-28）

> 数据：`farrier list --json`、`farrier check --json`（使用临时 `FARRIER_HOME` 副本，不改动实时数据库）。
> 范围：本机 `/Applications` 下扫描到的全部 App（92 个）。

## 总览

| 指标 | 数值 |
|---|---:|
| 扫描到的 App | 92 |
| 识别到更新源的 App | 73（79.3%） |
| ├ Sparkle（Info.plist 带 `SUFeedURL`） | 17 |
| ├ App Store（`_MASReceipt` / `iTunesMetadata.plist`） | 21 |
| ├ Homebrew Cask（按 cask `.app` 产物匹配） | 15 |
| ├ 内置配方（GitHub Releases） | 15 |
| ├ 内置配方（Electron `latest-mac.yml`） | 3 |
| ├ 内置配方（Tauri updater JSON） | 2 |
| 有更新 | 20 |
| 已跳过 | 0 |
| 已是最新 | 50 |
| 检查失败 | 3 |
| 没有更新源（未覆盖） | 19 |

## 渠道说明

- **优先级**：手动覆盖（`farrier source`）> App Store > Sparkle > 内置配方 > Electron `app-update.yml` 自动发现 > Homebrew Cask。
- **内置配方**：支持 GitHub Releases（`github`）、Electron `latest-mac.yml`（`electron`）、Tauri updater JSON（`tauri`）与通用 JSON Feed（`json`，字段路径可配置）；Electron 的 `sha512` 会进入校验链，Tauri/JSON 在配置了 `public_key` 时做 Ed25519 验签（Godwit、Evergarden 尚未配置公钥，仍由 HTTPS 传输 + 暂存 App 的 Apple 代码签名与团队 ID 连续性把关，已实测 `farrier verify` 全项通过）。
- **Homebrew Cask**：读取 `https://formulae.brew.sh/api/cask.json`（12 小时本地缓存 + ETag）；同名 `.app` 有多个 cask 时按「已装版本精确匹配 → 唯一无 `@` 稳定通道 → token 与 .app 同名」消歧（Parallels Desktop、Xmind、Quiet、wpsoffice）。
- **App Store**：通过 iTunes Lookup（`cn` 优先，回退 `us`）按 bundle id 查询；universal purchase 的 Mac 版本再从 `?platform=mac` 商店页读取，更新按钮直接打开 Mac App Store。

## 检查失败（3）

| App | 来源 | 原因 |
|---|---|---|
| Rosetta | App Store | App Store 没有找到 com.drakejordan.Rosetta |
| WhatCable | App Store | App Store 没有找到 uk.whatcable.whatcable |
| 米多 | App Store | App Store 没有找到 com.midowealth.mido |

三个 App 都带 Mac App Store 收据，但 iTunes Lookup 在 `cn` / `us` 均返回 0；不是网络或解析错误。

## 命中更新源的 App（73）

| App | 来源 | 状态 | 版本 → 最新 |
|---|---|---|---|
| APTV | App Store | 已最新 | 1.5.15 → 1.5.15 |
| BuhoLaunchpad | Sparkle | 已最新 | 2.4.0 → 2.4.0 |
| ChatLab | 配方 · GitHub | 已最新 | 0.38.0 → 0.38.0 |
| Cicada | 配方 · GitHub | 已最新 | 1.11.0 → 1.11.0 |
| Clash Verge | 配方 · GitHub | 已最新 | 2.6.0 → 2.6.0 |
| ClashMac | 配方 · GitHub | 有更新 | 27.1.8 → 27.1.9 |
| Compositor | Sparkle | 已最新 | 2.2.1 → 2.2.1 |
| DaisyDisk | Sparkle | 已最新 | 4.34.5 → 4.34.5 |
| DingTalk | App Store | 已最新 | 9.0.15 → 9.0.15 |
| Downie 4 | Sparkle | 有更新 | 4.12.8 → 4.13.9 |
| Evergarden | 配方 · Tauri | 有更新 | 1.3.51 → 1.5.2 |
| Farrier | 配方 · GitHub | 已最新 | 0.1.0 → 0.1.0 |
| FastZip | App Store | 已最新 | 3.0.8 → 3.0.8 |
| Filee | 配方 · GitHub | 已最新 | 2.8.0 → 2.8.0 |
| FlClash | 配方 · GitHub | 已最新 | 0.9.7 → 0.9.7 |
| Flo State | Sparkle | 已最新 | 0.1.21 → 0.1.21 |
| Fullfold | 配方 · GitHub | 有更新 | 0.1.4 → 0.1.9 |
| Gemini | Homebrew Cask | 已最新 | 1.159.5.1849 → 1.159.5.1849 |
| Godwit | 配方 · Tauri | 有更新 | 1.46.0 → 1.49.0 |
| HealthTick | 配方 · GitHub | 有更新 | 1.6.16 → 1.6.32 |
| IINA | Sparkle | 已最新 | 1.5.2 → 1.5.2 |
| iMenuX | App Store | 已最新 | 2.7 → 2.7 |
| IT之家 | App Store | 已最新 | 9.31 → 9.31 |
| Kiri | Homebrew Cask | 已最新 | 0.3.4 → 0.3.4 |
| Ladybird | Sparkle | 有更新 | 2026.52.0 → 2026.52.1 |
| Mac Mouse Fix | Sparkle | 已最新 | 3.1.0 → 3.1.0 |
| Microsoft Edge | Homebrew Cask | 已最新 | 159.0.4402.72 → 159.0.4402.72 |
| Microsoft To Do | App Store | 已最新 | 2.185 → 2.185 |
| MiscKit | Sparkle | 已最新 | 1.4.0 → 1.4.0 |
| Navicat Premium | App Store | 有更新 | 17.3.11 → 18.0.7 |
| NeteaseMusic | App Store | 已最新 | 3.1.15 → 3.1.15 |
| OrbStack | Homebrew Cask | 有更新 | 2.3.1 → 2.3.2 |
| Parallels Desktop | Homebrew Cask | 已最新 | 27.1.0 → 27.1.0 |
| PasteMemo | 配方 · GitHub | 有更新 | 1.20.2 → 1.21.0 |
| Pixea | App Store | 有更新 | 8.1 → 8.4.1 |
| PlayCover | Sparkle | 已最新 | 3.1.0 → 4.0.0 |
| Pulse | 配方 · GitHub | 已最新 | 0.1.31 → 0.1.31 |
| Qianwen | Homebrew Cask | 已最新 | 5.5.0.351 → 2.3.1 |
| Qoder CN | 配方 · Electron | 已最新 | 0.6.12 → 0.6.12 |
| QQ | App Store | 已最新 | 7.0.6 → 7.0.6 |
| Quiet | Homebrew Cask | 已最新 | 0.2.17 → 0.2.17 |
| Readest | 配方 · GitHub | 已最新 | 0.12.26 → 0.12.26 |
| Rosetta | App Store | 失败 | 1.0 → — |
| S2Arm | Sparkle | 已最新 | 0.8.6 → 0.8.6 |
| Selected | Sparkle | 已最新 | 2.1.2 → 2.1.2 |
| SenPlayer | App Store | 已最新 | 6.4.3 → 6.3.5 |
| Silica | Sparkle | 已最新 | 0.12.0 → 0.12.0 |
| SpektraLab | 配方 · GitHub | 有更新 | 2.4.2 → spektralab-v2.5.0 |
| Steam | Homebrew Cask | 已最新 | 6.1 → 6.1 |
| TablePro | Sparkle | 有更新 | 0.92.1 → 0.93.0 |
| TaskTick | 配方 · GitHub | 有更新 | 1.18.0 → 1.26.1 |
| TeleAgent | 配方 · Electron | 已最新 | 3.2.0 → 2.3.1 |
| Telegram | Sparkle | 已最新 | 13.5.0 → 13.5.0 |
| TencentMeeting | App Store | 已最新 | 3.50.0 → 3.50.0 |
| Tingo | 配方 · GitHub | 已最新 | 0.8.1 → 0.8.1 |
| Triwarden | Sparkle | 有更新 | 0.16.0 → 0.17.0 |
| UPDF | Homebrew Cask | 有更新 | 2.5.3 → 3.1.1 |
| uTools | 配方 · Electron | 已最新 | 8.0.0 → 7.8.0 |
| Vorssaint | Homebrew Cask | 已最新 | 3.4.7 → 3.4.7 |
| WeChat | Homebrew Cask | 有更新 | 4.2.2 → 4.2.2.13 |
| WhatCable | App Store | 失败 | 1.4.0 → — |
| Windows App | App Store | 已最新 | 11.4.6 → 11.4.6 |
| WorkBuddy | Homebrew Cask | 有更新 | 5.13.2 → 5.13.2.46730741 |
| wpsoffice | Homebrew Cask | 有更新 | 12.1.29182 → 12.1.30313 |
| XApp | App Store | 已最新 | 1.2.0 → 1.2.0 |
| Xmind | Homebrew Cask | 有更新 | 26.01.07145 → 27.01.05089 |
| 乔木 Kindle 助手 | Sparkle | 已最新 | 1.17.3 → 1.17.3 |
| 优酷 | App Store | 已最新 | 9.5.4 → 9.5.4 |
| 塔台 | App Store | 已最新 | 1.0.34 → 1.0.33 |
| 极空间 | Homebrew Cask | 已最新 | 2.47.2026112701 → 2.47.2026112701 |
| 米多 | App Store | 已最新 | 2.3.0 → 2.3.0 |
| 米多 | App Store | 失败 | 1.7.0 → — |
| 网易爆米花 | App Store | 已最新 | 2.10.5 → 2.10.5 |

## 没有更新源的 App（19）

| App | 可能原因 / 后续方向 |
|---|---|
| AutoMounter | 官网直接提供 DMG，无版本 JSON/appcast；可考虑页面抓取或等待官方 feed |
| Crazy | 私有仓库无公开 Release；仅本机自用 |
| Dataset Viewer | 闭源 / 未找到公开更新 feed |
| DoubaoWork | 大厂闭源客户端，未找到公开更新 feed |
| HexHub | 闭源商业客户端，未找到公开更新 feed |
| Lark | 版本号为 Chromium 内核号，与 Homebrew `feishu` cask 的版本体系不一致，暂不自动匹配 |
| macOS Assistant | 未找到公开更新 feed |
| Mac小助手 | 未找到公开更新 feed |
| OmniGet | 仓库最新 Release 已改名 LibreGet，需确认是否为同一产品后再接入 |
| OneDrive | Homebrew cask 仅为 `.pkg`，当前解包/安装链不支持 pkg |
| Parallels Desktop Activation Tool SIP ON | 工具/激活类 App，不适合接入自动更新 |
| PouchDesk | 公开仓库存在但 `/releases/latest` 404，无公开 Release 资产 |
| UURemote | Homebrew cask 仅为 `.pkg`，当前解包/安装链不支持 pkg |
| VMware Fusion | 闭源商业客户端，无 cask / 公开 feed |
| wechatminitool | 闭源，Electron 无 `app-update.yml` |
| 天翼云会议HD | 闭源企业客户端，无公开 feed |
| 朝夕 | 私有仓库，无公开 Release |
| 灵录 | 闭源 / 未找到公开更新 feed |
| 觅星小臣 - AI智能求职助手 | 未找到公开更新 feed |

> 说明：Google/Sparkle 等公开源若匿名 API 限流，可设置 `GITHUB_TOKEN` 提高配额；本轮审计结果里 `wpsoffice` 已按 Homebrew 同名 cask 命中，若本机实际为国内版可执行 `farrier source wpsoffice --cask wpsoffice-cn` 手动指定。
