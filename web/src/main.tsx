import { StrictMode, useEffect } from 'react'
import { createRoot } from 'react-dom/client'
import { ConfigProvider, theme } from 'antd'
import zhCN from 'antd/locale/zh_CN'
import Terminal from './pages/Terminal'
import { useMarket, useAccount, dispatchEvent, bootstrap } from './store'
import { useWS } from './api/ws'
import { fetchSymbols } from './api/http'
import './index.css'

function App() {
  const symbols = useMarket((s) => s.symbols)
  const active = useMarket((s) => s.activeSymbol)

  useEffect(() => {
    fetchSymbols()
      .then((syms) => {
        useMarket.getState().setSymbols(syms)
        // 首次加载：拉账户快照
        bootstrap()
      })
      .catch(() => {})
  }, [])

  // 订阅所有从 symbols 派生
  useWS(symbols.map((s) => s.code), dispatchEvent)

  // 切换主动标的时拉一次盘口与账户
  useEffect(() => {
    if (active) {
      useMarket.getState().loadDepth(active)
      useAccount.getState().refreshOrders()
      useAccount.getState().refreshTrades()
    }
  }, [active])

  return <Terminal />
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <ConfigProvider
      locale={zhCN}
      theme={{
        algorithm: theme.darkAlgorithm,
        token: {
          colorBgBase: '#0d1117',
          colorBgContainer: '#161b22',
          colorBorder: '#30363d',
        },
      }}
    >
      <App />
    </ConfigProvider>
  </StrictMode>,
)