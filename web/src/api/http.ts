import axios from 'axios'
import type {
  AccountSnapshot,
  DepthSnapshot,
  Order,
  OrderStatus,
  SymbolInfo,
  Trade,
} from '../types'

const http = axios.create({ baseURL: '', timeout: 15000 })

export interface SubmitOrderParams {
  symbol: string
  side: 'buy' | 'sell'
  type: 'limit' | 'market'
  price?: string
  qty: number
  client_order_id?: string
}

export async function fetchSymbols(): Promise<SymbolInfo[]> {
  const { data } = await http.get('/api/v1/symbols')
  return data.data as SymbolInfo[]
}

export async function fetchAccount(): Promise<AccountSnapshot> {
  const { data } = await http.get('/api/v1/account')
  return data.data as AccountSnapshot
}

export async function fetchDepth(symbol: string): Promise<DepthSnapshot> {
  const { data } = await http.get('/api/v1/depth', { params: { symbol, n: 5 } })
  return data.data as DepthSnapshot
}

export async function fetchOrders(symbol?: string, status?: OrderStatus): Promise<Order[]> {
  const { data } = await http.get('/api/v1/orders', {
    params: { symbol, status: status ?? '', limit: 100 },
  })
  return data.data as Order[]
}

export async function fetchTrades(symbol?: string): Promise<Trade[]> {
  const { data } = await http.get('/api/v1/trades', { params: { symbol, limit: 100 } })
  return data.data as Trade[]
}

export async function submitOrder(p: SubmitOrderParams): Promise<Order> {
  const { data } = await http.post('/api/v1/orders', {
    symbol: p.symbol,
    side: p.side,
    type: p.type,
    price: p.type === 'limit' ? p.price : undefined,
    qty: p.qty,
    client_order_id: p.client_order_id,
    source: 'user',
  })
  if (data.code !== 0) {
    throw new Error(data.message || '下单失败')
  }
  return data.data as Order
}

export async function cancelOrder(orderId: number, symbol: string): Promise<Order> {
  const { data } = await http.delete(`/api/v1/orders/${orderId}`, { params: { symbol } })
  if (data.code !== 0) {
    throw new Error(data.message || '撤单失败')
  }
  return data.data as Order
}