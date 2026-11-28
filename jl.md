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
| M4 | React 前端（六区一屏 + WS 实时推送） | 待提交 | ✅ 代码完成 |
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

## 五、遗留事项

- M4 前端已通过构建与 WS/下单联调验证，待提交。
- 进入 M5 Python 策略接入（订阅 md:* → 信号 → HTTP 下单）与离线回测（复用同一份 CSV）。
- M6 联调验收：全链路稳定性跑通 6 个月回放、结果复现验证、文档收尾。