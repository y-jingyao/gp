-- 02_add_trade_side.sql
-- 为成交流水表添加主动方买卖方向字段
-- 用户视角：买单主动吃单→buy，卖单主动吃单→sell

ALTER TABLE trades
    ADD COLUMN side VARCHAR(4) NOT NULL DEFAULT 'buy' COMMENT 'buy/sell 主动方(用户)买卖方向' AFTER symbol;

-- 历史数据无法回溯真实方向，默认buy；新成交将正确记录
