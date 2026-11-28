import { useRef, useEffect } from 'react'
import type { WSMessage } from '../types'

/**
 * WebSocket 客户端：连接 /ws?symbols=...，自动重连，消息推给回调。
 * 服务端只读推送，前端通过重连 + 重拉快照保证一致性。
 */
export function useWS(symbols: string[], onMessage: (msg: WSMessage) => void) {
  const wsRef = useRef<WebSocket | null>(null)
  const handlersRef = useRef(onMessage)

  const symsKey = Array.from(new Set(symbols)).join(',')

  useEffect(() => {
    handlersRef.current = onMessage
  }, [onMessage])

  useEffect(() => {
    let disposed = false

    const connect = (): void => {
      if (disposed) return
      const url = `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/ws?symbols=${symsKey}`
      const ws = new WebSocket(url)
      wsRef.current = ws

      ws.onmessage = (ev) => {
        try {
          const msg = JSON.parse(ev.data) as WSMessage
          handlersRef.current(msg)
        } catch {
          // 忽略无法解析的消息
        }
      }
      ws.onclose = () => {
        if (wsRef.current === ws) {
          wsRef.current = null
          if (!disposed) setTimeout(connect, 2000)
        }
      }
      ws.onerror = () => {
        ws.close()
      }
    }

    connect()
    return () => {
      disposed = true
      if (wsRef.current) {
        wsRef.current.onclose = null
        wsRef.current.close()
        wsRef.current = null
      }
    }
  }, [symsKey])

  return wsRef
}