import { useMarket } from '../store'
import type { DepthEntry } from '../types'

interface Props {
  symbol: string
}

function fmtPrice(p: string) {
  const n = parseFloat(p)
  return Number.isFinite(n) ? n.toFixed(2) : '--'
}

export default function DepthPanel({ symbol }: Props) {
  const depth = useMarket((s) => s.depths[symbol])
  const lastPrice = useMarket((s) => s.lastPrice[symbol])
  const bids = depth?.[0] || []
  const asks = depth?.[1] || []

  const maxQty = Math.max(
    1,
    ...bids.map((b) => b[1]),
    ...asks.map((a) => a[1]),
  )

  const Row = ({ label, entry, color }: { label: string; entry?: DepthEntry; color: string }) => (
    <div
      style={{
        display: 'grid',
        gridTemplateColumns: '24px 1fr 1fr',
        gap: 4,
        padding: '2px 8px',
        fontSize: 12,
        position: 'relative',
        color: '#bbb',
      }}
    >
      <span>{label}</span>
      <span>{entry ? fmtPrice(String(entry[0])) : '--'}</span>
      <span style={{ textAlign: 'right' }}>{entry ? entry[1] : '--'}</span>
      {entry && (
        <div
          style={{
            position: 'absolute',
            right: 0,
            top: 0,
            bottom: 0,
            width: `${(entry[1] / maxQty) * 55}%`,
            background: color,
            opacity: 0.18,
            zIndex: 0,
          }}
        />
      )}
      {entry && (
        <span
          style={{
            position: 'absolute',
            left: 28,
            zIndex: 1,
          }}
        >
          {fmtPrice(String(entry[0]))}
        </span>
      )}
      {entry && (
        <span
          style={{
            position: 'absolute',
            right: 8,
            zIndex: 1,
          }}
        >
          {entry[1]}
        </span>
      )}
    </div>
  )

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
      <div style={{ fontSize: 12, color: '#888', padding: '0 8px 6px' }}>盘口（卖出↑ / 买入↓）</div>
      {/* 卖5..卖1（从上到下） */}
      {[...asks].reverse().slice(0, 5).map((a, i) => (
        <Row key={`a${i}`} label={`卖${5 - i}`} entry={a} color="#f23645" />
      ))}
      <div
        style={{
          textAlign: 'center',
          fontSize: 20,
          fontWeight: 600,
          color: lastPrice && parseFloat(bids[0]?.[0] || '0') < parseFloat(String(asks[0]?.[0] || '0'))
            ? '#089981'
            : '#f23645',
          padding: '6px 0',
        }}
      >
        {fmtPrice(lastPrice || '0')}
      </div>
      {bids.slice(0, 5).map((b, i) => (
        <Row key={`b${i}`} label={`买${i + 1}`} entry={b} color="#089981" />
      ))}
    </div>
  )
}