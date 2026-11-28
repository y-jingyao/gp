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
  const toK = (b: Bar): KLineData => ({
    timestamp: parseTs(b.time),
    open: +b.open,
    high: +b.high,
    low: +b.low,
    close: +b.close,
    volume: +b.volume,
  })
  if (ms === 60_000) {
    return bars.map(toK)
  }
  const out: KLineData[] = []
  let cur: KLineData | null = null
  for (const b of bars) {
    const ts = parseTs(b.time)
    if (!Number.isFinite(ts)) continue
    const start = Math.floor(ts / ms) * ms
    if (!cur) {
      cur = toK(b)
      cur.timestamp = start
    } else if (start !== cur.timestamp) {
      out.push(cur)
      cur = toK(b)
      cur.timestamp = start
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

// 时间戳解析：支持 "YYYY-MM-DD HH:MM:SS"（CSV/静态数据）和 ISO8601（WS推送的time.Time）
function parseTs(s: string): number {
  if (!s) return NaN
  if (s.includes('T')) {
    const t = new Date(s).getTime()
    return Number.isFinite(t) ? t : NaN
  }
  const t = new Date(s.replace(' ', 'T') + '+08:00').getTime()
  return Number.isFinite(t) ? t : NaN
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
      bar: {
        upColor,
        downColor,
        noChangeColor: '#888888',
        upBorderColor: upColor,
        downBorderColor: downColor,
        noChangeBorderColor: '#888888',
        // 影线颜色必须与实体一致（klinecharts 默认 wick 颜色是 green/red 国际配色，与A股相反）
        upWickColor: upColor,
        downWickColor: downColor,
        noChangeWickColor: '#888888',
      },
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
  const bars = useMarket((s) => s.bars[`${symbol}@1m`])
  const period = useMarket((s) => s.period)
  const periodMs = useMemo(() => PERIODS.find((p) => p.key === period)?.ms ?? 60_000, [period])

  // 初始化与重建（主题/配色变化时重建 chart，保证样式立即生效）
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const chart = init(el, {
      locale: 'zh-CN',
      styles: makeStyles(theme, upColor, downColor),
    })
    chartRef.current = chart
    chart?.createIndicator('MA', false, { id: 'candle_pane' })
    chart?.createIndicator('VOL', false, { id: 'pane_vol' })
    return () => {
      dispose(el)
      chartRef.current = null
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [theme, upColor, downColor])

  // 主题/配色变更（重建 chart 后 setStyles 兜底；重建 effect 已重建时此 effect 因同 deps 顺序）
  useEffect(() => {
    chartRef.current?.setStyles(makeStyles(theme, upColor, downColor))
  }, [theme, upColor, downColor])

  // 数据变更：全量重绘（回放节奏 1~60s/bar，性能足够）
  // 主题/配色变化时 chart 会被重建为空，因此数据 effect 也要随之重跑
  useEffect(() => {
    const chart = chartRef.current
    if (!chart || !bars) return
    const data = aggregate(bars, periodMs).filter((k) => Number.isFinite(k.timestamp))
    if (data.length === 0) return
    chart.applyNewData(data, false)
  }, [bars, periodMs, theme, upColor, downColor])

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