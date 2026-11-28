package gateway

import (
	"log"
	"sync"

	"github.com/shopspring/decimal"

	"simtrade/trading-core/internal/account"
	"simtrade/trading-core/internal/bus"
	"simtrade/trading-core/internal/match"
	"simtrade/trading-core/internal/store"
)

// PriceRegistry 最新成交价注册表：成交事件驱动，供总资产估值/市价单预冻结参考价使用
type PriceRegistry struct {
	mu     sync.RWMutex
	prices map[string]decimal.Decimal
}

func NewPriceRegistry() *PriceRegistry {
	return &PriceRegistry{prices: make(map[string]decimal.Decimal)}
}

func (p *PriceRegistry) Set(symbol string, price decimal.Decimal) {
	p.mu.Lock()
	p.prices[symbol] = price
	p.mu.Unlock()
}

func (p *PriceRegistry) Get(symbol string) (decimal.Decimal, bool) {
	p.mu.RLock()
	price, ok := p.prices[symbol]
	p.mu.RUnlock()
	return price, ok
}

// Snapshot 全量最新价
func (p *PriceRegistry) Snapshot() map[string]decimal.Decimal {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make(map[string]decimal.Decimal, len(p.prices))
	for k, v := range p.prices {
		out[k] = v
	}
	return out
}

// EventPipeline 撮合事件出口：更新最新价、订单/成交流水落库、账户快照落库、事件广播
type EventPipeline struct {
	repo   *store.Repo
	prices *PriceRegistry
	acc    *account.Service
	bus    *bus.Pusher
	userID int64
}

func NewEventPipeline(repo *store.Repo, prices *PriceRegistry, acc *account.Service,
	pusher *bus.Pusher, userID int64) *EventPipeline {
	return &EventPipeline{repo: repo, prices: prices, acc: acc, bus: pusher, userID: userID}
}

func (e *EventPipeline) OnTrade(t *match.Trade) {
	e.prices.Set(t.Symbol, t.Price)
	e.repo.OnTrade(t)
	e.bus.PublishTrade(t)
	e.saveAccount()
}

func (e *EventPipeline) OnOrderUpdate(ev *match.OrderEvent) {
	e.repo.OnOrderUpdate(ev)
	e.bus.PublishOrderUpdate(ev.Order.Symbol, ev.Order, ev.FillQty)
	e.saveAccount()
}

func (e *EventPipeline) saveAccount() {
	snap := e.acc.Snapshot()
	if err := e.repo.SaveAccount(e.userID, snap); err != nil {
		log.Printf("[gateway] 账户快照落库失败: %v", err)
		return
	}
	e.bus.PublishAccount(AccountPayload(snap, e.prices))
}

// AccountPayload 组装账户广播载荷（含最新价估值/浮盈）— 导出供 main 调用
func AccountPayload(snap account.Snapshot, prices *PriceRegistry) bus.AccountSnapshotPayload {
	positions := make([]bus.PositionPayload, 0, len(snap.Positions))
	mv := decimal.Zero
	lastPrices := prices.Snapshot()
	for i := range snap.Positions {
		p := &snap.Positions[i]
		last := lastPrices[p.Symbol]
		if last.IsZero() {
			last = p.AvgCost
		}
		val := last.Mul(decimal.NewFromInt(p.Qty))
		mv = mv.Add(val)
		positions = append(positions, bus.PositionPayload{
			Symbol: p.Symbol, Qty: p.Qty, AvailableQty: p.AvailableQty(),
			AvgCost: p.AvgCost, LastPrice: last,
			FloatPnl: last.Sub(p.AvgCost).Mul(decimal.NewFromInt(p.Qty)),
			RealizedPnl: p.RealizedPnl, MarketValue: val,
		})
	}
	return bus.AccountSnapshotPayload{
		Available:   snap.Available,
		Frozen:      snap.Frozen,
		MarketValue: mv,
		TotalAsset:  snap.Available.Add(snap.Frozen).Add(mv),
		Positions:   positions,
	}
}
