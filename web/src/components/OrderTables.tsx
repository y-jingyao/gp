import { useEffect } from 'react'
import { Table, Tabs, Button, Tag, message } from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { useAccount } from '../store'
import { cancelOrder } from '../api/http'
import type { Order, Trade, Side } from '../types'

const fmt = (s: string | number | undefined, digits = 2) => {
  if (s === undefined || s === null || s === '') return '--'
  const n = parseFloat(String(s))
  return Number.isFinite(n) ? n.toFixed(digits) : '--'
}

const statusColor: Record<string, string> = {
  PENDING: 'gold',
  PARTIAL_FILLED: 'blue',
  FILLED: 'green',
  CANCELLED: 'default',
}

export default function OrderTables() {
  const orders = useAccount((s) => s.orders)
  const trades = useAccount((s) => s.trades)
  const account = useAccount((s) => s.account)
  const setSt = useAccount.getState

  useEffect(() => {
    setSt().refreshOrders()
    setSt().refreshTrades()
    // 30s 轮询补充（WS 断开时保底）
    const t = setInterval(() => {
      setSt().refreshOrders()
      setSt().refreshTrades()
    }, 30000)
    return () => clearInterval(t)
  }, [])

  const orderCols: ColumnsType<Order> = [
    { title: '时间', dataIndex: 'created_at', width: 150, render: (v: string) => (v ? v.slice(11, 19) : '--') },
    { title: '标的', dataIndex: 'symbol', width: 70 },
    {
      title: '方向',
      dataIndex: 'side',
      width: 60,
      render: (v: string) => (
        <span style={{ color: v === 'buy' ? '#f23645' : '#089981' }}>{v === 'buy' ? '买' : '卖'}</span>
      ),
    },
    { title: '类型', dataIndex: 'type', width: 60, render: (v: string) => (v === 'limit' ? '限价' : '市价') },
    { title: '价格', dataIndex: 'price', width: 90, render: (v: string) => fmt(v) },
    { title: '数量', dataIndex: 'qty', width: 80 },
    { title: '已成交', dataIndex: 'filled_qty', width: 80 },
    { title: '均价', dataIndex: 'avg_price', width: 90, render: (v: string) => fmt(v) },
    {
      title: '状态',
      dataIndex: 'status',
      width: 110,
      render: (v: string) => <Tag color={statusColor[v] || 'default'}>{v}</Tag>,
    },
    {
      title: '操作',
      width: 70,
      render: (_, row) =>
        row.status === 'PENDING' || row.status === 'PARTIAL_FILLED' ? (
          <Button
            size="small"
            danger
            onClick={async () => {
              try {
                await cancelOrder(row.order_id, row.symbol)
                message.success('已撤单')
                setSt().load()
              } catch (e: any) {
                message.error(e?.message || '撤单失败')
              }
            }}
          >
            撤单
          </Button>
        ) : (
          '--'
        ),
    },
  ]

  const tradeCols: ColumnsType<Trade> = [
    { title: '时间', dataIndex: 'traded_at', width: 150, render: (v: string) => (v ? v.slice(11, 19) : '--') },
    { title: '标的', dataIndex: 'symbol', width: 70 },
    {
      title: '方向',
      dataIndex: 'side',
      width: 60,
      render: (v: Side) =>
        v === 'buy' ? <Tag color="red">买入</Tag> : <Tag color="green">卖出</Tag>,
    },
    { title: '价格', dataIndex: 'price', width: 90, render: (v: string) => fmt(v) },
    { title: '数量', dataIndex: 'qty', width: 80 },
    {
      title: '流动性',
      dataIndex: 'liquidity',
      width: 80,
      render: (v: string) => (v === 'sim' ? <Tag color="purple">仿真</Tag> : <Tag>真实</Tag>),
    },
  ]

  const posCols: ColumnsType<NonNullable<typeof account>['positions'][number]> = [
    { title: '标的', dataIndex: 'symbol', width: 70 },
    { title: '数量', dataIndex: 'qty', width: 70 },
    { title: '可卖', dataIndex: 'available_qty', width: 70 },
    { title: '成本', dataIndex: 'avg_cost', width: 90, render: (v: string) => fmt(v) },
    { title: '现价', dataIndex: 'last_price', width: 90, render: (v: string) => fmt(v) },
    {
      title: '浮动盈亏',
      dataIndex: 'float_pnl',
      width: 110,
      render: (v: string) => {
        const n = parseFloat(v)
        return <span style={{ color: n >= 0 ? '#f23645' : '#089981' }}>{fmt(v)}</span>
      },
    },
    { title: '市值', dataIndex: 'market_value', width: 100, render: (v: string) => fmt(v) },
  ]

  return (
    <Tabs
      defaultActiveKey="orders"
      size="small"
      items={[
        {
          key: 'orders',
          label: `当前委托 (${orders.filter((o) => o.status === 'PENDING' || o.status === 'PARTIAL_FILLED').length})`,
          children: (
            <Table<Order>
              rowKey="order_id"
              size="small"
              columns={orderCols}
              dataSource={orders}
              pagination={{ pageSize: 8, showSizeChanger: false }}
            />
          ),
        },
        {
          key: 'trades',
          label: `历史成交 (${trades.length})`,
          children: (
            <Table<Trade>
              rowKey="trade_id"
              size="small"
              columns={tradeCols}
              dataSource={trades}
              pagination={{ pageSize: 8, showSizeChanger: false }}
            />
          ),
        },
        {
          key: 'positions',
          label: `持仓资产 (${(account?.positions || []).filter((p) => p.qty > 0).length})`,
          children: (
            <Table
              rowKey="symbol"
              size="small"
              columns={posCols}
              dataSource={(account?.positions || []).filter((p) => p.qty > 0)}
              pagination={{ pageSize: 8, showSizeChanger: false }}
            />
          ),
        },
      ]}
    />
  )
}