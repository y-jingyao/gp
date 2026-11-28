import { StrictMode, useEffect } from 'react'
import { createRoot } from 'react-dom/client'
import { ConfigProvider, theme } from 'antd'
import zhCN from 'antd/locale/zh_CN'
import Terminal from './pages/Terminal'
import { useMarket, useAccount, useUI, dispatchEvent, bootstrap } from './store'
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

// 外观 provider：订阅 UI store 的主题，动态切换 AntD 算法与 token
function ThemedRoot() {
  const mode = useUI((s) => s.theme)
  const algorithm = mode === 'dark' ? theme.darkAlgorithm : theme.defaultAlgorithm
  const tokens =
    mode === 'dark'
      ? { colorBgBase: '#0d1117', colorBgContainer: '#161b22', colorBorder: '#30363d' }
      : { colorBgContainer: '#ffffff', colorBorder: '#d0d7de' }

  return (
    <ConfigProvider locale={zhCN} theme={{ algorithm, token: tokens }}>
      <App />
    </ConfigProvider>
  )
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <ThemedRoot />
  </StrictMode>,
)