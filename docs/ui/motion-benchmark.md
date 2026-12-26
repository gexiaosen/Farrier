# Farrier UI — Motion Benchmark Report

> 状态：**unverified**（未采集真实帧时间；本文件只记录动效映射、目标预算与测量方案，不是 120fps 认证）
> 日期：2026-12-26 · core `0.3.0-draft` · resolved token sha256 `f604def1d5736dad3e2bcc8d5c2f32e5659b7e0ed402733d4ea91cc9843ef290`
> 相关：[`app/DESIGN.md`](../../app/DESIGN.md) §6 · [`conformance.md`](conformance.md)

## 1. 目标与预算（来自 `motion.quality` 令牌）

| 指标 | 目标 | 说明 |
|---|---|---|
| 刷新率目标 | 120 Hz（帧预算 8.33 ms） | 工程目标；60 Hz 设备仍需保留语义反馈 |
| 主线程 P95 | ≤ **4 ms** | `motion.quality.mainThreadP95Ms` |
| 最大掉帧比例 | ≤ **1%** | `motion.quality.maxDroppedFrameRatio` |
| 降级触发 | 连续 2 个窗口（各 120 帧）P95 > 1.5× 预算 | `degradeP95Ratio` / `degradeWindows` / `degradeWindowFrames` |
| 恢复条件 | 连续 3 个窗口（各 600 帧）P95 < 1.15× 预算，冷却 10 s | `recoverP95Ratio` / `recoverWindows` / `recoverWindowFrames` / `recoveryCooldownMs` |
| 环境粒子上限 | 64 | `ambientMaxParticles`；Farrier 的局部柔光只用 1 个 opacity 动画，无粒子 |

## 2. 令牌时长与实现落点

| 语义 | 令牌 / 曲线 | 代码落点 | 实际属性（避免布局抖动） |
|---|---|---|---|
| Press light | `pressMs 100`；按压回弹用 `s.Pressed(scale 0.97, y 0/-1)` | `app/theme.go` `transPress` + 各按钮样式 | 变换 + 颜色 |
| Hover feedback | `hoverMs 140` | `transHover`、`transRow`（180 ms 颜色过渡） | 颜色 / 背景 |
| Selection lens | spring 280 ms / bounce 0.14（`transLens`） | `app/view.go` `filterTabs` 的 `ui.AnimateTo` + `ui.LivePose`；列表选中用 `SelectionColor/SelectionTextColor` 原生过渡 | 变换（X）+ 颜色 |
| Numeric morph | `valueMs 220`（Farrier 用 spring 300 ms / bounce 0.10 `animValue`） | `ContentTransition{Numeric:true}`：待更新大数字、版本号、下载百分比、阶段文本 | 文本内容过渡（仅变化区域重算） |
| Hero continuity | `heroMs 420`；spring 420 ms / bounce 0.05（`animHero`） | `detailTitleTransition`（`Match:"detail-title"`）+ `ContentTransition{Morph:true}` 作用于详情 Hero 标题 | 共享元素形变 |
| Local ambience | `ambientMs 12000` 周期循环 | `heroCard` 的 `brandGlow`（190×140，卡片内裁剪）+ `ui.Loop` + `ui.LiveOpacity(ambientPulse)` | 仅 opacity，无重排 |
| Toast / spinner | `toastMs 280` / `spinnerMs 800` | MyGo 原生 Toast / `ui.Spinner`（主题映射） | 原生控件 |
| Reduce Motion | `reducedMotion.fadeMs 120`；ambient=static；travel=none | MyGo `ui.Loop` 停终点、弹簧退化为即时/淡化 | 信息与任务不变 |

未使用的令牌角色：`skeletonMs`（没有骨架屏）、`expandMs`（没有可展开面板）、`revealMs/revealStagger*`（没有页面入场编排——不因数据刷新重播入场）。

## 3. 绘制成本约束

- Air 渐变与径向光晕只在根层画一次，不参与逐帧动画；动画只在局部子树重建（数值文本、标题、柔光 opacity、透镜 X）。
- 列表用 `ui.List` 虚拟化（`RowHeight 58`、`Overscan 4`），只为可见行 + 4 行建节点。
- 详情用 `ui.Dynamic` 仅在「选中 App / 行数据」变化时重建整卡；运行中的阶段文本、百分比、进度条、四步 chip 全部是信号绑定，不重建卡片。
- 局部柔光用 `s.Overflow(Clip)` 限定在 Hero 卡内，`Reduce Motion` 时静止；`Reduce Transparency` 时仅替换侧栏材质，不改变动效路径。

## 4. 测量方案（待执行）

1. **无头基线（可立即做，尚未做）**：用 `ui.TesterWith(..., TesterOptions{Now: 固定时钟})` 逐帧 `Advance(16ms)`/`Frame()`，在 `ui.Tester` 外包裹计时器统计 `Frame()` 的墙钟耗时分布（注意：CPU 光栅化耗时 ≠ GPU 真机帧时间，只能做相对回归）。
2. **Release 真机 trace（待做）**：`mygo build` Release 产物，在 macOS 上用 Instruments（Time Profiler / Animation Hitches）或 MyGo 内置帧统计采集以下脚本：
   - 切换「可更新 / 已跳过 / 全部」5 次（Selection lens）
   - 连续 ↓/↑ 切换选中 10 个 App（Hero continuity + 详情重建）
   - 触发「全部更新」，在下载进度 0→100% 期间观察数字 morph 与进度条
   - 静置 30 s 观察局部柔光（ambient loop）P95 与掉帧
3. **降级验证**：确认装饰成本（柔光、渐变光晕、hover 过渡）先降级，语义反馈（选中、进度、错误、焦点环）始终保留。
4. **记录格式**：设备 / OS / 构建号 / 是否 Release / 场景 / 采样帧数 / P50 / P95 / P99 / 最大帧 / 掉帧比例 / 截图或 trace 文件路径。

## 5. 当前结论

| 项目 | 状态 | 说明 |
|---|---|---|
| 动效语义映射（五类） | pass（静态审查） | 见上表与 `app/DESIGN.md` §6 |
| Reduce Motion 下信息/任务完整 | pass（无窗口测试 `TestReduceMotionAndDarkStillWork`） | 真机系统开关未人工确认 |
| Release 设备 120fps / 4ms P95 / 掉帧 ≤1% | **unverified** | 未执行第 4 节测量 |
| 60 Hz 降级路径 | unverified | 未在 60 Hz 设备采集 |
| 中断与恢复（快速连续切换） | unverified | 未录屏/采样；依赖 MyGo 动画系统接管 |

在完成第 4 节的真机 trace 之前，任何「已达到 120fps」的说法都不成立。