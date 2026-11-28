// 与 trading-core 事件/接口契约对齐的类型定义（fa.md §4.1/§4.2）
// 注意：数值字段后端统一为 decimal 字符串，避免浮点精度问题。

export type Side = 'buy' | 'sell'
export type OrderType = 'limit' | 'market'
export type OrderStatus = 'PENDING' | 'PARTIAL_FILLED' | 'FILLED' | 'CANCELLED'

export interface SymbolInfo {
  code: string
  name: string
  type: string
}

export interface Order {
  order_id: number
  client_order_id: string
  symbol: string
  side: Side
  type: OrderType
  price: string
  qty: number
  filled_qty: number
  avg_price: string
  status: OrderStatus
  source?: string
  created_at?: string
}

export interface Trade {
  trade_id: string
  symbol: string
  side: Side
  price: string
  qty: number
  buy_order_id: number
  sell_order_id: number
  liquidity: string
  traded_at: string
}

export interface Position {
  symbol: string
  qty: number
  available_qty: number
  avg_cost: string
  last_price: string
  float_pnl: string
  realized_pnl: string
  market_value: string
}

export interface AccountSnapshot {
  available: string
  frozen: string
  market_value: string
  total_asset: string
  positions: Position[]
}

export type DepthEntry = [string, number]

export interface DepthSnapshot {
  symbol: string
  bids: DepthEntry[]
  asks: DepthEntry[]
}

export interface Bar {
  time: string
  open: string
  high: string
  low: string
  close: string
  volume: number
}

// ---------------- WS 事件（fa.md §4.2，与 Redis 同构） ----------------

export interface QuoteEvent {
  type: 'quote'
  symbol: string
  time: string
  open: string
  high: string
  low: string
  close: string
  volume: number
}

export interface DepthEvent {
  type: 'depth'
  symbol: string
  time: string
  bids: DepthEntry[]
  asks: DepthEntry[]
}

export interface TradeEvent {
  type: 'trade'
  symbol: string
  trade_id: string
  buy_order_id: number
  sell_order_id: number
  price: string
  qty: number
  liquidity: string
  time: string
}

export interface OrderEvent {
  type: 'order_update'
  symbol: string
  order_id: number
  client_order_id: string
  status: OrderStatus
  filled_qty: number
  avg_price: string
}

export interface AccountEvent {
  type: 'account_update'
  data: AccountSnapshot
}

export interface ReplayEvent {
  type: 'replay_status'
  state: 'IDLE' | 'RUNNING' | 'PAUSED' | 'FINISHED'
  current_time: string
  progress_pct: number
  speed: number
  total_minutes: number
}

export type WSMessage = QuoteEvent | DepthEvent | TradeEvent | OrderEvent | AccountEvent | ReplayEvent

// ---------------- 回放控制 ----------------

export interface ReplayProgress {
  state: 'IDLE' | 'RUNNING' | 'PAUSED' | 'FINISHED'
  current_time: string
  progress_pct: number
  speed: number
  total_minutes: number
}