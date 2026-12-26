# 本机覆盖率实测（多渠道检查 · 2026-12-26）

> 数据：`farrier list --json`、`farrier check --json`（`farrier check` 用时约 6 秒，包含 Homebrew Cask 目录缓存首次下载）。
> 范围：本机 `/Applications` 下扫描到的全部 App（93 个，含深度 ≤3 的子目录）。

## 总览

| 指标 | 数值 |
|---|---:|
| 扫描到的 App | 93 |
| 识别到更新源的 App | 60（64.5%） |
| ├ Sparkle（Info.plist 带 `SUFeedURL`） | 17 |
| ├ App Store（`_MASReceipt` / `iTunesMetadata.plist`） | 21 |
| ├ Homebrew Cask（按 cask `.app` 产物匹配） | 11 |
| ├ 内置配方（GitHub Releases） | 8 |
| └ 内置配方（Electron `latest-mac.yml`） | 3 |
| 有更新 | 10 |
| 已跳过 | 1 |
| 已是最新 | 46 |
| 检查失败 | 3 |
| 外部管理（Setapp / Adobe / Microsoft AutoUpdate） | 0 |
| 没有更新源（未覆盖） | 33 |

> 有更新的 10 个里，4 个来自 App Store（只提供「在 App Store 更新」入口，不下载覆盖商店副本）；其余 6 个可由 Farrier 自动下载安装。

## 渠道说明

- **优先级**：手动覆盖（`farrier source`）> App Store > Sparkle > 内置配方 > Electron `app-update.yml` 自动发现 > Homebrew Cask。
- **App Store**：通过 iTunes Lookup（`cn` 优先，回退 `us`）按 bundle id 查询；universal purchase 的 Mac 版本再从 `?platform=mac` 商店页读取，避免把 iOS 版本当成 Mac 更新；不下载/替换 MAS 副本，更新按钮用 `macappstore://...?mt=12` 直接打开 Mac App Store。
- **Homebrew Cask**：读取 `https://formulae.brew.sh/api/cask.json`（12 小时本地缓存 + ETag），仅在有未覆盖 App 时拉取；按 cask 的 `.app` artifact 名唯一匹配，使用 cask 的 `url + sha256` 作为候选。
- **Electron 自动发现**：读取 `Contents/Resources/app-update.yml`（generic / s3 / github）；空或非法配置视为未覆盖，不报错。
- **托管分类**：Setapp、Adobe Creative Cloud、Microsoft AutoUpdate 标记为外部管理，不直接替换、也不混入「已是最新」；本机当前未扫描到这类 App。

## 检查失败（3）

| App | 来源 | 原因 |
|---|---|---|
| Rosetta | App Store | App Store 没有找到 com.drakejordan.Rosetta |
| WhatCable | App Store | App Store 没有找到 uk.whatcable.whatcable；可用 `farrier source WhatCable --cask whatcable` 手动覆盖（cask 1.5.1） |
| 米多 | App Store | App Store 没有找到 com.midowealth.mido |

三个 App 都带 Mac App Store 收据，但 iTunes Lookup 在 `cn` / `us` 均返回 0；不是网络或解析错误。检查失败会持久化到 `apps.last_error`（schema v4），重新打开 App 后仍显示失败，不会被误判成「已是最新」。

> 重复运行 `farrier check` 时，GitHub Releases 配方会受匿名 API 60 次/小时限流；本轮首次检查全部正常，后续一次复测出现 7 个 GitHub 限流错误（21:07 重置），设置 `GITHUB_TOKEN` 可提高上限。

**边界说明**：PlayCover 的 feed 里最新条目是 `sparkle:version` 1633 / 4.0.0，本机装的 3.1.0 build 也是 1633。按 Sparkle 的比较规则（`CFBundleVersion` 优先）判定为已是最新 —— 与 Sparkle 行为一致；属于「本机装的是同 build、不同营销版本号」的数据边界，不是 bug。

## 命中更新源的 App（60）

| App | 来源 | 状态 | 版本 → 最新 |
|---|---|---|---|
| APTV | App Store | 已最新 | 1.5.15 → 1.5.15 |
| BuhoLaunchpad | Sparkle | 已最新 | 2.4.0 → 2.4.0 |
| ChatLab | 配方 · GitHub | 已最新 | 0.38.0 → 0.38.0 |
| Cicada | 配方 · GitHub | 已最新 | 1.11.0 → 1.11.0 |
| Clash Verge | 配方 · GitHub | 已最新 | 2.6.0 → 2.6.0 |
| Compositor | Sparkle | 已最新 | 2.2.1 → 2.2.1 |
| DaisyDisk | Sparkle | 已最新 | 4.34.5 → 4.34.5 |
| DingTalk | App Store | 已最新 | 9.0.15 → 9.0.15 |
| Downie 4 | Sparkle | 已跳过 | 4.12.8 → 4.13.9 |
| FastZip | App Store | 已最新 | 3.0.8 → 3.0.8 |
| Filee | 配方 · GitHub | 已最新 | 2.8.0 → 2.8.0 |
| FlClash | 配方 · GitHub | 已最新 | 0.9.7 → 0.9.7 |
| Flo State | Sparkle | 已最新 | 0.1.21 → 0.1.21 |
| Gemini | Homebrew | 有更新 | 1.147.5.1526 → 1.159.5.1849 |
| IINA | Sparkle | 已最新 | 1.5.2 → 1.5.2 |
| iMenuX | App Store | 已最新 | 2.7 → 2.7 |
| IT之家 | App Store | 已最新 | 9.31 → 9.31 |
| Kiri | Homebrew | 已最新 | 0.3.4 → 0.3.4 |
| Ladybird | Sparkle | 已最新 | 2026.52.0 → 2026.52.0 |
| Mac Mouse Fix | Sparkle | 已最新 | 3.1.0 → 3.1.0 |
| Microsoft Edge | Homebrew | 已最新 | 159.0.4402.72 → 159.0.4402.72 |
| Microsoft To Do | App Store | 已最新 | 2.185 → 2.185 |
| MiscKit | Sparkle | 已最新 | 1.4.0 → 1.4.0 |
| Navicat Premium | App Store | 有更新 | 17.3.11 → 18.0.7 |
| NeteaseMusic | App Store | 已最新 | 3.1.15 → 3.1.15 |
| OrbStack | Homebrew | 有更新 | 2.2.5 → 2.3.1 |
| Pixea | App Store | 有更新 | 8.1 → 8.4.1 |
| PlayCover | Sparkle | 已最新 | 3.1.0 → 4.0.0（本机版本更新） |
| Pulse | 配方 · GitHub | 已最新 | 0.1.31 → 0.1.31 |
| Qianwen | Homebrew | 已最新 | 5.5.0.351 → 2.3.1 |
| Qoder CN | 配方 · Electron | 已最新 | 0.6.12 → 0.6.12 |
| QQ | App Store | 已最新 | 7.0.6 → 7.0.6 |
| Readest | 配方 · GitHub | 已最新 | 0.12.26 → 0.12.26 |
| Rosetta | App Store | 失败 | 1.0 |
| S2Arm | Sparkle | 已最新 | 0.8.6 → 0.8.6 |
| Selected | Sparkle | 已最新 | 2.1.2 → 2.1.2 |
| SenPlayer | App Store | 已最新 | 6.4.3 → 6.3.5 |
| Silica | Sparkle | 已最新 | 0.12.0 → 0.12.0 |
| Steam | Homebrew | 已最新 | — → 6.1 |
| TablePro | Sparkle | 已最新 | 0.92.1 → 0.92.1 |
| TeleAgent | 配方 · Electron | 已最新 | 3.2.0 → 2.3.1（本机版本更新） |
| Telegram | Sparkle | 已最新 | 13.5.0 → 13.5.0 |
| TencentMeeting | App Store | 已最新 | 3.50.0 → 3.50.0 |
| Tingo | 配方 · GitHub | 已最新 | 0.8.1 → 0.8.1 |
| Triwarden | Sparkle | 已最新 | 0.16.0 → 0.16.0 |
| UPDF | Homebrew | 有更新 | 2.5.3 → 3.1.1 |
| uTools | 配方 · Electron | 已最新 | 8.0.0 → 7.8.0（本机版本更新） |
| Vorssaint | Homebrew | 已最新 | 3.4.7 → 3.4.7 |
| WeChat | Homebrew | 有更新 | 4.2.2 → 4.2.2.13 |
| WhatCable | App Store | 失败 | 1.4.0 |
| Windows App | App Store | 有更新 | 11.4.5 → 11.4.6 |
| WorkBuddy | Homebrew | 有更新 | 5.11.3 → 5.13.2.46730741 |
| XApp | App Store | 已最新 | 1.2.0 → 1.2.0 |
| 乔木 Kindle 助手 | Sparkle | 已最新 | 1.17.3 → 1.17.3 |
| 优酷 | App Store | 已最新 | 9.5.4 → 9.5.4 |
| 塔台 | App Store | 已最新 | 1.0.34 → 1.0.33 |
| 极空间 | Homebrew | 有更新 | 2.42.2026070601 → 2.47.2026112701 |
| 米多 | App Store | 已最新 | 2.3.0 → 2.3.0 |
| 米多 | App Store | 失败 | 1.7.0 |
| 网易爆米花 | App Store | 有更新 | 2.10.4 → 2.10.5 |

## 没有更新源的 App（33）—— 漏检原因

1. **闭源商业客户端 / 大厂 App**（没有公开更新源，或只在应用内自更新）：Lark、OneDrive、Parallels Desktop、VMware Fusion、天翼云会议HD、Xmind、wpsoffice、wechatminitool、UURemote 等；已由 Homebrew Cask 覆盖的微信、Edge、WorkBuddy、Gemini、OrbStack、UPDF、极空间不再列在这里。
2. **自带更新框架但没有公开 feed 配置的 Electron App**：DoubaoWork、Evergarden 等（读取不到有效的 `app-update.yml`，视为未覆盖，不报错）。
3. **独立开发者 / GitHub 发行的小工具**（可以逐个加 GitHub Releases 配方，或手动 `farrier source` 覆盖）：AutoMounter、ClashMac、Crazy、Dataset Viewer、Farrier、Fullfold、Godwit、HealthTick、HexHub、OmniGet、Quiet、SpektraLab、PouchDesk、TaskTick、PasteMemo、Mac小助手、macOS Assistant、QiuChenly AppStore、Parallels Desktop Activation Tool、灵录、朝夕、觅星小臣 - AI智能求职助手。

> 带商店收据但查不到的 Rosetta、WhatCable、米多归在上面的「检查失败」，不在本清单内；WhatCable 可用 `farrier source WhatCable --cask whatcable` 手动指定 cask。

**后续提升覆盖率的手段**：补更多 Electron / GitHub 配方（`recipes/*.yaml`，要 `farrier verify <app>` 实测校验链能过才算数）；App Store lookup 未找到时回退到下一候选源（当前只取最高优先源）。

## 没有更新源的完整清单（33）

| App | 版本 | Bundle ID |
|---|---|---|
| AutoMounter | 1.11.0 | `nz.co.pixeleyes.AutoMounter` |
| ClashMac | 27.1.8 | `app.clashmac` |
| Crazy | 0.4.76q | `com.crazy.app` |
| Dataset Viewer | 1.6.4 | `ai.stardust.dataset-viewer` |
| DoubaoWork | 2.42.17 | `com.work.pc.doubao` |
| Evergarden | 1.3.51 | `app.evergarden.desktop` |
| Farrier | 0.1.0 | `app.farrier.desktop` |
| Fullfold | 0.1.4 | `com.lzjin.fullfold` |
| Godwit | 1.46.0 | `email.godwit.app` |
| HealthTick | 1.6.16 | `com.lifedever.healthtick` |
| HexHub | — | `app.hexhub` |
| Lark | 147.0.7727.149 | `com.electron.lark` |
| macOS Assistant | 1.3.6 | `cn.com.macwk.macOS-Assistant` |
| Mac小助手 | 1.0.5 | `com.opensource.macassistant` |
| OmniGet | 0.16.6 | `com.openselena.omniget` |
| OneDrive | 26.213.1101 | `com.microsoft.OneDrive` |
| Parallels Desktop | 27.1.0 | `com.parallels.desktop.console` |
| Parallels Desktop Activation Tool SIP ON | 7.4.0 | `app.macked.parallels-desktop.activation` |
| PasteMemo | 1.20.2 | `com.lifedever.pastememo` |
| PouchDesk | 0.3.1 | `com.lifedever.PouchDesk` |
| QiuChenly AppStore | 1.4.4 | `com.qiuchenly.hayaku.gui` |
| Quiet | 0.2.17 | `com.s1dashu.quietmd` |
| SpektraLab | 2.4.2 | `com.spektralab.mac` |
| TaskTick | 1.18.0 | `com.lifedever.TaskTick` |
| UURemote | 4.48.4 | `com.netease.uuremote` |
| VMware Fusion | 13.6.2 | `com.vmware.fusion` |
| wechatminitool | 36.6.0 | `com.tencent.wechatminitool` |
| wpsoffice | 12.1.29182 | `com.kingsoft.wpsoffice.mac` |
| Xmind | 26.01.07145 | `net.xmind.vana.app` |
| 天翼云会议HD | 3.0.70 | `com.ctdi.cloudmeeting` |
| 朝夕 | 0.7.0a | `io.github.gexiaosen.zhaoxi` |
| 灵录 | 0.3.24 | `com.capwise.app` |
| 觅星小臣 - AI智能求职助手 | 2.5.3 | `com.seekingstars.local` |
