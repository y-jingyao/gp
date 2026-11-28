# 基于混合架构的仿真交易平台 详细设计方案

> 依据《xq.md 需求与总体要求》编写，覆盖总体架构、模块详细设计、数据模型、接口协议、部署与里程碑。
> 全项目仅运行于模拟环境，不涉及实盘交易、真实资金与真实交易通道。

## 一、总体架构设计

### 1.1 架构总览

```
┌─────────────────────────────────────────────────────────────────┐
│                        前端展示层 (React 18)                      │
│  K线区 │ 盘口深度 │ 下单区 │ 委托/成交/持仓 │ 隐藏回放控制台        │
└──────────────┬───────────────────────────────┬──────────────────┘
               │ HTTP (REST)                   │ WebSocket
               ▼                               ▼
┌─────────────────────────────────────────────────────────────────┐
│                   交易核心服务 trading-core (Go)                  │
│  ┌──────────┐ ┌──────────┐ ┌──────────┐ ┌────────────────────┐ │
│  │ 行情回放  │ │ 订单撮合  │ │ 账户资金  │ │ 接口网关(HTTP/WS)   │ │
│  │ Replay   │ │ Matching │ │ Account  │ │ Gateway            │ │
│  └────┬─────┘ └────┬─────┘ └────┬─────┘ └─────────┬──────────┘ │
│       │            │            │                 │            │
│       │      ┌─────▼────────────▼─────┐           │            │
│       └─────▶│ 事件总线 EventBus (内部) │◀──────────┘            │
│              └─────┬──────────┬───────┘                        │
└────────────────────┼──────────┼────────────────────────────────┘
                     │ Pub/Sub  │ Pub/Sub
              ┌──────▼──────────▼───────┐        ┌───────────────┐
              │      Redis 8.x          │        │   MySQL 9.x   │
              │ 行情/成交事件广播 + 缓存  │        │ 订单/成交/账户 │
              └──────▲──────────▲───────┘        └───────▲───────┘
                     │          │                         │
┌────────────────────┴──────────┴────────────────────────────────┐
│                策略分析服务 strategy-service (Python)             │
│  ┌────────────────────┐          ┌──────────────────────────┐  │
│  │ 在线策略引擎         │          │ 离线回测引擎               │  │
│  │ (订阅行情→信号→下单) │          │ (CSV→信号→模拟撮合→绩效)   │  │
│  └────────────────────┘          └──────────────────────────┘  │
│              共享：策略逻辑库 / 指标计算库 / 数据加载层            │
└─────────────────────────────────────────────────────────────────┘

        CSV 行情文件 (data/csv/<symbol>.csv) —— 回放与回测统一数据源
```

### 1.2 核心设计原则

1. **同源数据**：行情回放（Go）与离线回测（Python）读取同一份 CSV，保证在线/离线结果可对比、可复现。
2. **单标的串行撮合**：每个标的独立订单簿 + 独立撮合 goroutine，标的间完全隔离；同一标的内所有操作串行化，天然避免并发错乱。
3. **事件驱动解耦**：Go 内部用 channel 事件总线，跨服务用 Redis Pub/Sub，Python 策略与 Go 核心零直接依赖（仅通过 Redis + HTTP）。
4. **策略逻辑复用**：在线策略与离线回测共享同一份策略/指标代码，仅数据源与下单通道不同（依赖注入）。
5. **回放控制隔离**：回放控制接口走独立路由分组 + 管理密钥，前端普通视图不渲染入口。

### 1.3 技术栈确认（与需求一致）

| 层 | 技术 |
|---|---|
| 交易核心 | Go 1.27.1 + Gin + gorilla/websocket + go-redis + GORM + encoding/csv |
| 策略分析 | Python 3.12.14 + pandas + numpy + matplotlib + akshare + requests + redis-py |
| 存储/中间件 | Redis 8.x（消息总线+缓存）、MySQL 9.x（持久化）、CSV（行情源） |
| 前端 | React 18 + Vite + Ant Design + ECharts（深色主题） |

---

## 二、交易核心服务（Go）详细设计

### 2.1 项目结构

```
trading-core/
├── cmd/server/main.go          # 入口：加载配置、初始化依赖、启动HTTP/WS
├── config/config.yaml          # 端口、DB、Redis、CSV目录、回放默认参数
├── internal/
│   ├── replay/                 # 行情回放模块
│   │   ├── loader.go           # CSV加载与校验
│   │   ├── engine.go           # 回放引擎（时钟推进、倍速、暂停/重置）
│   │   └── progress.go         # 进度查询
│   ├── match/                  # 订单撮合模块
│   │   ├── orderbook.go        # 订单簿（买卖两侧价格档位）
│   │   ├── engine.go           # 撮合引擎（每标的一个worker）
│   │   └── types.go            # Order/Trade/OrderStatus 定义
│   ├── account/                # 账户资金模块
│   │   ├── service.go          # 冻结/清算/持仓更新
│   │   └── model.go            # Account/Position 结构
│   ├── bus/                    # 内部事件总线 + Redis桥接
│   │   ├── bus.go              # channel分发
│   │   └── redis_bridge.go     # 事件→Redis Pub；Redis→订阅者
│   ├── gateway/                # 对外接口
│   │   ├── http.go             # Gin路由
│   │   ├── ws.go               # WebSocket Hub（按标的分房间）
│   │   └── dto.go              # 请求/响应DTO
│   └── store/                  # 持久化
│       ├── mysql.go            # GORM模型与Repo
│       └── redis_cache.go      # 账户/订单簿快照缓存
├── api/                        # HTTP/WS 接口文档（OpenAPI片段）
└── go.mod
```

### 2.2 行情回放模块（replay）

**数据加载（loader）**
- CSV 规范：`time,open,high,low,close,volume`，时间为 `YYYY-MM-DD HH:MM:SS`（北京时间），按标的分文件：`data/csv/{symbol}.csv`。
- 启动加载：逐文件解析，校验字段完整性、时间严格递增、OHLC 合法性（high≥max(open,close)、low≤min(open,close)）、volume≥0；校验失败即拒绝加载并输出错误明细。
- 加载后按标的存为有序切片 `[]Bar`，并合并出全局时间轴（所有标的交易时间点的并集，升序去重）。

**回放引擎（engine）**
- 核心为一个全局**虚拟时钟**：从数据起始时间起，按全局时间轴逐分钟推进。
- 每个 tick：将所有标的中 `bar.time == currentTick` 的K线发布为 `QuoteEvent`（无该分钟数据的标的跳过，实现标的间推送隔离）。
- 倍速控制：`speed` ∈ {1, 2, 4, 8, 16, 32}，实际 sleep = `1000ms / speed`（虚拟1分钟对应的真实间隔）；暂停时挂起 tick goroutine；重置即回到起点并广播 `ReplayResetEvent`（下游清空K线/盘口状态）。
- 状态机：`IDLE → RUNNING ⇄ PAUSED → (FINISHED | 重置回 IDLE)`。
- 回放控制仅暴露于 `/admin/replay/*` 路由组，需 `X-Admin-Token` 头校验。

**并发模型**：单时钟 goroutine + `control chan`（接收 start/pause/resume/speed/reset 指令），无共享可变状态，免锁。

### 2.3 订单撮合模块（match）

**订单簿（orderbook）**
- 每标的一个 `OrderBook`：
  - 买侧（bids）：价格降序的有序价格档位，档内按时间先入先出（FIFO队列）。
  - 卖侧（asks）：价格升序，档内 FIFO。
  - 索引：`map[orderID]*Order` 支持 O(1) 撤单定位。
- 实现：价格档位用堆（或红黑树语义的有序结构），档内用链表队列；挂单量不大，工程上用「有序map + 双向链表」即可。

**撮合规则（连续竞价）**
- **限价单**：买入价 ≥ 卖一价即可成交，按「价格优先、时间优先」逐档吃单，直至完全成交或无可匹配对手盘，剩余量挂入买方盘口（卖出对称）。
- **市价单**：直接按对手盘最优价逐档成交，直至完全成交或对手盘耗尽；未成交部分**自动撤销**（简化为 IOC 语义，避免市价单残留盘口），并记录状态 `PARTIAL_CANCELLED` 或 `FILLED`。
- 成交价 = 对手盘挂单价（保护被动方价格）。
- 订单状态机：`PENDING → PARTIAL_FILLED → FILLED`，或 `→ CANCELLED`；市价单残余 → `CANCELLED`。

**串行化撮合（engine）**
- 每个标的一个撮合 worker goroutine，拥有独立 `cmd chan`（下单/撤单指令）与对该标的订单簿的独占所有权 —— **订单簿无任何锁**，一致性靠 actor 模型保证。
- 撮合产生的每笔成交生成 `TradeEvent`（成交流水号、买卖订单号、价格、数量、时间），同步送入：账户清算、MySQL 落库、事件总线广播。
- 每笔成交后增量维护盘口快照（买五/卖五档位聚合），广播 `DepthEvent`。

**兜底流动性（演示保障）**：为保证演示可成交，市价/对手盘枯竭时，以回放最新价为基准注入「仿真对手盘」（内置做市，价格偏离不超过 ±0.5%，量按订单量撮合）。该能力可配置开关，默认开启并在成交标记 `liquidity=sim`，便于区分。

### 2.4 账户资金管理模块（account）

- **单用户账户**（核心版）：`available`（可用）、`frozen`（冻结）、持仓表 `positions[symbol]`。
- **下单冻结**：
  - 买：冻结 `price × qty`（市价单按 `最新价 × 1.05 × qty` 上限冻结，成交后多退）。
  - 卖：冻结对应标的持仓数量（校验可卖数量）。
- **成交清算**（在撮合 worker 内同步调用，保证原子顺序）：
  - 买方：`frozen -= 冻结额`、`available -= (实际成交额-预扣差额)`、持仓 `qty += n`，成本按**移动加权平均**更新。
  - 卖方：`available += 成交额`、冻结持仓释放、`qty -= n`，实现盈亏计入已实现。
- **浮盈计算**：`position.float_pnl = (last_price - avg_cost) × qty`，随行情 tick 更新（读路径计算，不写库）。
- **一致性**：账户操作只由撮合 worker 与下单校验路径触发，内部用账户互斥锁（单账户粒度）；撤单即全额解冻未成交部分。
- 持久化：订单、成交逐笔写 MySQL；账户/持仓快照变更后写 MySQL 并刷新 Redis 缓存（读接口优先读缓存）。

### 2.5 内部事件总线与 Redis 桥（bus）

- 内部：`EventBus` 按 topic 分发到 channel（撮合→账户、回放→广播）。
- 桥接：所有对外事件统一序列化为 JSON（见 §4.2）发布到 Redis 频道；同时推送给本进程 WebSocket Hub。
- 事件类型：`quote`（K线）、`depth`（盘口）、`trade`（成交，含归属用户/策略标记）、`order_update`（订单状态变更）、`account_update`（账户快照变更）、`replay_status`（回放进度/状态）。

### 2.6 对外接口（gateway）

- **HTTP（Gin）**：业务路由 `/api/v1/*`；管理路由 `/admin/*`（回放控制，Token 鉴权）。统一响应封装 `{code, message, data}`。
- **WebSocket**：`/ws?symbols=600519,510300`，连接后按订阅标的分房间推送；服务端心跳 30s，断线自动清理订阅。
- 接口清单见 §4。

---

## 三、策略分析服务（Python）详细设计

### 3.1 项目结构

```
strategy-service/
├── config.yaml                 # Redis/Go服务地址、标的、策略参数
├── data_fetch/
│   └── fetch_kline.py          # akshare拉取1分钟K线→标准化CSV（数据准备脚本）
├── common/
│   ├── csv_loader.py           # 与Go同规范的CSV读取与校验
│   ├── indicators.py           # MA等技术指标（numpy向量化）
│   └── events.py               # 事件/订单数据结构（与Go的JSON协议对应）
├── strategy/
│   ├── base.py                 # Strategy 基类：on_bar() -> Signal
│   ├── dual_ma.py              # 双均线策略（核心版实现）
│   └── registry.py             # 策略注册表（插拔式扩展）
├── online/
│   ├── engine.py               # 在线引擎：Redis订阅→K线缓存→策略→HTTP下单
│   ├── trader.py               # requests封装Go下单/撤单/查询接口
│   └── logger.py               # 全流程交易日志（信号/下单/成交）
├── backtest/
│   ├── engine.py               # 离线回测：CSV→逐bar→策略→模拟撮合
│   ├── broker.py               # 模拟券商：手续费+滑点模型
│   ├── metrics.py              # 绩效指标计算
│   └── report.py               # matplotlib图表 + 结构化报告
└── main.py                     # CLI：fetch / online / backtest
```

### 3.2 策略设计（双均线，可插拔）

- **策略接口**：`Strategy.on_bar(symbol, bar, ctx) -> Signal | None`，`Signal` 含方向、数量、订单类型（默认限价，挂单价=收盘价）。
- **双均线策略**：快线上穿慢线 → 买入（满仓固定比例，如可用资金的 30%）；下穿 → 卖出（清仓该标的）。参数 `fast=5, slow=20` 可按标的在 config 中分别配置。
- **插拔扩展**：新策略继承 `Strategy` 并在 `registry` 注册即可，在线/回测引擎均通过注册表加载，不改引擎代码。
- **逻辑复用**：在线引擎与回测引擎调用同一 `Strategy` 实例逻辑，差异仅在：数据源（Redis事件 vs CSV迭代器）与下单通道（HTTP vs 模拟Broker）。

### 3.3 在线策略交易（online）

1. `redis-py` 订阅 `md:quote:{symbol}` 频道，维护各标的本地 `deque` K线序列（窗口长度 ≥ slow 周期）。
2. 每收到一根K线 → 计算指标 → 策略产出信号 → 幂等下单（client_order_id = `策略名+标的+bar时间`，重复信号去重）。
3. 订阅 `trade:{symbol}` 与 `account:update` 事件，同步本地持仓/盈亏镜像。
4. 日志：信号触发、下单请求/响应、成交回报全量落 `logs/strategy_{date}.log`（JSON行格式，便于追溯）。

### 3.4 离线回测（backtest）

- **撮合模拟**：信号在下一根 bar 开盘价成交（T+1 成交假设）；滑点 = 固定 bp（默认 2bp）× 方向；手续费 = 成交额 × 费率（默认万2.5，卖出另加印花税千0.5，参数可配）。
- **绩效指标**：累计收益率、年化收益率（按 252 交易日）、最大回撤、夏普比率（日频，无风险利率取 2%）、胜率（盈利笔数/总平仓笔数），另附盈亏比、交易次数。
- **图表**（matplotlib，保存 PNG + 报告中嵌入）：
  1. 净值曲线（策略 vs 标的买入持有基准）；
  2. 回撤曲线；
  3. K线 + 买卖点标记图。
- **对比能力**：CLI 支持 `--params fast=5,slow=20 fast=10,slow=30` 多组参数与 `--symbols` 多标的批量回测，输出横向对比表（DataFrame → CSV/Markdown）。
- **报告**：`output/report_{strategy}_{symbol}_{ts}/` 下生成 `report.md`（指标表+结论）+ 图表 PNG + 逐笔成交明细 CSV。

### 3.5 数据获取脚本（fetch_kline）

- **实际数据链路（已实现，较原方案调整）**：免费公开源均不提供 6 个月跨度 1 分钟 A 股 K 线（东财/新浪 1 分钟仅近 5 个交易日、5 分钟仅近 1 个月；tushare 分钟级需付费积分；baostock 分钟级不支持指数/ETF）。故采用 **baostock 5 分钟真实前复权 K 线 + 固定种子确定性拆分为 1 分钟 K 线**：走势轮廓、OHLC 包络、成交量总量全部来自真实数据，分钟级路径为可复现仿真填充（同一输入永远同一输出，满足结果可复现要求）。akshare 保留为备用/核对数据源。
- 拆分约束：第 1 根 open=原 O、第 5 根 close=原 C、全体 high/low 不突破原 H/L、成交量之和=原 V；种子由 `md5(code+time)` 派生。
- 标准化：列名映射、时间格式统一（`YYYY-MM-DD HH:MM:SS`）、交易日完整性校验（125 交易日 × 240 分钟）、输出至 `data/csv/{symbol}.csv`（与 Go 回放共用目录）。
- 内置标的清单（5 只个股）：`600519`（贵州茅台）、`000001`（平安银行）、`300750`（宁德时代）、`601318`（中国平安）、`002594`（比亚迪）。
- 用法：`python strategy-service/data_fetch/fetch_kline.py [--start 2026-05-28 --end 2026-11-27] [--symbols ...]`，内置校验与 Go 加载规范一致。

---

## 四、接口与协议设计

### 4.1 HTTP 接口（Go 交易核心）

统一前缀 `/api/v1`，响应体 `{"code":0,"message":"ok","data":...}`，非 0 code 即业务错误。

**交易业务**

| 方法 | 路径 | 说明 | 关键入参 | 返回 |
|---|---|---|---|---|
| POST | `/orders` | 提交订单 | `symbol, side(buy/sell), type(limit/market), price?, qty, client_order_id?` | `order_id, status` |
| DELETE | `/orders/{order_id}` | 撤销订单 | — | `status` |
| GET | `/orders?symbol=&status=` | 订单查询 | — | 订单列表 |
| GET | `/trades?symbol=` | 成交流水查询 | — | 成交列表 |
| GET | `/account` | 账户总览 | — | `available, frozen, total_asset, positions[]` |
| GET | `/symbols` | 标的列表 | — | 标的代码/名称 |
| GET | `/depth?symbol=` | 盘口快照（买五卖五） | — | `bids[5], asks[5]` |
| GET | `/klines?symbol=&limit=` | 当前已回放K线 | — | `bars[]` |

**回放管理（`/admin`，需 `X-Admin-Token`）**

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/admin/replay/start` | 启动回放 `{speed}` |
| POST | `/admin/replay/pause` / `/resume` | 暂停/继续 |
| POST | `/admin/replay/speed` | 调倍速 `{speed}` |
| POST | `/admin/replay/reset` | 重置到起点 |
| GET | `/admin/replay/status` | 当前进度：`state, current_time, progress_pct, speed` |

**校验规则**：qty>0 且为 100 的整数倍（A股手）；限价单 price>0；买入冻结校验余额、卖出校验可卖持仓；client_order_id 幂等去重。

### 4.2 消息协议（Redis Pub/Sub + WebSocket 同构 JSON）

| 频道 | 事件 | 载荷 |
|---|---|---|
| `md:quote:{symbol}` | 行情K线 | `{type:"quote", symbol, time, open, high, low, close, volume}` |
| `md:depth:{symbol}` | 盘口深度 | `{type:"depth", symbol, time, bids:[[p,q]..5], asks:[[p,q]..5]}` |
| `md:trade:{symbol}` | 成交回报 | `{type:"trade", symbol, trade_id, buy_order_id, sell_order_id, price, qty, time, liquidity}` |
| `md:order:{symbol}` | 订单状态 | `{type:"order_update", order_id, client_order_id, status, filled_qty, avg_price}` |
| `account:update` | 账户变更 | `{type:"account_update", available, frozen, positions[]}` |
| `replay:status` | 回放状态 | `{type:"replay_status", state, current_time, progress_pct, speed}` |

前端 WebSocket 推送与 Redis 载荷同构，直接透传。

### 4.3 MySQL 数据模型（GORM）

```text
symbols        : id, code(uk), name, type(stock/index/etf)
orders         : id(uk, 雪花/自增), client_order_id(uk索引), symbol, side, type,
                 price, qty, filled_qty, avg_price, status, source(user/strategy),
                 created_at, updated_at
trades         : id, trade_id(uk), symbol, buy_order_id, sell_order_id,
                 price, qty, liquidity(real/sim), traded_at
accounts       : id, user_id(默认1), available, frozen, updated_at
positions      : id, account_id, symbol, qty, avg_cost, realized_pnl, updated_at,
                 uk(account_id, symbol)
replay_state   : id, state, replay_time, speed, updated_at  (单行，恢复用；current_time 为 MySQL 保留字故改名)
```

索引：`orders(symbol,status)`、`orders(client_order_id)`、`trades(symbol,traded_at)`。

---

## 五、前端详细设计（React）

### 5.1 布局（深色主题，参考欧易）

```
┌────────────────────────────────────────────────────────────┐
│ 顶栏：Logo │ 标的切换Tab(3-5只) │ 账户总资产/可用/浮盈 │ ⚙回放 │
├───────────────────────────────────────┬────────────────────┤
│  K线区：ECharts 蜡烛图 + 成交量副图      │ 盘口深度：          │
│  (周期切换 1m/5m/15m，前端聚合)         │  卖5..卖1(红)      │
│                                       │  最新价/涨跌        │
│                                       │  买1..买5(绿)      │
│                                       ├────────────────────┤
│                                       │ 下单区：买/卖Tab    │
│                                       │ 限价/市价 │价格数量 │
│                                       │ 仓位比例快捷 │ 下单  │
├───────────────────────────────────────┴────────────────────┤
│ 数据列表：当前委托 │ 历史成交 │ 持仓资产  (AntD Table, WS刷新) │
└────────────────────────────────────────────────────────────┘
回放控制台：点击⚙弹出抽屉（启停/倍速/重置/进度条），普通视图隐藏
```

### 5.2 前端工程结构

```
web/
├── src/
│   ├── api/            # axios封装 + ws客户端（自动重连、按symbol订阅）
│   ├── store/          # zustand：行情/盘口/账户/订单 分片store
│   ├── components/
│   │   ├── SymbolTabs.tsx
│   │   ├── KlineChart.tsx      # ECharts candles + volume
│   │   ├── DepthPanel.tsx      # 五档 + 深度占比条
│   │   ├── OrderForm.tsx       # 下单表单（校验+仓位比例）
│   │   ├── OrderTables.tsx     # 委托/成交/持仓 Tabs
│   │   └── ReplayConsole.tsx   # 隐藏式回放控制抽屉
│   ├── pages/Terminal.tsx
│   └── theme/          # AntD dark token 定制
└── vite.config.ts      # 代理 /api、/admin、/ws 到 Go 服务
```

### 5.3 关键交互逻辑

- **数据流**：首屏 HTTP 拉快照（klines/depth/account/orders）→ WebSocket 增量更新；标的切换 = 重发订阅 + 重拉快照。
- **K线周期**：回放推送固定 1m，5m/15m 由前端聚合（保证回放源单一）。
- **下单反馈**：提交后乐观写入「当前委托」（状态 PENDING），以 `order_update` WS 事件为最终状态；失败 toast。
- **回放联动**：`replay_status` 事件驱动顶栏进度与「仿真时间」显示；重置时前端清空K线/盘口/列表并重新拉快照。
- **主题**：背景 `#0d1117` 系，涨红跌绿（A股习惯），AntD `darkAlgorithm` + 自定义 token。

---

## 六、关键流程时序

### 6.1 在线交易主链路

```
回放引擎(tick) ──quote──▶ Redis ──┬─▶ WS ──▶ 前端K线/盘口刷新
                                  └─▶ Python策略引擎 ──signal──▶ HTTP下单
用户前端 ──HTTP下单──▶ Gateway ──校验+冻结──▶ 撮合worker(symbol串行)
撮合worker ──成交──▶ ①账户清算 ②MySQL落库 ③Redis广播trade/order/account
                                          └──▶ 前端列表/资产刷新 + 策略镜像更新
```

### 6.2 离线回测链路

```
fetch_kline.py(akshare) ─▶ data/csv/{symbol}.csv ─▶ Go回放加载(同源)
                                                  └▶ backtest.engine 逐bar
                                                     └▶ Strategy.on_bar(同逻辑)
                                                        └▶ broker(手续费+滑点)
                                                           └▶ metrics + report
```

### 6.3 在线 vs 离线对比

同一标的、同一策略参数：导出在线成交流水（MySQL trades）与离线回测逐笔明细，按时间对齐比较成交价/量与净值终点差异（预期差异来源：滑点模型、部分成交、仿真对手盘），产出对比结论写入回测报告。

---

## 七、非功能性设计落实

| 要求 | 落实措施 |
|---|---|
| 并发一致性 | 每标的 actor 撮合（订单簿无锁）；账户单锁；清算在撮合worker内同步完成 |
| 结果可复现 | 固定CSV + 固定参数 + 固定种子（仿真对手盘用确定性伪随机，seed写配置）；回测纯函数式 |
| 模块扩展性 | 策略注册表插拔；订单类型在撮合器内枚举扩展；新标的=加CSV+symbols表记录 |
| 运行稳定性 | 全链路无共享可变状态跨goroutine（除账户锁）；WS断线重连；回放可暂停续跑；MySQL逐笔落库可追溯 |
| 演示友好性 | 前端六区一屏展示全链路；回放倍速加速行情演化；仿真对手盘保证下单即成交 |

---

## 八、部署与运行方案

**本地一体化（课程演示）**：`docker-compose.yml` 编排：

```
services:
  mysql:    image mysql:9, 卷持久化, 初始化脚本建表
  redis:    image redis:8
  trading-core:  Go构建, 端口 8080, 挂载 data/csv
  strategy:      Python构建, online模式, 依赖 redis+trading-core
  web:           Vite build → nginx, 端口 3000, 反代 8080
```

开发模式：MySQL/Redis 用 compose，Go `go run`、Python `python main.py online`、前端 `vite dev`（代理直连 8080）。

**运行顺序**：① compose 起中间件 → ② 执行数据脚本生成 CSV → ③ 起 Go（自动加载CSV、建表迁移）→ ④ 起前端 → ⑤（可选）起在线策略 → ⑥ 回放控制台启动行情。

---

## 九、里程碑与交付物

| 阶段 | 内容 | 交付物 |
|---|---|---|
| M1 数据与骨架 | akshare 数据脚本、标准化CSV、compose 中间件、Go 工程骨架+加载校验 | 数据文件、可启动空服务 |
| M2 交易核心 | 订单簿+撮合、账户清算、MySQL落库、HTTP接口 | 接口可单测下单/撤单/查询 |
| M3 回放与推送 | 回放引擎（倍速/暂停/重置）、Redis桥、WebSocket | 行情可回放并推送 |
| M4 前端 | 六区布局、K线/盘口/下单/列表、回放控制台 | 可视化终端全链路可用 |
| M5 策略与回测 | 双均线策略、在线引擎、回测引擎、绩效与报告、在线/离线对比 | 策略自动交易 + 回测报告 |
| M6 联调验收 | 全链路稳定性跑通6个月回放、结果复现验证、文档收尾 | 答辩演示就绪 |

**验收标准（对应需求）**：3-5只标的6个月1分钟回放完整跑完无错乱；限价/市价单、部分成交、撤单行为正确；资金/持仓终态对账平衡；在线与离线同参结果可对齐分析；回测报告含全部规定指标与三类图表。
