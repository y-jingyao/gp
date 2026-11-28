import { useState } from 'react'
import { Form, Input, InputNumber, Button, Segmented, message } from 'antd'
import { useMarket, useAccount } from '../store'
import { submitOrder } from '../api/http'
import type { Side, OrderType } from '../types'

interface Props {
  symbol: string
}

export default function OrderForm({ symbol }: Props) {
  const [side, setSide] = useState<Side>('buy')
  const [orderType, setOrderType] = useState<OrderType>('limit')
  const [price, setPrice] = useState<string>('')
  const [qty, setQty] = useState<number | null>(null)
  const [pct, setPct] = useState<number>(0)
  const [loading, setLoading] = useState(false)
  const lastPrice = useMarket((s) => s.lastPrice[symbol])
  const account = useAccount((s) => s.account)
  const depths = useMarket((s) => s.depths[symbol])

  const bestAsk = depths?.[1]?.[0]?.[0]

  const applyPct = (v: number) => {
    setPct(v)
    if (!account) return
    const avail = parseFloat(account.available || '0')
    const per = parseFloat(lastPrice || bestAsk || '0')
    const q = Math.floor((avail * v) / 100 / (per || 1) / 100) * 100
    setQty(Math.max(q, 0))
  }

  const onSubmit = async () => {
    if (!qty || qty <= 0) {
      message.warning('请输入数量')
      return
    }
    if (orderType === 'limit' && !price) {
      message.warning('请输入限价')
      return
    }
    if (side === 'sell' && account) {
      const pos = account.positions.find((pp) => pp.symbol === symbol)
      if (!pos || qty > pos.available_qty) {
        message.warning('可卖数量不足')
        return
      }
    }
    setLoading(true)
    try {
      const o = await submitOrder({
        symbol,
        side,
        type: orderType,
        price: orderType === 'limit' ? price : undefined,
        qty,
        client_order_id: `web_${Date.now()}`,
      })
      message.success(`已提交 ${o.order_id}`)
    } catch (e: any) {
      message.error(e?.message || '下单失败')
    } finally {
      setLoading(false)
    }
  }

  const buy = side === 'buy'

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <Segmented
        block
        value={side}
        onChange={(v) => setSide(v as Side)}
        options={[
          { label: '买入', value: 'buy' },
          { label: '卖出', value: 'sell' },
        ]}
      />
      <Form layout="vertical" size="small">
        <Form.Item label="订单类型">
          <Segmented
            block
            value={orderType}
            onChange={(v) => setOrderType(v as OrderType)}
            options={[
              { label: '限价', value: 'limit' },
              { label: '市价', value: 'market' },
            ]}
          />
        </Form.Item>
        {orderType === 'limit' && (
          <Form.Item label={`价格${bestAsk ? `（卖一 ${bestAsk}）` : ''}`}>
            <Input
              placeholder="限价"
              value={price}
              onChange={(e) => setPrice(e.target.value)}
              addonAfter="元"
            />
          </Form.Item>
        )}
        <Form.Item label="数量（股，100 整数倍）">
          <InputNumber
            style={{ width: '100%' }}
            min={100}
            step={100}
            value={qty}
            onChange={(v) => setQty(v as number)}
            addonAfter="股"
          />
        </Form.Item>
        <Form.Item label="仓位比例快选">
          <Segmented
            block
            value={pct}
            onChange={(v) => applyPct(v as number)}
            options={[
              { label: '1/4', value: 25 },
              { label: '1/2', value: 50 },
              { label: '3/4', value: 75 },
              { label: '全仓', value: 100 },
            ]}
          />
        </Form.Item>
        <Button
          type="primary"
          block
          loading={loading}
          onClick={onSubmit}
          style={{
            background: buy ? '#f23645' : '#089981',
            borderColor: buy ? '#f23645' : '#089981',
          }}
        >
          {buy ? '买入' : '卖出'} {symbol}
        </Button>
      </Form>
    </div>
  )
}