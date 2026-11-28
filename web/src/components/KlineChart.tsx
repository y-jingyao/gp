import { useEffect, useRef } from 'react'
import * as echarts from 'echarts'
import type { Bar } from '../types'
import { useMarket } from '../store'

const PERIODS: { key: string; label: string; ms: number }[] = [
  { key: '1m', label: '1分', ms: 60_000 },
  { key: '5m', label: '5分', ms: 300_000 },
  { key: '15m', label: '15分', ms: 900_000 },
]

interface Props {
  symbol: string
}

// 按周期聚合 1m K线：5m/15m 由前端聚合（fa.md §5.3）
function aggregate(bars: Bar[], ms: number): Bar[] {
  if (ms === 60_000) return bars
  const out: Bar[] = []
  let cur: Bar | null = null
  for (const b of bars) {
    const t = new Date(b.time.replace(' ', 'T') + '+08:00').getTime()
    const periodStart = Math.floor(t / ms) * ms
    if (cur === null) {
      cur = { ...b, time: new Date(periodStart).toISOString() }
    } else {
      const curStart = new Date(cur.time).getTime()
      if (periodStart !== curStart) {
        out.push(cur)
        cur = { ...b, time: new Date(periodStart).toISOString() }
      } else {
        cur.high = String(Math.max(+b.high, +cur.high))
        cur.low = String(Math.min(+b.low, +cur.low))
        cur.close = b.close
        cur.volume += b.volume
      }
    }
  }
  if (cur) out.push(cur)
  return out
}

export default function KlineChart({ symbol }: Props) {
  const ref = useRef<HTMLDivElement>(null)
  const chartRef = useRef<echarts.ECharts | null>(null)
  const bars = useMarket((s) => s.bars[`${symbol}@1m`])
  const period = useMarket((s) => s.period)

  useEffect(() => {
    if (!ref.current) return
    chartRef.current = echarts.init(ref.current, 'dark')
    return () => {
      chartRef.current?.dispose()
      chartRef.current = null
    }
  }, [])

  useEffect(() => {
    const chart = chartRef.current
    if (!chart || !bars) return
    const p = PERIODS.find((x) => x.key === period) || PERIODS[0]
    const agg = aggregate(bars, p.ms)
    const data = agg.map((b) => [b.time, +b.open, +b.high, +b.low, +b.close, +b.volume])
    const vols = agg.map((b) => +b.volume)
    chart.setOption({
      backgroundColor: 'transparent',
      animation: false,
      tooltip: {
        trigger: 'axis',
        axisPointer: { type: 'cross' },
      },
      legend: { data: ['K线', '成交量'], textStyle: { color: '#888' } },
      axisPointer: { link: [{ xAxisIndex: 'all' }] },
      grid: [
        { left: 60, right: 20, top: 30, height: '55%' },
        { left: 60, right: 20, top: '72%', height: '18%' },
      ],
      xAxis: [
        {
          type: 'category',
          data,
          boundaryGap: true,
          axisLine: { lineStyle: { color: '#555' } },
          axisLabel: { show: false },
          min: (v: any) => Math.max(0, v.min - 30), // 至少显示 30 根
        },
        {
          type: 'category',
          gridIndex: 1,
          data,
          axisLine: { lineStyle: { color: '#555' } },
          axisLabel: { color: '#888' },
        },
      ],
      yAxis: [
        { scale: true, splitLine: { lineStyle: { color: '#2a2a2a' } } },
        { gridIndex: 1, splitLine: { show: false }, axisLabel: { show: false } },
      ],
      dataZoom: [
        { type: 'inside', xAxisIndex: [0, 1], start: 0, end: 100 },
        { type: 'slider', xAxisIndex: [0, 1], height: 16, bottom: 4, borderColor: '#333' },
      ],
      series: [
        {
          name: 'K线',
          type: 'candlestick',
          data,
          itemStyle: { color: '#f23645', color0: '#089981', borderColor: '#f23645', borderColor0: '#089981' },
        },
        {
          name: '成交量',
          type: 'bar',
          xAxisIndex: 1,
          yAxisIndex: 1,
          data: vols,
          itemStyle: {
            color: (p: any) => {
              const base = data[p.dataIndex]
              return base[1] <= base[4] ? '#f23645' : '#089981'
            },
          },
        },
      ],
    })
  }, [bars, period])

  return (
    <div style={{ height: '100%', display: 'flex', flexDirection: 'column' }}>
      <div style={{ display: 'flex', gap: 8, paddingBottom: 8 }}>
        {PERIODS.map((p) => (
          <button
            key={p.key}
            onClick={() => useMarket.getState().setPeriod(p.key)}
            style={{
              padding: '2px 10px',
              border: '1px solid #333',
              borderRadius: 4,
              background: period === p.key ? '#1f6feb' : 'transparent',
              color: '#ccc',
              cursor: 'pointer',
            }}
          >
            {p.label}
          </button>
        ))}
      </div>
      <div ref={ref} style={{ flex: 1, minHeight: 0 }} />
    </div>
  )
}