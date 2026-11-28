import { useEffect } from 'react'
import { Layout, Tabs, Button, Tooltip, Dropdown, theme as antdTheme } from 'antd'
import {
  Panel,
  PanelGroup,
  PanelResizeHandle,
} from 'react-resizable-panels'
import { SettingOutlined } from '@ant-design/icons'
import { useMarket, useAccount, useUI } from '../store'
import KlineChart from '../components/KlineChart'
import DepthPanel from '../components/DepthPanel'
import OrderForm from '../components/OrderForm'
import OrderTables from '../components/OrderTables'
import ReplayConsole from '../components/ReplayConsole'
import ErrorBoundary from '../components/ErrorBoundary'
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
  const theme = useUI((s) => s.theme)
  const upDown = useUI((s) => s.upDown)
  const setTheme = useUI((s) => s.setTheme)
  const setUpDown = useUI((s) => s.setUpDown)
  const upColor = useUI((s) => s.upColor)
  const downColor = useUI((s) => s.downColor)
  const { token } = antdTheme.useToken()

  useEffect(() => {
    fetchSymbols().then(setSymbols).catch(() => {})
  }, [setSymbols])

  useEffect(() => {
    if (active) loadAccount()
  }, [active, loadAccount])

  const bg = token.colorBgContainer
  const cBg = token.colorBgBase

  return (
    <Layout style={{ height: '100vh', background: cBg, color: token.colorText }}>
      <Layout.Header
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          background: bg,
          borderBottom: `1px solid ${token.colorBorderSecondary}`,
          padding: '0 16px',
          height: 56,
          lineHeight: '56px',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 12, height: '100%' }}>
          <span style={{ fontWeight: 700, fontSize: 16 }}>仿真交易平台</span>
          <Tabs
            activeKey={active}
            onChange={setActive}
            items={symbols.map((s) => ({ key: s.code, label: `${s.name} ${s.code}` }))}
            size="small"
            style={{ margin: 0 }}
          />
        </div>
        <div style={{ display: 'flex', gap: 16, fontSize: 13 }}>
          {account && (
            <>
              <span>
                总资产 <b>¥{fmt(account.total_asset)}</b>
              </span>
              <span>
                可用 <b style={{ color: upColor }}>¥{fmt(account.available)}</b>
              </span>
              <span>
                持仓市值 <b>¥{fmt(account.market_value)}</b>
              </span>
            </>
          )}
          <Tooltip title="配色设置">
            <Dropdown
              trigger={['click']}
              menu={{
                items: [
                  {
                    key: 'theme',
                    label: (
                      <div onClick={() => setTheme(theme === 'dark' ? 'light' : 'dark')} style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                        <span>{theme === 'dark' ? '切换浅色主题' : '切换深色主题'}</span>
                      </div>
                    ),
                  },
                  {
                    key: 'updown',
                    label: (
                      <div onClick={() => setUpDown(upDown === 'cn' ? 'intl' : 'cn')} style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                        <span>{upDown === 'cn' ? '涨跌配色：国际（绿涨红跌）' : '涨跌配色：A股（红涨绿跌）'}</span>
                      </div>
                    ),
                  },
                ],
              }}
            >
              <Button size="small" icon={<SettingOutlined />}>配色</Button>
            </Dropdown>
          </Tooltip>
          <ReplayConsole />
        </div>
      </Layout.Header>

      <Layout.Content style={{ display: 'flex', flexDirection: 'column', padding: 8, gap: 8, overflow: 'hidden' }}>
        <PanelGroup direction="vertical" style={{ flex: 1, minHeight: 0 }}>
          <Panel defaultSize={72} minSize={40}>
            <PanelGroup direction="horizontal" style={{ height: '100%' }}>
              <Panel defaultSize={70} minSize={40}>
                <div style={{ height: '100%', background: bg, borderRadius: 6, padding: 8 }}>
                  <ErrorBoundary>
                    <KlineChart symbol={active} theme={theme} upColor={upColor} downColor={downColor} />
                  </ErrorBoundary>
                </div>
              </Panel>
              <PanelResizeHandle style={{ width: 8 }} />
              <Panel defaultSize={30} minSize={20} maxSize={55}>
                <div
                  style={{
                    height: '100%',
                    background: bg,
                    borderRadius: 6,
                    padding: 8,
                    display: 'flex',
                    flexDirection: 'column',
                    gap: 8,
                    overflow: 'auto',
                  }}
                >
                  <DepthPanel symbol={active} />
                  <div style={{ borderTop: `1px solid ${token.colorBorderSecondary}`, paddingTop: 8 }}>
                    <OrderForm symbol={active} />
                  </div>
                </div>
              </Panel>
            </PanelGroup>
          </Panel>
          <PanelResizeHandle style={{ height: 8 }} />
          <Panel defaultSize={28} minSize={15} maxSize={45}>
            <div style={{ height: '100%', background: bg, borderRadius: 6, padding: 8, overflow: 'auto' }}>
              <OrderTables />
            </div>
          </Panel>
        </PanelGroup>
      </Layout.Content>
    </Layout>
  )
}