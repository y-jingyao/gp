-- 仿真交易平台 业务库初始化脚本
-- 对应 fa.md §4.3 数据模型

-- 防止客户端以 latin1 等错误字符集导入，导致中文二次编码
SET NAMES utf8mb4;

CREATE TABLE IF NOT EXISTS symbols (
    id          BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    code        VARCHAR(16)  NOT NULL COMMENT '标的代码，如 600519',
    name        VARCHAR(64)  NOT NULL COMMENT '标的名称',
    type        VARCHAR(16)  NOT NULL DEFAULT 'stock' COMMENT 'stock/index/etf',
    created_at  DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE KEY uk_symbols_code (code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='标的基础信息';

CREATE TABLE IF NOT EXISTS orders (
    id              BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    client_order_id VARCHAR(64)  NOT NULL COMMENT '客户端幂等单号',
    symbol          VARCHAR(16)  NOT NULL,
    side            VARCHAR(8)   NOT NULL COMMENT 'buy/sell',
    type            VARCHAR(8)   NOT NULL COMMENT 'limit/market',
    price           DECIMAL(12,3) NOT NULL DEFAULT 0 COMMENT '限价单价格，市价单为0',
    qty             INT UNSIGNED NOT NULL COMMENT '委托数量（股）',
    filled_qty      INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已成交数量',
    avg_price       DECIMAL(12,3) NOT NULL DEFAULT 0 COMMENT '成交均价',
    status          VARCHAR(20)  NOT NULL DEFAULT 'PENDING' COMMENT 'PENDING/PARTIAL_FILLED/FILLED/CANCELLED',
    source          VARCHAR(16)  NOT NULL DEFAULT 'user' COMMENT 'user/strategy',
    created_at      DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    updated_at      DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
    UNIQUE KEY uk_orders_client_id (client_order_id),
    KEY idx_orders_symbol_status (symbol, status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='订单记录';

CREATE TABLE IF NOT EXISTS trades (
    id            BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    trade_id      VARCHAR(64)  NOT NULL COMMENT '成交流水号',
    symbol        VARCHAR(16)  NOT NULL,
    side          VARCHAR(4)   NOT NULL COMMENT 'buy/sell 主动方(用户)买卖方向',
    buy_order_id  BIGINT UNSIGNED NOT NULL,
    sell_order_id BIGINT UNSIGNED NOT NULL,
    price         DECIMAL(12,3) NOT NULL,
    qty           INT UNSIGNED NOT NULL,
    liquidity     VARCHAR(8)   NOT NULL DEFAULT 'real' COMMENT 'real/sim 仿真对手盘标记',
    traded_at     DATETIME(3)  NOT NULL,
    created_at    DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    UNIQUE KEY uk_trades_trade_id (trade_id),
    KEY idx_trades_symbol_time (symbol, traded_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='成交流水';

CREATE TABLE IF NOT EXISTS accounts (
    id         BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    user_id    BIGINT UNSIGNED NOT NULL DEFAULT 1,
    available  DECIMAL(20,3)   NOT NULL DEFAULT 1000000.000 COMMENT '可用资金',
    frozen     DECIMAL(20,3)   NOT NULL DEFAULT 0 COMMENT '冻结资金',
    updated_at DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
    UNIQUE KEY uk_accounts_user (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='仿真资金账户';

CREATE TABLE IF NOT EXISTS positions (
    id            BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    account_id    BIGINT UNSIGNED NOT NULL,
    symbol        VARCHAR(16)     NOT NULL,
    qty           INT UNSIGNED    NOT NULL DEFAULT 0 COMMENT '持仓数量',
    avg_cost      DECIMAL(12,3)   NOT NULL DEFAULT 0 COMMENT '移动加权平均成本',
    realized_pnl  DECIMAL(20,3)   NOT NULL DEFAULT 0 COMMENT '已实现盈亏',
    updated_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
    UNIQUE KEY uk_positions_account_symbol (account_id, symbol)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='持仓';

CREATE TABLE IF NOT EXISTS replay_state (
    id           BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    state        VARCHAR(16)  NOT NULL DEFAULT 'IDLE' COMMENT 'IDLE/RUNNING/PAUSED/FINISHED',
    replay_time  DATETIME     NULL COMMENT '当前回放到的行情时间',
    speed        INT UNSIGNED NOT NULL DEFAULT 1,
    updated_at   DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='回放状态（单行）';

CREATE TABLE IF NOT EXISTS kline_bars (
    id       BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    symbol   VARCHAR(16)  NOT NULL COMMENT '标的代码',
    ts       DATETIME     NOT NULL COMMENT 'K线时间（Asia/Shanghai）',
    open     DECIMAL(12,3) NOT NULL,
    high     DECIMAL(12,3) NOT NULL,
    low      DECIMAL(12,3) NOT NULL,
    close    DECIMAL(12,3) NOT NULL,
    volume   INT UNSIGNED NOT NULL DEFAULT 0,
    UNIQUE KEY uk_kline_symbol_ts (symbol, ts),
    KEY idx_kline_ts (ts)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='历史1分钟K线（回放/回测统一数据源，源自CSV导入）';

-- 初始账户：单用户，100万仿真资金
INSERT INTO accounts (user_id, available, frozen)
SELECT 1, 1000000.000, 0
WHERE NOT EXISTS (SELECT 1 FROM accounts WHERE user_id = 1);

-- 初始回放状态行
INSERT INTO replay_state (id, state, speed)
SELECT 1, 'IDLE', 1
WHERE NOT EXISTS (SELECT 1 FROM replay_state WHERE id = 1);

-- 内置标的清单（与 fa.md §3.5 一致，全个股：baostock分钟级不支持指数/ETF）
INSERT INTO symbols (code, name, type) VALUES
    ('600519', '贵州茅台', 'stock'),
    ('000001', '平安银行', 'stock'),
    ('300750', '宁德时代', 'stock'),
    ('601318', '中国平安', 'stock'),
    ('002594', '比亚迪',   'stock')
ON DUPLICATE KEY UPDATE name = VALUES(name), type = VALUES(type);
