import { useEffect, useRef, useMemo } from 'react'
import { init, dispose } from 'klinecharts'
import type { KLineData, Chart, Styles } from 'klinecharts'
import { useMarket } from '../store'
import type { Bar } from '../types'

const PERIODS: { key: string; label: string; ms: number }[] = [
  { key: '1m', label: '1分', ms: 60_000 },
  { key: '5m', label: '5分', ms: 300_000 },
  { key: '15m', label: '15分', ms: 900_000 },
]

interface Props {
  symbol: string
  theme: 'light' | 'dark'
  upColor: string
  downColor: string
}

// 按周期聚合 1m K线：5m/15m 由前端聚合（fa.md §5.3，保证回放源单一）
function aggregate(bars: Bar[], ms: number): KLineData[] {
  if (ms === 60_000) {
    return bars.map((b) => ({
      timestamp: parseTs(b.time),
      open: +b.open,
      high: +b.high,
      low: +b.low,
      close: +b.close,
      volume: +b.volume,
    }))
  }
  const out: KLineData[] = []
  let cur: KLineData | null = null
  for (const b of bars) {
    const ts = parseTs(b.time)
    const start = Math.floor(ts / ms) * ms
    if (!cur) {
      cur = { timestamp: start, open: +b.open, high: +b.high, low: +b.low, close: +b.close, volume: +b.volume }
    } else if (start !== cur.timestamp) {
      out.push(cur)
      cur = { timestamp: start, open: +b.open, high: +b.high, low: +b.low, close: +b.close, volume: +b.volume }
    } else {
      cur.high = Math.max(cur.high, +b.high)
      cur.low = Math.min(cur.low, +b.low)
      cur.close = +b.close
      cur.volume = (cur.volume || 0) + +b.volume
    }
  }
  if (cur) out.push(cur)
  return out
}

// "2026-05-28 09:31:00" (+08:00) -> epoch ms
function parseTs(s: string): number {
  const [d, t] = s.split(' ')
  return new Date(`${d}T${t}+08:00`).getTime()
}

function makeStyles(theme: 'light' | 'dark', upColor: string, downColor: string): Styles {
  const base = theme === 'dark'
    ? { backgroundColor: '#161b22', textColor: '#8b949e', axisLineColor: '#30363d' }
    : { backgroundColor: '#ffffff', textColor: '#57606a', axisLineColor: '#d0d7de' }
  return {
    grid: {
      horizontal: { color: theme === 'dark' ? '#21262d' : '#eaeef2' },
      vertical: { color: 'transparent' },
    },
    candle: {
      bar: { upColor, downColor, noChangeColor: '#888888', upBorderColor: upColor, downBorderColor: downColor },
      priceMark: { last: { upColor, downColor } },
      tooltip: {
        text: { color: theme === 'dark' ? '#d0d0d0' : '#24292f' },
      },
    },
    indicator: {
      bars: [{ upColor, downColor }],
      lines: [
        { color: '#f0b90b' },
        { color: '#27a9dd' },
        { color: '#8c6bed' },
      ],
      tooltip: { text: { color: theme === 'dark' ? '#d0d0d0' : '#24292f' } },
    },
    xAxis: {
      axisLine: { color: base.axisLineColor },
      tickLine: { color: base.axisLineColor },
      tickText: { color: base.textColor },
    },
    yAxis: {
      axisLine: { color: base.axisLineColor },
      tickLine: { color: base.axisLineColor },
      tickText: { color: base.textColor },
    },
    separator: { color: theme === 'dark' ? '#30363d' : '#eaeef2' },
    crosshair: {
      horizontal: { line: { color: theme === 'dark' ? '#58a6ff' : '#0969da' } },
      vertical: { line: { color: theme === 'dark' ? '#58a6ff' : '#0969da' } },
    },
  } as Styles
}

export default function KlineChart({ symbol, theme, upColor, downColor }: Props) {
  const ref = useRef<HTMLDivElement>(null)
  const chartRef = useRef<Chart | null>(null)
  const knownLenRef = useRef(0)
  const periodRef = useRef('')
  const symbolRef = useRef('')
  const bars = useMarket((s) => s.bars[`${symbol}@1m`])
  const period = useMarket((s) => s.period)
  const periodMs = useMemo(() => PERIODS.find((p) => p.key === period)?.ms ?? 60_000, [period])

  // 初始化
  useEffect(() => {
    if (!ref.current) return
    const chart = init(ref.current, {
      locale: 'zh-CN',
      styles: makeStyles(theme, upColor, downColor),
    })
    chartRef.current = chart
    chart?.createIndicator('MA', false, { id: 'candle_pane' })
    chart?.createIndicator('VOL', false, { id: 'pane_vol' })
    return () => {
      dispose(chart as any)
      chartRef.current = null
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // 主题/配色变更
  useEffect(() => {
    chartRef.current?.setStyles(makeStyles(theme, upColor, downColor))
  }, [theme, upColor, downColor])

  // 行情推进时增量追加，切换周期/标的时全量重绘（避免每次tick全量重算导致卡顿）
  const barCount = bars?.length || 0
  useEffect(() => {
    const chart = chartRef.current
    if (!chart || !bars || barCount === 0) return
    const full = aggregate(bars, periodMs)
    const n = full.length
    if (symbolRef.current !== symbol) {
      // 切换标的：强制全量重绘
      symbolRef.current = symbol
      knownLenRef.current = 0
    }
    if (periodRef.current !== period) {
      // 周期切换：全量重绘（聚合长度重新从0累计）
      periodRef.current = period
      knownLenRef.current = 0
    }
    if (knownLenRef.current === 0 || n < knownLenRef.current) {
      // 全量（首次 / seek回退 / 重置）
      chart.applyNewData(full, false)
      knownLenRef.current = n
      return
    }
    if (n === knownLenRef.current) {
      // 同长度：末根可能被更新（seek/修正），替换末根
      const last = full[n - 1]
      if (last) chart.updateData(last)
      return
    }
    const tail = full.slice(knownLenRef.current)
    for (const k of tail) chart.updateData(k)
    knownLenRef.current = n
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [bars, periodMs, period, barCount])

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