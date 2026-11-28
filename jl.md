# 仿真交易平台 开发记录（jl.md）

> 记录开发过程中的关键决定、遇到的问题与修复方案，作为复盘与追溯依据。
> 详细设计见 fa.md，需求见 xq.md。

## 一、里程碑进展

| 里程碑 | 内容 | 提交 | 状态 |
|---|---|---|---|
| init | 仓库初始化 | `3b081b9` | ✅ |
| M1 | 基础设施与行情数据链路（docker-compose、MySQL 建表、数据抓取、CSV 生成） | `e424403` | ✅ |
| M2-骨架 | Go 工程骨架 | `af317d6` | ✅ |
| M2-订单簿 | 买卖两侧价格档位订单簿 | `e151c53` | ✅ |
| M2-撮合 | 撮合引擎（actor 模型，每标的一 worker） | `84f4d15` | ✅ |
| M2-账户 | 账户资金与持仓清算 | `6b44e62` | ✅ |
| M2-存储 | GORM 持久化仓库 | `4b03f05` | ✅ |
| M2-网关 | HTTP 业务接口与事件管道 | `0922395` | ✅ |
| M2-对手盘 | 仿真对手盘兜底成交 | `0ae9f9f` | ✅ |
| M3-回放 | 历史行情回放引擎 | `1d4c1b4` | ✅ |
| M3-总线 | Redis 事件总线与协议载荷 | `43a7bb4` | ✅ |
| M3-网关 | WebSocket 推送与回放管理接口 | `3b9e2f4` | ✅ |
| M3-修复 | 倍速调节即时生效 + MySQL 字符集修复 | `f5dc4ea` | ✅ |
| M3-审查修复 | 计时器非阻塞排空 + 去重复二分查找 | `206596e` | ✅ |
| M3-收尾 | jl.md 建立 + AGENTS.md 强制 jl.md 约定 | `206596e`/`cb817ec`/`6aff251` | ✅ |
| M4 | React 前端（六区一屏 + WS 实时推送） | `de1ff3e` | ✅ |
| M4-增强 | 数据入库+1x语义+seek+前端klinecharts/拖拽/主题 | 待提交 | ✅ 代码完成 |
| M5 | Python 策略与回测 | — | ⏳ 待开始 |
| M6 | 联调验收 | — | ⏳ 待开始 |

## 二、环境与工具链

- Go 1.27.1、Docker 29.8.1、Python 3.12.14
- MySQL `simtrade:simtrade123@127.0.0.1:3306/simtrade`、Redis `127.0.0.1:6379`（docker-compose，容器 `simtrade-mysql`/`simtrade-redis`）
- Python 虚拟环境 `.venv`，依赖固定 `pandas==2.2.3`、`numpy<2.3`
- 启动命令：`cd trading-core && go run ./cmd/server -config config/config.yaml`（端口 8080）
- 管理接口 Token：`dev-admin-token`（`X-Admin-Token` 头）
- 约定：每实现一个功能提交一次 git

## 三、关键技术决策

### 3.1 行情数据源：baostock 5 分钟真实 K 线 + 确定性拆分 1 分钟

- **问题**：免费源无法提供 6 个月 1 分钟 A 股 K 线（东财 1min 约 5 个交易日、5min 约 1 个月；tushare 需付费）。
- **决策**：采用 baostock 5 分钟真实前复权 K 线，用固定种子（md5(code+time)）确定性拆分为 1 分钟，保证在线回放与离线回测可复现。
- **数据规模**：2026-05-28 ~ 2026-11-27，125 交易日 × 240 分钟 = 每标 30000 根 1 分钟 K 线，位于 `data/csv/{code}.csv`，格式 `time,open,high,low,close,volume`。

### 3.2 标的范围：5 只个股

- 600519 贵州茅台、000001 平安银行、300750 宁德时代、601318 中国平安、002594 比亚迪。
- baostock 分钟级数据不支持指数/ETF，故仅个股。

### 3.3 单标的串行撮合（actor 模型）

- 每个标的独立订单簿 + 独立撮合 goroutine，同一标的内所有操作串行化，天然避免并发错乱；跨标的分母隔离。

### 3.4 事件总线双路透传

- 事件先序列化后经 Redis Pub/Sub 发布（供 Python 策略订阅），同时投递给本地 WebSocket Hub（供前端）。
- 事件协议（fa.md §4.2）：`md:quote:{sym}`、`md:depth:{sym}`、`md:trade:{sym}`、`md:order:{sym}`、`account:update`、`replay:status`，Redis 载荷与 WS 载荷同构。

### 3.5 仿真对手盘（sim_liquidity）

- 市价单对手盘枯竭时按最新价兜底成交（liquidity=sim）；限价单残余挂簿不触发 sim。
- 冷启动用 CSV 首根收盘价播种最新价，保证市价单可用。
- `Source=="sim"` 的虚拟对手盘订单跳过账户清算，避免污染 AvgCost。

## 四、遇到的问题与修复方案

### 4.1 MySQL 9 保留字冲突：`current_time`

- **现象**：建表/查询报语法错误。
- **原因**：`current_time` 是 MySQL 保留字。
- **修复**：字段改名 `replay_time`。

### 4.2 baostock 与 pandas>=3 不兼容

- **现象**：抓取脚本运行报错。
- **修复**：固定 `pandas==2.2.3`、`numpy<2.3`，锁定项目依赖。

### 4.3 自成交清算顺序：先卖后买

- **现象**：自成交时 AvgCost 计算异常。
- **修复**：账户清算按「先卖后买」顺序执行。

### 4.4 回放倍速不生效

- **现象**：调用 `/admin/replay/speed` 设 128 倍速后，回放仍按 1 秒/分钟推进。
- **原因**：回放引擎用 `time.NewTicker(baseTick)` 固定 1s 间隔，speed 字段从未参与计时。
- **修复**（`f5dc4ea`）：改用 `time.NewTimer`，每次 tick 后按 `baseTick/speed` 用 `timer.Reset` 重置，倍速调节即时生效。
- **验证**：8s@128x 产生 9154 条 Redis PUBLISH（5 标 × 915 quote + 5 标 × 915 depth + 4 status），与进度推进（915 tick、3.05%）精确吻合。

### 4.5 MySQL 初始化脚本中文乱码

- **现象**：以 latin1 等错误字符集导入建表脚本时，中文 COMMENT 二次编码。
- **修复**（`f5dc4ea`）：脚本开头加 `SET NAMES utf8mb4;`。

### 4.6 "行情事件未到达 Redis" 误判（重要）

- **现象**：早期集成验证中，Python 订阅脚本监控到 `replay:status` 但收不到 `md:quote:*`/`md:depth:*`，疑似推送链路故障。
- **排查过程**：
  1. 在 main.go 的 OnQuote/OnTick handler 加诊断日志 → 回调大量正常执行（quote#1000+ 级），`PublishQuote` 确实被调用。
  2. 对比 `replay:status`（HTTP 处理器直调 pusher）与 quote（回放 goroutine 回调）两条路径，代码逻辑均正确。
  3. 用 `redis-cli psubscribe '*'` 直接订阅 → **成功收到 md:quote/md:depth 大量事件**。
  4. 用 `redis-cli monitor` 统计 → 8s 内 9154 条 `"publish"` 命令，逐频道计数与回放进度精确吻合。
- **根因**：事件链路本身无 bug，是 Python 监控脚本的采集窗口与回放窗口错位（60s 窗口先启动、回放后启动）导致的误判。
- **教训**：验证 Redis 事件时，订阅与触发必须同一时间窗口进行，优先用 `redis-cli monitor` 或 psubscribe 直接观察，避免自定义脚本统计窗口不可控。

### 4.7 代码审查建议修复（engine.go）

本地代码审查（commit `f5dc4ea`）发现两条建议并已修复（提交 `206596e`）：

- **非阻塞排空计时器**（engine.go `loop` ctrl 分支）：`if !timer.Stop() { <-timer.C }` 可能因与 tick 竞争而阻塞一整个 tick 间隔，改为 `select { case <-timer.C: default: }`。
- **去掉重复二分查找**（engine.go `publishMinute`）：每标的分母调用 `barIndexFor` 两次，改为存入局部变量 `i`，每标的分母只查一次。

### 4.8 M4 前端开发（React）

- **技术栈**：Vite 8 + React 19（模板默认）+ Ant Design 5（dark）+ zustand + ECharts 5 + axios。TypeScript 全程类型校验通过（`tsc -b`）。
- **工程结构**：`web/src/{types,store,main}.tsx` + `api/{http,ws}.ts` + `components/*` + `pages/Terminal.tsx`，与 fa.md §5.2 一致。
- **关键决策**：
  - 前端只存 1m K 线（WS 只推 1m），5m/15m 由前端按时间窗聚合（保证回放源单一，fa.md §5.3）。
  - `order_update` 事件负载不含 side/type/price 全字段 → 事件到达后重新拉取订单列表，保证一致性。
  - vite 代理 `/api`、`/admin`、`/ws` 到 8080；WS 客户端 2s 自动重连并重拉快照。
- **遇到的问题**：
  - zustand `setSymbols` 声明误删、main.tsx 编辑误删 `function App(){`、store 相对路径 `../types` 写错 → 均被 `tsc -b` 构建报错捕获并修正。
  - `aggregate` 函数签名（string period vs number ms）类型冲突 → 改为在组件内查找 PERIODS 映射传毫秒。
- **验证**：
  1. `npm run build`（tsc + vite）全过。
  2. Node WS 客户端经 vite 代理连 `/ws?symbols=600519,000001` → 实时收到 quote/depth 事件（600519 真实 K 线 1280.524→1287.678，逐分钟推进）。
  3. HTTP 下单链路：限价买单 PENDING 挂簿+冻结 ¥1000；市价卖单 FILLED（成交价 1275.869、实现盈亏 2123.9）；撤单 CANCELLED 正常。

### 4.9 体验反馈四大项改造（用户反馈）

用户反馈 4 项问题，全部完成：

**1. K 线图升级（ECharts → klinecharts）**
- 用户认为 ECharts 蜡烛图太简陋。对比 klinecharts / lightweight-charts / 精修 ECharts 后选用 **klinecharts**（专业 K 线库，内置 MA/MACD/BOLL 指标、十字光标、缩放拖拽、A股红涨绿跌、中文）。
- 注意：klinecharts **v10 改为 DataLoader 拉取模式**（getBars/subscribeBar 分页回调），与"内存 zustand 存全部 1m 数据"的实现不符 → **降级 v9**（保留经典 `applyNewData`/`updateData`/`createIndicator` API），完美匹配 WS 增量数据流。
- 前端缓存 1m 数据，5m/15m 仍由前端聚合，切换周期即时重绘。

**2. 回放功能增强**
- **1x 语义**：`baseTick` 从 1s 改为 60s（`WithBaseTick(60*time.Second)`），1x = 现实 1 分钟推历史 1 分钟；倍速档位 64/128 保留供演示快进。
- **seek 跳转**：引擎新增 `Seek(t)` + `/admin/replay/seek`（时间格式 `YYYY-MM-DD HH:MM:SS`）；跳转后立即广播目标分钟行情，前端 K 线直接跳到该时间。timeline 等间隔时用 O(1) 快路径定位。
- **控制面板增强**：显示仿真时间/进度百分比、**可拖动进度条**（Slider onChangeComplete → seek）、倍速 Segmented（1/4/16/64/128x 映射）、前进/后退 100 分钟、精确时间跳转输入框。
- 附带修复：`snapshot()` 在 idx=0 时错误显示末根时间 → 改为显示首根；start 时先播种首根 K 线使画面立即可用（`advanceOne` 抽取统一"推送+推进+完成检测"）。

**3. CSV 数据弃用 → 全量入 MySQL**
- 用户问"CSV 放数据库是不是更好"，采纳并更彻底：**CSV 全部导入 MySQL，弃用 CSV 文件链路**。
- 新增 `kline_bars` 表（symbol, ts, open, high, low, close, volume，唯一键 `(symbol, ts)`），15 万行（5 标的 × 30000）。
- 新增 `strategy-service/data_fetch/import_kline.py`（幂等批量 upsert，dry-run 支持）。
- Go 回放改为 `LoadFromDB`（store `LoadKlines`），加载校验规则与 CSV 版一致；回放/回测统一从 DB 取数，天然支持 seek 区间查询。

**4. 面板拖拽 + 主题切换**
- **面板拖拽**：引入 `react-resizable-panels`（v2，K线/右侧栏 横分，上方/底部列表 纵分），注意该库 **v4 改版移除 PanelGroup/PanelResizeHandle**，须锁 v2。
- **黑白主题**：`useUI` store 管理 theme，AntD ConfigProvider 动态切换 dark/light algorithm；ECharts/klinecharts 背景色跟随。
- **涨跌配色**：`useUI` 提供 A股（红涨绿跌）/国际（绿涨红跌）切换，顶栏按钮一键切换，K 线 + 盘口 + 涨跌同步。

**其他**
- 移除 echarts 依赖（约 -770KB 包体）。
- 遇到的问题：klinecharts 在 Node 环境 require 报 window 未定义（纯浏览器库）；react-resizable-panels v4 API 变更；AntD `addonAfter` 弃用警告——均以正确版本/方案解决。

- **验证**：`go vet`/全部单测过；`npm run tsc` 构建过；WS 代理实时收到 quote/depth（seek 后立即推送目标分钟行情）；回放控制 API 全链路（speed/seek/pause/resume/reset）响应正确。

### 4.10 用户反馈三项缺陷修复（黑屏/回放不可用/柱状图观感）

用户反馈：配色切换黑屏、回放功能不可用、K线"完全是柱状图"。排查修复：

**1. 配色切换黑屏（CRITICAL，zustand selector 无限重渲染）**
- 根因：`useUI((s) => s.colors())` selector 每次返回**新对象**，zustand v5 用 `Object.is` 比较永久不相等 → 每次 render 都触发订阅通知 → React 无限重渲染 → 黑屏崩溃。
- 修复：store 拆成标量字段 `upColor`/`downColor`，`setUpDown` 时用展开更新；组件订阅标量（稳定的原始值），杜绝新对象引用。

**2. 回放功能不可用**
- 背景：黑屏导致整页崩溃连带；另发现 seek 时前端 K 线数组不同步（seek 回退后新 quote 时间 < 已存末根，被当成增量追加，画面乱）。
- 修复：store `appendBar` 检测时间回退 → 清空数组从新时间点重建；seek 接口新增精确的 `minute` 索引参数（避免时间线性外推跨午休/隔夜错位，进度条拖动用它）。

**3. K线"完全是柱状图"（数据影线缺失）**
- 根因：数据层 5min→1min 确定性拆分只生成无影线 K 线（high=max(open,close)、low=min(open,close)，占 98.2%），画面是纯矩形柱。
- 修复：拆分为每根 1min 附加确定性上下影线（不破 5min 包络、open/close/volume/时间戳不变）。baostock 服务器不可达（登录超时）无法重拉，改为 **DB→CSV 恢复原始数据 → 只增强 high/low 影线 → 重新导入** 的离线方案（`enrich_wicks.py`）。验证：影线比例 98.2%，open/close 未变，OHLC 包络/递增/量校验通过。

**4. 联动优化**
- K线图增量渲染：切换周期/标的/seek 回退时全量 `applyNewData`，平时逐根 `updateData` 追加（消除每 tick 全量重绘的卡顿）。
- 引擎新增 `SeekIndex(minute)`（进度条精确跳转）。
- 验证：WS 确认 quote 数据 high/low 带影线（如 1306.502/1304.454/close 1304.698）；SeekIndex 15000→50% 正确；后端 pause/speed/seek/resume 冒烟通过；`go vet`/单测全过、`tsc` 构建过。

### 4.11 再次缺陷修复（黑屏/卡顿/K线柱状图根因）

用户二次反馈：配色切换黑屏、回放不可用、K线颜色混乱、卡顿、K线完全是柱状图。

**黑屏/K线崩溃根因（决定性）**：前端 K 线图解析 WS 推送的时间格式失败 —— 后端 `md:quote` 的 `time` 字段是 Go `time.Time` JSON 序列化的 **ISO 8601**（`2026-08-25T13:02:00+08:00`），但前端 `parseTs` 只支持 CSV 的 `YYYY-MM-DD HH:MM:SS`，`split(' ')` 失败返回 `NaN`。`NaN` 时间戳进入 klinecharts 后，`formatDate` 抛 `RangeError: Invalid time value`，渲染循环每次重绘/缩放都崩溃 → 页面整体卡死/黑屏。日志证据：`Invalid time value` 在 `XAxisImp.optimalTicks → formatDate` 反复刷屏。

**修复**：
- `parseTs` 支持 ISO 8601 与 `YYYY-MM-DD HH:MM:SS` 双格式，且 `Number.isFinite` 兜底。
- 加 `ErrorBoundary` 包 K 线组件，单组件异常不黑整屏。
- 配色/主题按钮改为二级 Dropdown 菜单（用户要求）。

**卡顿根因**：
- store 里每根 quote 触发一次 setState（创建新数组），64x 回放每秒 64 次 → K 线全量 applyNewData 3000 根/次。
- 修复：`dispatchEvent` 加 120ms 节流批量 flush（`quoteBuffer` 按标的合并，`appendBars` 一次 set 多根），大幅减少重绘次数。

**柱状图（无影线）** 已在 4.10 数据增强中修复（带影线比例 98.2%）。

**回放功能**：`parseTs` 修复后 seek/拖动/步进链路恢复正常；引擎新增 `SeekIndex(minute)` 供进度条精确跳转。

**验证**：`go vet`/单测过、`tsc` 构建过；后端冒烟（start/seek/pause/speed/resume）全部正常；WS 确认带影线数据。

### 4.12 K线影线颜色与配色切换失效

用户反馈：K线虚线（影线）与实线（蜡烛体）颜色相反、更改涨跌配色没用。

**影线颜色相反根因**：klinecharts v9 蜡烛影线的默认配色是 `upWickColor: green / downWickColor: red`（国际配色），而我只覆盖了实体颜色 `upColor/downColor`，影线字段未设置 → 深合并后影线保持默认绿涨红跌，与实体红涨绿跌相反。
**修复**：`makeStyles` 补齐 `upWickColor/downWickColor/noChangeWickColor` 及 `noChangeBorderColor`，与实体颜色一致。

**配色切换无效根因**：klinecharts 的 `setStyles` 深合并不保证所有蜡烛样式即时刷新。
**修复**：主题/配色变化时直接 `dispose` + `init` 重建图表实例（低频操作，代价可忽略），并修 dispose 参数为 DOM 元素（原传 Chart 对象可能误判）。

**验证**：go vet/单测过；tsc 构建过；后端回放继续推进（64x 从 13:54→13:57）。

### 4.13 持仓资产数据不会变（价格变动不广播账户）

用户反馈：持仓表格的浮盈/市值等数据不会随行情变化，看起来"死"的。

**根因**：`account_update` 事件只在**成交**或**订单更新**时广播（`EventPipeline.OnTrade/OnOrderUpdate` → `saveAccount`），**价格变动本身**（`UpdateLastPrice`）不触发账户广播，所以持仓浮盈/市值/总资产不会随行情更新——只有手动刷新或成交才变。

**修复**：在 main.go `OnQuote` 中增加节流账户广播（`publishAccountThrottled`，400ms 节流，避免每 tick 都推送导致前端卡顿）：价格变化时组装 `AccountPayload`（含最新价浮盈）并推给前端。

**验证**：WS 订阅确认 quote 到达时 account_update 同步推送，且持仓浮盈随行情变化（float_pnl -344.9 → -138.5 等）。

### 4.14 历史成交缺买卖方向 + 持仓为0不消失

用户反馈：历史成交表格没有买卖方向列；持仓为 0 后仍显示 qty=0 的行（如 600519 0股 成本1258.08）。

**根因**：
1. 成交流水表 `trades` 只有 `buy_order_id`/`sell_order_id`，无用户视角的买卖方向字段。撮合引擎 `Trade` 结构体也未携带主动方方向。
2. 账户快照 `Snapshot()` 过滤条件为 `Qty > 0 || FrozenQty > 0 || !RealizedPnl.IsZero()`，清仓后 RealizedPnl≠0 导致 qty=0 持仓仍返回。

**修复**：
1. `match.Trade` 增加 `TakerSide Side` 字段（主动方方向=用户成交方向），simFill/execute 两处成交生成点填充。
2. `TradeModel`/`trades` 表增加 `side` 列（VARCHAR(4)），落库转换 `tradeToModel` 填充，HTTP `GET /api/v1/trades` 返回 side。
3. `Snapshot()` 过滤改为 `Qty > 0 || FrozenQty > 0`，清仓后立即从持仓列表消失。
4. 前端 `Trade` 类型加 `side`，历史成交表格增加"方向"列（买入红Tag/卖出绿Tag）；持仓表格前端再过滤 `qty > 0` 兜底。
5. 历史数据无 side，migration `02_add_trade_side.sql` 默认填 'buy'，新成交正确记录。

**验证**：go vet/test 全过；trades API 返回 `side` 字段；服务重启后新成交方向正确。

## 五、遗留事项

- M4-增强 + 五次缺陷修复（4.10/4.11/4.12/4.13/4.14）已通过构建与联调验证，待提交。
- 进入 M5 Python 策略接入（订阅 md:* → 信号 → HTTP 下单）与离线回测（K线改从 MySQL 读取，与回放同源）。
- M6 联调验收：全链路稳定性跑通 6 个月回放、结果复现验证、文档收尾。