import { useEffect } from 'react'
import { Layout, Tabs } from 'antd'
import { useMarket, useAccount } from '../store'
import KlineChart from '../components/KlineChart'
import DepthPanel from '../components/DepthPanel'
import OrderForm from '../components/OrderForm'
import OrderTables from '../components/OrderTables'
import ReplayConsole from '../components/ReplayConsole'
import { fetchSymbols } from '../api/http'

const fmt = (s: string | undefined, digits = 2) => {
  const n = parseFloat(s || '')
  return Number.isFinite(n) ? n.toFixed(digits) : '--'
}

export default function Terminal() {
  const symbols = useMarket((s) => s.symbols)
  const active = useMarket((s) => s.activeSymbol)
  const account = useAccount((s) => s.account)
  const setSymbols = useMarket((s) => s.setSymbols)
  const setActive = useMarket((s) => s.setActive)
  const loadAccount = useAccount((s) => s.load)

  useEffect(() => {
    fetchSymbols().then(setSymbols).catch(() => {})
  }, [])

  useEffect(() => {
    if (active) loadAccount()
  }, [active])

  return (
    <Layout style={{ height: '100vh', background: '#0d1117', color: '#d0d0d0' }}>
      <Layout.Header
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          background: '#161b22',
          borderBottom: '1px solid #30363d',
          padding: '0 16px',
          height: 56,
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
          <span style={{ fontWeight: 700, fontSize: 16, color: '#fff' }}>仿真交易平台</span>
          <Tabs
            activeKey={active}
            onChange={setActive}
            items={symbols.map((s) => ({
              key: s.code,
              label: `${s.name} ${s.code}`,
            }))}
            size="small"
            style={{ margin: 0 }}
          />
        </div>
        {account && (
          <div style={{ display: 'flex', gap: 20, fontSize: 13 }}>
            <span>
              总资产 <b style={{ color: '#f0f6fc' }}>¥{fmt(account.total_asset)}</b>
            </span>
            <span>
              可用 <b style={{ color: '#089981' }}>¥{fmt(account.available)}</b>
            </span>
            <span>
              持仓市值 <b style={{ color: '#58a6ff' }}>¥{fmt(account.market_value)}</b>
            </span>
            <ReplayConsole />
          </div>
        )}
      </Layout.Header>
      <Layout.Content style={{ display: 'flex', flexDirection: 'column', padding: 8, gap: 8, overflow: 'hidden' }}>
        <div style={{ display: 'flex', gap: 8, flex: 1, minHeight: 0 }}>
          <div style={{ flex: 2.4, background: '#161b22', borderRadius: 6, padding: 8, minWidth: 0 }}>
            <KlineChart symbol={active} />
          </div>
          <div
            style={{
              flex: 1,
              background: '#161b22',
              borderRadius: 6,
              padding: '8px 8px',
              display: 'flex',
              flexDirection: 'column',
              gap: 8,
            }}
          >
            <DepthPanel symbol={active} />
            <div style={{ borderTop: '1px solid #30363d', paddingTop: 8, flex: 1, overflow: 'auto' }}>
              <OrderForm symbol={active} />
            </div>
          </div>
        </div>
        <div style={{ flex: 0.9, background: '#161b22', borderRadius: 6, padding: 8, minHeight: 180 }}>
          <OrderTables />
        </div>
      </Layout.Content>
    </Layout>
  )
}