# 本机覆盖率实测（M8 · 2026-12-26）

> 数据：`farrier list --json`、`farrier check --json`（`farrier check` 用时约 16 秒）。
> 范围：本机 `/Applications` 下扫描到的全部 App（93 个，含深度 ≤3 的子目录）。

## 总览

| 指标 | 数值 |
|---|---:|
| 扫描到的 App | 93 |
| 命中更新源 | 28（30.1%） |
| ├ Sparkle（Info.plist 带 `SUFeedURL`） | 17 |
| ├ 内置配方（GitHub Releases） | 8 |
| └ 内置配方（Electron `latest-mac.yml`） | 3 |
| 有更新 | 15 |
| 已是最新 | 12 |
| 检查失败 | 1 |
| 没有更新源 | 65 |

> 2026-12-26 增补：新增 7 个内置配方——ChatLab、Cicada、Filee、Pulse（GitHub Releases）与 Qoder CN、TeleAgent、uTools（Electron `latest-mac.yml`）。上游最新版本与 macOS 资源名已按当日 Release / feed 核对；解析、选包、Electron feed 均有单测覆盖，尚未在本轮逐包跑完下载 + `farrier verify`。其中 Pulse 本机 0.1.31 与源一致；uTools（本机 8.0.0 > 公开源 7.8.0）与 TeleAgent（本机 3.2.0 > 公开源 2.3.1）按本机版本判定为已是最新。ChatLab、Cicada、Filee、Qoder CN 各新增一个可用更新。

**检查失败（1）**：Telegram 13.2.0 —— `https://osx.telegram.org/updates/versions.xml` 连接超时（`context deadline exceeded`）。属网络 / 源站问题（同一轮里其他 17 个 Sparkle 源都正常），重试即可，不是解析错误。

**边界说明**：PlayCover 的 feed 里最新条目是 `sparkle:version` 1633 / 4.0.0，本机装的 3.1.0 build 也是 1633。按 Sparkle 的比较规则（`CFBundleVersion` 优先）判定为已是最新 —— 与 Sparkle 行为一致；属于「本机装的是同 build、不同营销版本号」的数据边界，不是 bug。

## 命中更新源的 App（28）

| App | 来源 | 状态 | 版本 → 最新 |
|---|---|---|---|
| BuhoLaunchpad | Sparkle | 有更新 | 2.0.2 → 2.4.0 |
| Clash Verge | 配方 | 已最新 | 2.6.0 → 2.6.0 |
| Compositor | Sparkle | 有更新 | 1.7.1 → 2.2.1 |
| DaisyDisk | Sparkle | 有更新 | 4.34.2 → 4.34.5 |
| Downie 4 | Sparkle | 有更新 | 4.12.8 → 4.13.9 |
| FlClash | 配方 | 有更新 | 0.9.6 → 0.9.7 |
| Flo State | Sparkle | 已最新 | 0.1.21 → 0.1.21 |
| IINA | Sparkle | 已最新 | 1.5.2 → 1.5.2 |
| Ladybird | Sparkle | 已最新 | 2026.52.0 → 2026.52.0 |
| Mac Mouse Fix | Sparkle | 已最新 | 3.1.0 → 3.1.0 |
| MiscKit | Sparkle | 有更新 | 1.3.0 → 1.3.1 |
| PlayCover | Sparkle | 已最新 | 3.1.0 → 4.0.0 |
| Readest | 配方 | 有更新 | 0.12.20 → 0.12.26 |
| S2Arm | Sparkle | 有更新 | 0.6.10 → 0.8.6 |
| Selected | Sparkle | 已最新 | 2.1.2 → 2.1.2 |
| Silica | Sparkle | 有更新 | 0.9.1 → 0.12.0 |
| TablePro | Sparkle | 有更新 | 0.88.0 → 0.92.1 |
| Telegram | Sparkle | 失败 | 13.2.0 |
| ChatLab | 配方 · GitHub | 有更新 | 0.37.5 → 0.38.0 |
| Cicada | 配方 · GitHub | 有更新 | 1.10.1 → 1.11.0 |
| Filee | 配方 · GitHub | 有更新 | 2.5.0 → 2.8.0 |
| Pulse | 配方 · GitHub | 已最新 | 0.1.31 → 0.1.31 |
| Qoder CN | 配方 · Electron | 有更新 | 0.5.17 → 0.6.12（已兼容 `releaseNotes: {}`） |
| TeleAgent | 配方 · Electron | 已最新 | 3.2.0 → 2.3.1（本机版本更新） |
| Tingo | 配方 | 已最新 | 0.8.1 → 0.8.1 |
| uTools | 配方 · Electron | 已最新 | 8.0.0 → 7.8.0（本机版本更新） |
| Triwarden | Sparkle | 有更新 | 0.13.0 → 0.16.0 |
| 乔木 Kindle 助手 | Sparkle | 已最新 | 1.17.3 → 1.17.3 |

## 没有更新源的 App（65）—— 漏检原因

粗略按名字 / 常见分发方式归类（未逐个验证，完整清单见文末）：

1. **闭源商业客户端 / 大厂 App**（没有公开更新源，或只在应用内自更新；P0 不追）：微信、QQ、wechatminitool、腾讯会议、WorkBuddy、钉钉、Lark、网易云音乐、网易爆米花、优酷、WPS、Xmind、Navicat Premium、Parallels Desktop、VMware Fusion、天翼云会议HD、千问、极空间、FastZip、XApp、UPDF、iMenuX、IT之家、Microsoft Edge、OneDrive、Microsoft To Do、Windows App、Gemini 等
2. **Electron / 自带 `latest.yml` 但未配置公开 feed 的 App**：Lark、WorkBuddy、DoubaoWork、ClashMac、Evergarden 等（本轮已通过 Electron 配方接入 Qoder CN、TeleAgent、uTools；ChatLab 走 GitHub Releases）
3. **独立开发者 / GitHub 发行的小工具**（可以逐个加 GitHub Releases 配方）：HexHub、OmniGet、Pixea、Kiri、Godwit、WhatCable、Quiet、SenPlayer、SpektraLab、PouchDesk、HealthTick、TaskTick、PasteMemo、Vorssaint、Mac小助手、macOS Assistant、QiuChenly AppStore、Parallels Desktop Activation Tool、Rosetta 等（本轮已接入 ChatLab、Cicada、Filee、Pulse）
4. **自家 App**：Farrier（自更新在 P1）、朝夕（`io.github.gexiaosen.zhaoxi`）、Crazy（`com.crazy.app`）；MiscKit / Triwarden / Selected 已通过 Sparkle 命中

**后续提升覆盖率的手段**：Homebrew cask 元数据（只读 API）；更多 Electron `latest.yml` 配方；给 GitHub 发行的独立 App 逐个加配方（`recipes/*.yaml`，要 `farrier verify <app>` 实测校验链能过才算数）。

## 没有更新源的完整清单（65）

| App | 版本 | Bundle ID |
|---|---|---|
| APTV | 1.5.15 | `com.kimen.aptvpro` |
| AutoMounter | 1.11.0 | `nz.co.pixeleyes.AutoMounter` |
| ClashMac | 27.1.8 | `app.clashmac` |
| Crazy | 0.4.76q | `com.crazy.app` |
| Dataset Viewer | 1.6.4 | `ai.stardust.dataset-viewer` |
| DingTalk | 9.0.15 | `5ZSL2CJU2T.com.dingtalk.mac` |
| DoubaoWork | 2.42.17 | `com.work.pc.doubao` |
| Evergarden | 1.3.51 | `app.evergarden.desktop` |
| Farrier | 0.1.0 | `app.farrier.desktop` |
| FastZip | 3.0.8 | `cn.better365.FastZip` |
| Fullfold | 0.1.4 | `com.lzjin.fullfold` |
| Gemini | 1.147.5.1526 | `com.google.GeminiMacOS` |
| Godwit | 1.46.0 | `email.godwit.app` |
| HealthTick | 1.6.16 | `com.lifedever.healthtick` |
| HexHub | — | `app.hexhub` |
| iMenuX | 2.7 | `longxiaofang.iMenu` |
| IT之家 | 9.31 | `com.ruanmei.ithome` |
| Kiri | 0.3.4 | `dev.kiri.app` |
| Lark | 147.0.7727.149 | `com.electron.lark` |
| macOS Assistant | 1.3.6 | `cn.com.macwk.macOS-Assistant` |
| Mac小助手 | 1.0.5 | `com.opensource.macassistant` |
| Microsoft Edge | 149.0.4022.80 | `com.microsoft.edgemac` |
| Microsoft To Do | 2.185 | `com.microsoft.to-do-mac` |
| Navicat Premium | 17.3.11 | `com.navicat.NavicatPremium` |
| NeteaseMusic | 3.1.15 | `com.netease.163music` |
| OmniGet | 0.16.6 | `com.openselena.omniget` |
| OneDrive | 26.213.1101 | `com.microsoft.OneDrive` |
| OrbStack | 2.2.5 | `dev.kdrag0n.MacVirt` |
| Parallels Desktop | 27.1.0 | `com.parallels.desktop.console` |
| Parallels Desktop Activation Tool SIP ON | 7.4.0 | `app.macked.parallels-desktop.activation` |
| PasteMemo | 1.20.0 | `com.lifedever.pastememo` |
| Pixea | 8.1 | `imagetasks.Pixea` |
| PouchDesk | 0.3.1 | `com.lifedever.PouchDesk` |
| Qianwen | 5.5.0.351 | `com.alibaba.tongyi` |
| QiuChenly AppStore | 1.4.4 | `com.qiuchenly.hayaku.gui` |
| QQ | 7.0.6 | `com.tencent.qq` |
| Quiet | 0.2.17 | `com.s1dashu.quietmd` |
| Rosetta | 1.0 | `com.drakejordan.Rosetta` |
| SenPlayer | 6.4.3 | `com.wuziqi.SenPlayer` |
| SpektraLab | 2.4.2 | `com.spektralab.mac` |
| Steam | — | `com.valvesoftware.steam` |
| TaskTick | 1.18.0 | `com.lifedever.TaskTick` |
| TencentMeeting | 3.50.0 | `com.tencent.meeting` |
| UPDF | 2.5.3 | `com.superace.updf.mac` |
| UURemote | 4.48.4 | `com.netease.uuremote` |
| VMware Fusion | 13.6.2 | `com.vmware.fusion` |
| Vorssaint | 3.4.7 | `com.vorssaint.utils` |
| WeChat | 4.2.2 | `com.tencent.xinWeChat` |
| wechatminitool | 36.6.0 | `com.tencent.wechatminitool` |
| WhatCable | 1.4.0 | `uk.whatcable.whatcable` |
| Windows App | 11.4.5 | `com.microsoft.rdc.macos` |
| WorkBuddy | 5.11.3 | `com.tencent.workbuddy.mac` |
| wpsoffice | 12.1.29182 | `com.kingsoft.wpsoffice.mac` |
| XApp | 1.2.0 | `cn.better365.XApp` |
| Xmind | 26.01.07145 | `net.xmind.vana.app` |
| 优酷 | 9.5.4 | `com.youku.mac` |
| 塔台 | 1.0.34 | `com.jzb.tower` |
| 天翼云会议HD | 3.0.70 | `com.ctdi.cloudmeeting` |
| 朝夕 | 0.7.0a | `io.github.gexiaosen.zhaoxi` |
| 极空间 | 2.42.2026070601 | `com.zentraedi.zspaceMacApp` |
| 灵录 | 0.3.24 | `com.capwise.app` |
| 米多 | 2.3.0 | `com.enkichen.snowball` |
| 米多 | 1.7.0 | `com.midowealth.mido` |
| 网易爆米花 | 2.10.4 | `com.netease.filmlymac` |
| 觅星小臣 - AI智能求职助手 | 2.5.3 | `com.seekingstars.local` |
