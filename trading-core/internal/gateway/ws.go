package gateway

import (
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"simtrade/trading-core/internal/bus"
)

// Hub WebSocket 连接管理：按标的维度路由事件（fa.md §2.5/§4.2）
// 客户端通过 /ws?symbols=600519,000001 订阅；服务端只读推送，
// 心跳由服务端30s ping维持，断线自动清理订阅。
type Hub struct {
	mu      sync.RWMutex
	conns   map[*wsConn]struct{}
	bySym   map[string]map[*wsConn]struct{}
	upgrade websocket.Upgrader
}

type wsConn struct {
	conn *websocket.Conn
	send chan []byte
	hub  *Hub
}

func NewHub() *Hub {
	return &Hub{
		conns: make(map[*wsConn]struct{}),
		bySym: make(map[string]map[*wsConn]struct{}),
		upgrade: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return true },
		},
	}
}

// ServeWS 处理 /ws 连接
func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request, symbols []string) {
	conn, err := h.upgrade.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &wsConn{conn: conn, send: make(chan []byte, 256), hub: h}
	h.register(c, symbols)
	go c.writeLoop()
	go c.readLoop() // 只消费ping/pong/关闭，不接收业务指令
}

// Publish 由事件总线本地处理器调用（单一handler），按频道路由到订阅者
func (h *Hub) Publish(m bus.Msg) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	var targets map[*wsConn]struct{}
	if strings.HasPrefix(m.Channel, "md:"+quotePrefix) ||
		strings.HasPrefix(m.Channel, "md:"+depthPrefix) ||
		strings.HasPrefix(m.Channel, "md:"+tradePrefix) ||
		strings.HasPrefix(m.Channel, "md:"+orderPrefix) {
		sym := strings.SplitN(m.Channel, ":", 3)[2]
		targets = h.bySym[sym]
	} else {
		targets = h.conns // replay:status / account:update 全量
	}
	if targets == nil {
		return
	}
	for c := range targets {
		select {
		case c.send <- m.JSON:
		default: // 队列满，丢消息并断开慢消费者
			c.close()
		}
	}
}

func (h *Hub) register(c *wsConn, symbols []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.conns[c] = struct{}{}
	for _, s := range symbols {
		if h.bySym[s] == nil {
			h.bySym[s] = make(map[*wsConn]struct{})
		}
		h.bySym[s][c] = struct{}{}
	}
}

func (h *Hub) unregister(c *wsConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.conns, c)
	for _, m := range h.bySym {
		delete(m, c)
	}
}

const (
	quotePrefix = "quote:"
	depthPrefix = "depth:"
	tradePrefix = "trade:"
	orderPrefix = "order:"
)

func (c *wsConn) close() {
	c.hub.unregister(c)
	// 关闭底层连接即让 writeLoop/readLoop 报错退出；send channel 不手动close，
	// 避免与 writeLoop 的 range 竞争导致panic
	c.conn.Close()
}

func (c *wsConn) writeLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer func() {
		ticker.Stop()
		c.close()
	}()
	for {
		select {
		case b, ok := <-c.send:
			if !ok {
				return
			}
			if err := c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, b); err != nil {
				return
			}
		case <-ticker.C: // 心跳ping
			if err := c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
				return
			}
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func (c *wsConn) readLoop() {
	defer c.close()
	for {
		if _, _, err := c.conn.NextReader(); err != nil {
			return
		}
	}
}

var _ = log.Printf // 保留引用，便于后续增加连接日志