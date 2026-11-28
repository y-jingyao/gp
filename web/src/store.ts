import { create } from 'zustand'
import type {
  AccountEvent,
  AccountSnapshot,
  Bar,
  DepthEntry,
  DepthEvent,
  Order,
  QuoteEvent,
  ReplayEvent,
  SymbolInfo,
  Trade,
  TradeEvent,
} from './types'
import { fetchAccount, fetchDepth, fetchOrders, fetchTrades } from './api/http'

// ==================== 行情 store ====================

interface MarketState {
  symbols: SymbolInfo[]
  activeSymbol: string
  lastPrice: Record<string, string>
  prevClose: Record<string, string>
  bars: Record<string, Bar[]> // key: symbol@period
  depths: Record<string, DepthEntry[][]> // key: symbol -> [bids, asks]
  trades: Record<string, TradeEvent[]> // symbol -> recent trades
  period: string
  setSymbols: (s: SymbolInfo[]) => void
  setActive: (s: string) => void
  setPeriod: (p: string) => void
  appendBar: (q: QuoteEvent, period: string) => void
  appendBars: (qs: QuoteEvent[], period: string) => void
  setDepth: (d: DepthEvent) => void
  appendTrade: (t: TradeEvent) => void
  loadDepth: (symbol: string) => Promise<void>
}

export const useMarket = create<MarketState>((set, get) => ({
  symbols: [],
  activeSymbol: '',
  lastPrice: {},
  prevClose: {},
  bars: {},
  depths: {},
  trades: {},
  period: '1m',
  setSymbols: (symbols) => set({ symbols, activeSymbol: get().activeSymbol || symbols[0]?.code || '' }),
  setActive: (symbol) => set({ activeSymbol: symbol }),
  setPeriod: (period) => set({ period }),
  appendBar: (q, period) => {
    set((st) => {
      const key = `${q.symbol}@${period}`
      const bars = st.bars[key] ? [...st.bars[key]] : []
      // 1m 直接追加；5m/15m 聚合逻辑在组件内做，这里只存 1m
      if (period === '1m') {
        const bar: Bar = {
          time: q.time,
          open: q.open,
          high: q.high,
          low: q.low,
          close: q.close,
          volume: q.volume,
        }
        const last = bars[bars.length - 1]
        if (last && last.time === bar.time) {
          // 同分钟更新（seek/修正：替换末根）
          bars[bars.length - 1] = bar
        } else if (last && bar.time < last.time) {
          // 时间回退（seek 倒退）：丢弃旧K线，从新时间点重建
          bars.length = 0
          bars.push(bar)
        } else {
          bars.push(bar)
          if (bars.length > 2000) bars.shift() // 内存上限
        }
      }
      return {
        ...st,
        bars: { ...st.bars, [key]: bars },
        lastPrice: { ...st.lastPrice, [q.symbol]: q.close },
      }
    })
  },
  appendBars: (qs, period) => {
    if (qs.length === 0) return
    if (period !== '1m') return
    set((st) => {
      const sym = qs[0].symbol
      const key = `${sym}@1m`
      const bars = st.bars[key] ? [...st.bars[key]] : []
      for (const q of qs) {
        const bar: Bar = {
          time: q.time,
          open: q.open,
          high: q.high,
          low: q.low,
          close: q.close,
          volume: q.volume,
        }
        const last = bars[bars.length - 1]
        if (last && last.time === bar.time) {
          bars[bars.length - 1] = bar
        } else if (last && bar.time < last.time) {
          bars.length = 0
          bars.push(bar)
        } else {
          bars.push(bar)
          if (bars.length > 2000) bars.shift()
        }
      }
      return {
        ...st,
        bars: { ...st.bars, [key]: bars },
        lastPrice: { ...st.lastPrice, [sym]: qs[qs.length - 1].close },
      }
    })
  },
  setDepth: (d) => {
    set((st) => ({
      depths: { ...st.depths, [d.symbol]: [d.bids, d.asks] },
    }))
  },
  appendTrade: (t) => {
    set((st) => ({
      trades: { ...st.trades, [t.symbol]: [t, ...(st.trades[t.symbol] || [])].slice(0, 50) },
    }))
  },
  loadDepth: async (symbol) => {
    try {
      const d = await fetchDepth(symbol)
      set((st) => ({ depths: { ...st.depths, [symbol]: [d.bids, d.asks] } }))
    } catch {
      // 盘口加载失败忽略
    }
  },
}))

// ==================== 账户 store ====================

interface AccountState {
  account: AccountSnapshot | null
  orders: Order[]
  trades: Trade[]
  setAccount: (a: AccountSnapshot) => void
  setOrders: (o: Order[]) => void
  setTrades: (t: Trade[]) => void
  refreshOrders: () => Promise<void>
  refreshTrades: () => Promise<void>
  load: () => Promise<void>
}

export const useAccount = create<AccountState>((set) => ({
  account: null,
  orders: [],
  trades: [],
  setAccount: (account) => set({ account }),
  setOrders: (orders) => set({ orders }),
  setTrades: (trades) => set({ trades }),
  refreshOrders: async () => {
    const orders = await fetchOrders()
    set({ orders })
  },
  refreshTrades: async () => {
    const trades = await fetchTrades()
    set({ trades })
  },
  load: async () => {
    const [account, orders, trades] = await Promise.all([
      fetchAccount(),
      fetchOrders(),
      fetchTrades(),
    ])
    set({ account, orders, trades })
  },
}))

// ==================== 回放 store ====================

interface ReplayState {
  progress: ReplayEvent | null
  setProgress: (p: ReplayEvent) => void
}

export const useReplay = create<ReplayState>((set) => ({
  progress: null,
  setProgress: (p) => set({ progress: p }),
}))

// ==================== UI 偏好 store（主题/配色） ====================

export type ThemeMode = 'dark' | 'light'
export type UpDownStyle = 'cn' | 'intl' // cn=红涨绿跌(默认)，intl=绿涨红跌

const COLORS: Record<UpDownStyle, { up: string; down: string }> = {
  cn: { up: '#f23645', down: '#089981' },
  intl: { up: '#089981', down: '#f23645' },
}

interface UIPrefsState {
  theme: ThemeMode
  upDown: UpDownStyle
  upColor: string
  downColor: string
  setTheme: (t: ThemeMode) => void
  setUpDown: (s: UpDownStyle) => void
}

export const useUI = create<UIPrefsState>((set) => ({
  theme: 'dark',
  upDown: 'cn',
  upColor: COLORS.cn.up,
  downColor: COLORS.cn.down,
  setTheme: (theme) => set({ theme }),
  setUpDown: (upDown) => set({ upDown, ...COLORS[upDown] }),
}))

// ==================== 事件分发 ====================

// quote 事件节流：100ms 合并一批，64x 回放时避免每 tick 触发一次重绘（降低 CPU）
// 每个 symbol 按顺序存数组，flush 时逐根追加（保留分钟连续性，防丢根）
const quoteBuffer: Record<string, QuoteEvent[]> = {}
let quoteFlushTimer: ReturnType<typeof setTimeout> | null = null
const QUOTE_FLUSH_MS = 120

function flushQuotes() {
  quoteFlushTimer = null
  const batch = { ...quoteBuffer }
  for (const k in quoteBuffer) delete quoteBuffer[k]
  const symbols = Object.keys(batch)
  if (symbols.length === 0) return
  for (const sym of symbols) {
    useMarket.getState().appendBars(batch[sym], '1m')
  }
}

export function dispatchEvent(msg: any) {
  switch (msg.type) {
    case 'quote': {
      const q = msg as QuoteEvent
      ;(quoteBuffer[q.symbol] ||= []).push(q)
      if (!quoteFlushTimer) {
        quoteFlushTimer = setTimeout(flushQuotes, QUOTE_FLUSH_MS)
      }
      break
    }
    case 'depth': {
      useMarket.getState().setDepth(msg as DepthEvent)
      break
    }
    case 'trade': {
      useMarket.getState().appendTrade(msg as TradeEvent)
      break
    }
    case 'order_update': {
      // 事件负载不含全字段，重新拉取订单列表保证一致
      useAccount.getState().refreshOrders()
      break
    }
    case 'account_update': {
      useAccount.getState().setAccount((msg as AccountEvent).data)
      break
    }
    case 'replay_status': {
      useReplay.getState().setProgress(msg as ReplayEvent)
      break
    }
  }
}

// 初始化账户数据（应用启动时拉一次快照）
export function bootstrap() {
  useAccount.getState().load()
}