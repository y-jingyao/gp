package gateway

import (
	"log"
	"sync"

	"github.com/shopspring/decimal"

	"simtrade/trading-core/internal/account"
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

// EventPipeline 撮合事件出口：更新最新价、订单/成交流水落库、账户快照落库
type EventPipeline struct {
	repo   *store.Repo
	prices *PriceRegistry
	acc    *account.Service
	userID int64
}

func NewEventPipeline(repo *store.Repo, prices *PriceRegistry, acc *account.Service, userID int64) *EventPipeline {
	return &EventPipeline{repo: repo, prices: prices, acc: acc, userID: userID}
}

func (e *EventPipeline) OnTrade(t *match.Trade) {
	e.prices.Set(t.Symbol, t.Price)
	e.repo.OnTrade(t)
	e.saveAccount()
}

func (e *EventPipeline) OnOrderUpdate(ev *match.OrderEvent) {
	e.repo.OnOrderUpdate(ev)
	e.saveAccount()
}

func (e *EventPipeline) saveAccount() {
	if err := e.repo.SaveAccount(e.userID, e.acc.Snapshot()); err != nil {
		log.Printf("[gateway] 账户快照落库失败: %v", err)
	}
}
