package account

import (
	"errors"
	"fmt"
	"sync"

	"github.com/shopspring/decimal"

	"simtrade/trading-core/internal/match"
)

var (
	ErrInsufficientFund     = errors.New("可用资金不足")
	ErrInsufficientPosition = errors.New("可卖持仓不足")
)

// Position 单标的持仓
type Position struct {
	Symbol       string
	Qty          int64           // 持仓数量
	FrozenQty    int64           // 卖出冻结数量
	AvgCost      decimal.Decimal // 移动加权平均成本
	RealizedPnl  decimal.Decimal // 已实现盈亏
}

// AvailableQty 可卖数量
func (p *Position) AvailableQty() int64 { return p.Qty - p.FrozenQty }

// Snapshot 账户只读快照
type Snapshot struct {
	Available decimal.Decimal
	Frozen    decimal.Decimal
	Positions []Position
}

// Service 单用户账户服务：资金冻结/清算/持仓更新。
// 被多个标的撮合worker并发调用，互斥锁保护（单账户粒度）。
type Service struct {
	mu              sync.Mutex
	available       decimal.Decimal
	frozen          decimal.Decimal
	positions       map[string]*Position
	marketFreezePct decimal.Decimal // 市价单买入预冻结上浮比例
}

func NewService(initial decimal.Decimal, marketFreezePct float64) *Service {
	return &Service{
		available:       initial,
		frozen:          decimal.Zero,
		positions:       make(map[string]*Position),
		marketFreezePct: decimal.NewFromFloat(marketFreezePct),
	}
}

// RestorePosition 启动恢复持仓（绕过冻结校验，直接置入）
func (s *Service) RestorePosition(p *Position) {
	s.mu.Lock()
	s.positions[p.Symbol] = p
	s.mu.Unlock()
}

// FreezeFor 下单前校验并冻结：买入冻资金、卖出冻持仓。
// 限价买按 price*qty 冻结；市价买按 refPrice*(1+上浮)*qty 预估冻结（成交后多退）。
func (s *Service) FreezeFor(o *match.Order, refPrice decimal.Decimal) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if o.Side == match.Buy {
		var amount decimal.Decimal
		if o.Type == match.Limit {
			amount = o.Price.Mul(decimal.NewFromInt(o.Qty))
		} else {
			if !refPrice.IsPositive() {
				return fmt.Errorf("市价单缺少参考价，无法预冻结")
			}
			amount = refPrice.Mul(decimal.NewFromInt(1).Add(s.marketFreezePct)).
				Mul(decimal.NewFromInt(o.Qty))
		}
		if s.available.LessThan(amount) {
			return ErrInsufficientFund
		}
		s.available = s.available.Sub(amount)
		s.frozen = s.frozen.Add(amount)
		o.FrozenAmount = amount
		return nil
	}

	// 卖出：冻结持仓
	pos := s.positions[o.Symbol]
	if pos == nil || pos.AvailableQty() < o.Qty {
		return ErrInsufficientPosition
	}
	pos.FrozenQty += o.Qty
	return nil
}

// OnTrade 实现 match.Settler：成交清算（买卖双方均为本账户时自动对冲）
func (s *Service) OnTrade(t *match.Trade, buyOrder, sellOrder *match.Order) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cost := t.Price.Mul(decimal.NewFromInt(t.Qty))
	// 先卖后买：自成交（同账户对手方）时，卖出已实现盈亏须按原成本计算，
	// 若先买后卖，买方清算会改写 AvgCost 导致盈亏失真。
	// Source=="sim" 为仿真对手盘订单，不属于本账户，跳过对应侧清算
	if sellOrder.Source != "sim" {
		s.settleSellLocked(t, sellOrder, cost)
	}
	if buyOrder.Source != "sim" {
		s.settleBuyLocked(t, buyOrder, cost)
	}
}

// settleBuyLocked 买方：按单位冻结量释放→扣实际成交额，差额（预估多冻）退回可用
func (s *Service) settleBuyLocked(t *match.Trade, o *match.Order, cost decimal.Decimal) {
	unitFrozen := o.FrozenAmount.Div(decimal.NewFromInt(o.Qty))
	release := unitFrozen.Mul(decimal.NewFromInt(t.Qty))
	s.frozen = s.frozen.Sub(release)
	s.available = s.available.Add(release).Sub(cost)

	pos := s.getOrCreateLocked(t.Symbol)
	// 移动加权平均成本
	totalCost := pos.AvgCost.Mul(decimal.NewFromInt(pos.Qty)).Add(cost)
	pos.Qty += t.Qty
	pos.AvgCost = totalCost.Div(decimal.NewFromInt(pos.Qty))
}

// settleSellLocked 卖方：解冻并减持仓，成交额入可用，已实现盈亏入账
func (s *Service) settleSellLocked(t *match.Trade, o *match.Order, proceeds decimal.Decimal) {
	s.available = s.available.Add(proceeds)

	pos := s.getOrCreateLocked(t.Symbol)
	pos.FrozenQty -= t.Qty
	pos.Qty -= t.Qty
	pos.RealizedPnl = pos.RealizedPnl.Add(
		t.Price.Sub(pos.AvgCost).Mul(decimal.NewFromInt(t.Qty)))
}

// OnRelease 实现 match.Settler：订单终结，释放未成交部分的冻结
func (s *Service) OnRelease(o *match.Order) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if o.Side == match.Buy {
		remain := o.RemainQty()
		if remain <= 0 {
			return
		}
		unitFrozen := o.FrozenAmount.Div(decimal.NewFromInt(o.Qty))
		release := unitFrozen.Mul(decimal.NewFromInt(remain))
		s.frozen = s.frozen.Sub(release)
		s.available = s.available.Add(release)
		return
	}
	if pos := s.positions[o.Symbol]; pos != nil {
		pos.FrozenQty -= o.RemainQty()
	}
}

func (s *Service) getOrCreateLocked(symbol string) *Position {
	pos, ok := s.positions[symbol]
	if !ok {
		pos = &Position{Symbol: symbol, AvgCost: decimal.Zero, RealizedPnl: decimal.Zero}
		s.positions[symbol] = pos
	}
	return pos
}

// Snapshot 账户快照：可用/冻结/当前持仓（仅持有量>0的）
// 不显示 qty=0 的持仓（即使是清仓后RealizedPnl非零），用户视角已"平仓"即移除
func (s *Service) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := Snapshot{Available: s.available, Frozen: s.frozen}
	for _, p := range s.positions {
		if p.Qty > 0 || p.FrozenQty > 0 {
			snap.Positions = append(snap.Positions, *p)
		}
	}
	return snap
}

// TotalAsset 总资产 = 可用 + 冻结 + Σ持仓市值（按给定最新价）
func (s *Service) TotalAsset(lastPrices map[string]decimal.Decimal) decimal.Decimal {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := s.available.Add(s.frozen)
	for sym, p := range s.positions {
		if price, ok := lastPrices[sym]; ok && p.Qty > 0 {
			total = total.Add(price.Mul(decimal.NewFromInt(p.Qty)))
		}
	}
	return total
}

// FloatPnl 单标的浮动盈亏 = (最新价-成本)*持仓
func (s *Service) FloatPnl(symbol string, lastPrice decimal.Decimal) decimal.Decimal {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.positions[symbol]; p != nil && p.Qty > 0 {
		return lastPrice.Sub(p.AvgCost).Mul(decimal.NewFromInt(p.Qty))
	}
	return decimal.Zero
}
