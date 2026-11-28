package bus

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/redis/go-redis/v9"

	"simtrade/trading-core/internal/match"
	"simtrade/trading-core/internal/replay"
)

// Msg 统一事件消息：Channel为Redis频道名，JSON为透传载荷
// （WebSocket推送与Redis载荷同构，符合 fa.md §4.2 协议）
type Msg struct {
	Channel string
	JSON    []byte
}

// Pusher 事件总线：发布到Redis Pub/Sub的同时，投递给注册的本地处理器
// （本地处理器即WebSocket Hub，实现 前端/Redis 双路同构推送）
type Pusher struct {
	rdb   *redis.Client
	local func(Msg)
}

func NewPusher(addr, password string, db int) (*Pusher, error) {
	rdb := redis.NewClient(&redis.Options{Addr: addr, Password: password, DB: db})
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		return nil, err
	}
	return &Pusher{rdb: rdb}, nil
}

// SetLocalHandler 注册本地处理器（只允许一个，即WS Hub）
func (p *Pusher) SetLocalHandler(f func(Msg)) { p.local = f }

// emit 序列化载荷并双路投递
func (p *Pusher) emit(channel string, payload any) {
	b, err := json.Marshal(payload)
	if err != nil {
		log.Printf("[bus] 序列化失败 %s: %v", channel, err)
		return
	}
	if p.local != nil {
		p.local(Msg{Channel: channel, JSON: b})
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := p.rdb.Publish(ctx, channel, b).Err(); err != nil {
			log.Printf("[bus] Redis发布失败 %s: %v", channel, err)
		}
	}()
}

// ---------------- 行情事件 ----------------

func (p *Pusher) PublishQuote(symbol string, bar replay.Bar) {
	p.emit("md:quote:"+symbol, QuoteEvent{
		Type: "quote", Symbol: symbol,
		Time:   bar.Time, Open: bar.Open, High: bar.High,
		Low: bar.Low, Close: bar.Close, Volume: bar.Volume,
	})
}

func (p *Pusher) PublishDepth(symbol string, bids, asks []match.DepthEntry) {
	p.emit("md:depth:"+symbol, DepthEvent{
		Type: "depth", Symbol: symbol, Time: time.Now(),
		Bids: depthPairs(bids), Asks: depthPairs(asks),
	})
}

func depthPairs(entries []match.DepthEntry) [][2]any {
	pairs := make([][2]any, 0, len(entries))
	for _, e := range entries {
		pairs = append(pairs, [2]any{e.Price, e.Qty})
	}
	return pairs
}

// ---------------- 交易事件 ----------------

func (p *Pusher) PublishTrade(t *match.Trade) {
	p.emit("md:trade:"+t.Symbol, TradeEvent{
		Type: "trade", Symbol: t.Symbol,
		TradeID: t.TradeID, BuyOrderID: t.BuyOrderID, SellOrderID: t.SellOrderID,
		Price: t.Price, Qty: t.Qty, Liquidity: t.Liquidity, Time: t.TradedAt,
	})
}

func (p *Pusher) PublishOrderUpdate(symbol string, o *match.Order, fillQty int64) {
	p.emit("md:order:"+symbol, OrderEvent{
		Type: "order_update", Symbol: symbol,
		OrderID: o.ID, ClientOrderID: o.ClientOrderID,
		Status: string(o.Status), FilledQty: o.FilledQty, AvgPrice: o.AvgPrice,
	})
}

func (p *Pusher) PublishAccount(snap AccountSnapshotPayload) {
	p.emit("account:update", AccountEvent{Type: "account_update", Data: snap})
}

// ---------------- 回放事件 ----------------

func (p *Pusher) PublishReplayStatus(prog replay.Progress) {
	p.emit("replay:status", ReplayEvent{
		Type: "replay_status", State: string(prog.State),
		CurrentTime: prog.CurrentTime, ProgressPct: prog.ProgressPct, Speed: prog.Speed,
	})
}

// ---------------- 事件载荷定义（fa.md §4.2 同构协议） ----------------

type QuoteEvent struct {
	Type   string    `json:"type"`
	Symbol string    `json:"symbol"`
	Time   time.Time `json:"time"`
	Open   any       `json:"open"`
	High   any       `json:"high"`
	Low    any       `json:"low"`
	Close  any       `json:"close"`
	Volume int64     `json:"volume"`
}

type DepthEvent struct {
	Type   string      `json:"type"`
	Symbol string      `json:"symbol"`
	Time   time.Time   `json:"time"`
	Bids   [][2]any    `json:"bids"`
	Asks   [][2]any    `json:"asks"`
}

type TradeEvent struct {
	Type        string `json:"type"`
	Symbol      string `json:"symbol"`
	TradeID     string `json:"trade_id"`
	BuyOrderID  int64  `json:"buy_order_id"`
	SellOrderID int64  `json:"sell_order_id"`
	Price       any    `json:"price"`
	Qty         int64  `json:"qty"`
	Liquidity   string `json:"liquidity"`
	Time        time.Time `json:"time"`
}

type OrderEvent struct {
	Type          string `json:"type"`
	Symbol        string `json:"symbol"`
	OrderID       int64  `json:"order_id"`
	ClientOrderID string `json:"client_order_id"`
	Status        string `json:"status"`
	FilledQty     int64  `json:"filled_qty"`
	AvgPrice      any    `json:"avg_price"`
}

type PositionPayload struct {
	Symbol       string `json:"symbol"`
	Qty          int64  `json:"qty"`
	AvailableQty int64  `json:"available_qty"`
	AvgCost      any    `json:"avg_cost"`
	LastPrice    any    `json:"last_price"`
	FloatPnl     any    `json:"float_pnl"`
	RealizedPnl  any    `json:"realized_pnl"`
	MarketValue  any    `json:"market_value"`
}

type AccountSnapshotPayload struct {
	Available   any               `json:"available"`
	Frozen      any               `json:"frozen"`
	MarketValue any               `json:"market_value"`
	TotalAsset  any               `json:"total_asset"`
	Positions   []PositionPayload `json:"positions"`
}

type AccountEvent struct {
	Type string                 `json:"type"`
	Data AccountSnapshotPayload `json:"data"`
}

type ReplayEvent struct {
	Type        string    `json:"type"`
	State       string    `json:"state"`
	CurrentTime time.Time `json:"current_time"`
	ProgressPct float64   `json:"progress_pct"`
	Speed       int       `json:"speed"`
}