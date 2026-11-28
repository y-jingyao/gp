# 项目约定（AGENTS.md）

本文件由 Kilo 自动加载，所有开发会话须遵守以下约定。

## 项目简介

- **仿真交易平台**（全模拟环境，无实盘/真实资金/真实通道）：
  - Go 交易核心（撮合+账户+回放+事件总线，端口 8080）
  - Python 策略服务（在线策略 + 离线回测）
  - React 前端（K线/盘口/下单/持仓/回放控制台）
  - MySQL 持久化 + Redis 事件总线（Pub/Sub）
- 需求见 `xq.md`，详细设计见 `fa.md`，开发记录见 `jl.md`。

## 开发记录 jl.md（强制）

- **每次开发完成、提交前，必须更新项目根目录 `jl.md`**，记录本次开发中的：
  - 关键决策及理由
  - 遇到的问题与修复方案
  - 验证方式与结果
- jl.md 已建立，持续追加/更新对应章节，保持与当前进度一致。
- 只有先更新 jl.md，才能提交 commit。

## 环境与启动

- 工具链：Go 1.27.1、Python 3.12.14（venv 在 `.venv`）、Docker 29.8.1。
- 依赖：MySQL `simtrade:simtrade123@127.0.0.1:3306/simtrade`、Redis `127.0.0.1:6379`（docker-compose，容器 `simtrade-mysql`/`simtrade-redis`）。
- 启动交易核心：
  ```bash
  cd trading-core
  go run ./cmd/server -config config/config.yaml   # 端口 8080
  ```
- 数据抓取：`cd strategy-service && ../.venv/bin/python data_fetch/fetch_kline.py`。
- 管理接口 Token：`dev-admin-token`（请求头 `X-Admin-Token`）；生产必须用环境变量覆盖，禁止硬编码密钥入库。
- 行情数据位于 `data/csv/{code}.csv`（`time,open,high,low,close,volume`）。

## 提交约定

- 每实现一个功能（或修复一个 bug）提交一次 git。
- 提交前检查：`git status`、`git diff`、`git log --oneline -10`，只暂存本次意图内的文件；不提交 secrets。
- 提交信息风格：`feat(模块): 简述` / `fix(模块): 简述` / `docs(模块): 简述`。

## 验证要求

- Go 改动：提交前运行 `cd trading-core && go vet ./... && go test ./...`，必须全过。
- Python 改动：通过对应脚本或 pytest 验证，注意 `pandas==2.2.3`、`numpy<2.3` 与 baostock 兼容约束。
- 集成改动：用 `docker exec simtrade-redis redis-cli monitor` / `psubscribe` 验证 Redis 事件；订阅与触发必须在同一时间窗口进行（否则会误判"无事件"）。

## 已知技术要点（避坑）

- MySQL 9 保留字：`current_time` 不可用作表字段名，已用 `replay_time`。
- 自成交清算必须「先卖后买」，防止 AvgCost 污染。
- `Source=="sim"` 的仿真对手盘订单跳过账户清算。
- 回放倍速：控制循环用 `timer.Reset(baseTick/speed)`，倍速调节即时生效。
- Redis 仅作事件总线（Pub/Sub），不存业务 key；回放暂停时 keyspace 为空属正常现象。