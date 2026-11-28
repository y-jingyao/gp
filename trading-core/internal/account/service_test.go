package account

import (
	"testing"

	"github.com/shopspring/decimal"

	"simtrade/trading-core/internal/match"
)

func d(v float64) decimal.Decimal { return decimal.NewFromFloat(v) }

func newSvc() *Service { return NewService(d(1000000), 0.05) }

func buyLimit(id int64, price float64, qty int64) *match.Order {
	return &match.Order{ID: id, Symbol: "600519", Side: match.Buy, Type: match.Limit,
		Price: d(price), Qty: qty, Status: match.StatusPending}
}

func TestFreezeBuyAndRelease(t *testing.T) {
	s := newSvc()
	o := buyLimit(1, 100, 1000) // 冻 100000
	if err := s.FreezeFor(o, decimal.Zero); err != nil {
		t.Fatal(err)
	}
	snap := s.Snapshot()
	if !snap.Available.Equal(d(900000)) || !snap.Frozen.Equal(d(100000)) {
		t.Fatalf("冻结后 available=%v frozen=%v", snap.Available, snap.Frozen)
	}
	s.OnRelease(o) // 全部未成交撤单
	snap = s.Snapshot()
	if !snap.Available.Equal(d(1000000)) || !snap.Frozen.IsZero() {
		t.Fatalf("解冻后 available=%v frozen=%v", snap.Available, snap.Frozen)
	}
}

func TestFreezeInsufficientFund(t *testing.T) {
	s := newSvc()
	if err := s.FreezeFor(buyLimit(1, 20000, 100), decimal.Zero); err != ErrInsufficientFund {
		t.Fatalf("超额买入应拒绝: %v", err)
	}
}

func TestBuySettleWithRefund(t *testing.T) {
	s := newSvc()
	o := buyLimit(1, 100, 1000) // 冻 100*1000=100000
	s.FreezeFor(o, decimal.Zero)
	o.FilledQty = 1000

	// 实际成交价 98（被动方价格保护），应退回差价 (100-98)*1000=2000
	tr := &match.Trade{Symbol: "600519", Price: d(98), Qty: 1000}
	s.OnTrade(tr, o, &match.Order{Side: match.Sell, Symbol: "600519", Source: "sim"})

	snap := s.Snapshot()
	// available = 1000000 - 98*1000 = 902000, frozen = 0
	if !snap.Available.Equal(d(902000)) || !snap.Frozen.IsZero() {
		t.Fatalf("清算后 available=%v frozen=%v, want 902000/0", snap.Available, snap.Frozen)
	}
	if len(snap.Positions) != 1 || snap.Positions[0].Qty != 1000 {
		t.Fatalf("持仓 = %+v", snap.Positions)
	}
	if !snap.Positions[0].AvgCost.Equal(d(98)) {
		t.Fatalf("成本 = %v, want 98", snap.Positions[0].AvgCost)
	}
}

func TestAvgCostMovingWeighted(t *testing.T) {
	s := newSvc()
	// 第一批 100x1000，第二批 120x1000 -> 成本 110
	o1 := buyLimit(1, 100, 1000)
	s.FreezeFor(o1, decimal.Zero)
	o1.FilledQty = 1000
	s.OnTrade(&match.Trade{Symbol: "600519", Price: d(100), Qty: 1000}, o1, &match.Order{Side: match.Sell, Source: "sim"})

	o2 := buyLimit(2, 120, 1000)
	s.FreezeFor(o2, decimal.Zero)
	o2.FilledQty = 1000
	s.OnTrade(&match.Trade{Symbol: "600519", Price: d(120), Qty: 1000}, o2, &match.Order{Side: match.Sell, Source: "sim"})

	snap := s.Snapshot()
	if !snap.Positions[0].AvgCost.Equal(d(110)) {
		t.Fatalf("移动加权成本 = %v, want 110", snap.Positions[0].AvgCost)
	}
	if snap.Positions[0].Qty != 2000 {
		t.Fatalf("持仓 = %d, want 2000", snap.Positions[0].Qty)
	}
}

func TestSellSettleRealizedPnl(t *testing.T) {
	s := newSvc()
	// 先买入 100x1000
	buy := buyLimit(1, 100, 1000)
	s.FreezeFor(buy, decimal.Zero)
	buy.FilledQty = 1000
	s.OnTrade(&match.Trade{Symbol: "600519", Price: d(100), Qty: 1000}, buy, &match.Order{Side: match.Sell, Source: "sim"})

	// 卖出 500 @130
	sell := &match.Order{ID: 2, Symbol: "600519", Side: match.Sell, Type: match.Limit,
		Price: d(130), Qty: 500, Status: match.StatusPending}
	if err := s.FreezeFor(sell, decimal.Zero); err != nil {
		t.Fatal(err)
	}
	sell.FilledQty = 500
	s.OnTrade(&match.Trade{Symbol: "600519", Price: d(130), Qty: 500}, &match.Order{Side: match.Buy, Symbol: "600519", Source: "sim"}, sell)

	snap := s.Snapshot()
	pos := snap.Positions[0]
	if pos.Qty != 500 {
		t.Fatalf("余仓 = %d, want 500", pos.Qty)
	}
	// 已实现盈亏 = (130-100)*500 = 15000
	if !pos.RealizedPnl.Equal(d(15000)) {
		t.Fatalf("已实现盈亏 = %v, want 15000", pos.RealizedPnl)
	}
	// available = 1000000 - 100000 + 65000 = 965000
	if !snap.Available.Equal(d(965000)) {
		t.Fatalf("available = %v, want 965000", snap.Available)
	}
	// 可卖数量恢复
	if pos.AvailableQty() != 500 {
		t.Fatalf("可卖 = %d, want 500（冻结未正确释放）", pos.AvailableQty())
	}
}

func TestSellFreezeGuard(t *testing.T) {
	s := newSvc()
	// 无持仓卖出
	bare := &match.Order{ID: 1, Symbol: "600519", Side: match.Sell, Type: match.Limit,
		Price: d(100), Qty: 100}
	if err := s.FreezeFor(bare, decimal.Zero); err != ErrInsufficientPosition {
		t.Fatalf("裸卖应拒绝: %v", err)
	}

	// 有持仓但重复冻结超过余量
	buy := buyLimit(2, 100, 500)
	s.FreezeFor(buy, decimal.Zero)
	buy.FilledQty = 500
	s.OnTrade(&match.Trade{Symbol: "600519", Price: d(100), Qty: 500}, buy, &match.Order{Side: match.Sell, Source: "sim"})

	s1 := &match.Order{ID: 3, Symbol: "600519", Side: match.Sell, Type: match.Limit, Price: d(110), Qty: 400}
	s2 := &match.Order{ID: 4, Symbol: "600519", Side: match.Sell, Type: match.Limit, Price: d(110), Qty: 200}
	if err := s.FreezeFor(s1, decimal.Zero); err != nil {
		t.Fatal(err)
	}
	if err := s.FreezeFor(s2, decimal.Zero); err != ErrInsufficientPosition {
		t.Fatalf("超可卖冻结应拒绝: %v", err)
	}
	// 撤单解冻后可卖恢复
	s.OnRelease(s1)
	if p := s.Snapshot().Positions[0]; p.AvailableQty() != 500 {
		t.Fatalf("撤单后可卖 = %d, want 500", p.AvailableQty())
	}
}

// TestFundConservation 资金守恒：任意操作序列后 available+frozen+持仓市值 守恒
func TestFundConservation(t *testing.T) {
	s := newSvc()
	// 买 100x1000 -> 成交 -> 卖 130x500 挂出未成交 -> 撤单
	buy := buyLimit(1, 100, 1000)
	s.FreezeFor(buy, decimal.Zero)
	s.OnTrade(&match.Trade{Symbol: "600519", Price: d(100), Qty: 600}, buy, &match.Order{Side: match.Sell, Source: "sim"})
	// 部分成交后撤单残余400
	buy.FilledQty = 600
	s.OnRelease(buy)

	sell := &match.Order{ID: 2, Symbol: "600519", Side: match.Sell, Type: match.Limit, Price: d(130), Qty: 500}
	s.FreezeFor(sell, decimal.Zero)
	s.OnRelease(sell)

	total := s.TotalAsset(map[string]decimal.Decimal{"600519": d(100)})
	if !total.Equal(d(1000000)) {
		t.Fatalf("总资产 = %v, want 1000000（资金不守恒）", total)
	}
}

func TestMarketBuyFreezeCap(t *testing.T) {
	s := newSvc()
	o := &match.Order{ID: 1, Symbol: "600519", Side: match.Buy, Type: match.Market, Qty: 100}
	// 参考价100，上浮5% -> 冻 105*100=10500
	if err := s.FreezeFor(o, d(100)); err != nil {
		t.Fatal(err)
	}
	if !o.FrozenAmount.Equal(d(10500)) {
		t.Fatalf("市价预冻结 = %v, want 10500", o.FrozenAmount)
	}
	// 实际成交 102：退回 (105-102)*100=300，available=1000000-10200=989800
	o.FilledQty = 100
	s.OnTrade(&match.Trade{Symbol: "600519", Price: d(102), Qty: 100}, o, &match.Order{Side: match.Sell, Source: "sim"})
	snap := s.Snapshot()
	if !snap.Available.Equal(d(989800)) || !snap.Frozen.IsZero() {
		t.Fatalf("市价清算 available=%v frozen=%v, want 989800/0", snap.Available, snap.Frozen)
	}
}

// TestSelfTrade 自成交：同一账户买吃自己卖单，持仓/资金只应发生费用外净转移为零
func TestSelfTrade(t *testing.T) {
	s := newSvc()
	// 先持有 100x1000
	buy := buyLimit(1, 100, 1000)
	s.FreezeFor(buy, decimal.Zero)
	buy.FilledQty = 1000
	s.OnTrade(&match.Trade{Symbol: "600519", Price: d(100), Qty: 1000}, buy, &match.Order{Side: match.Sell, Source: "sim"})

	// 挂卖 110x500，再自己买吃
	sell := &match.Order{ID: 2, Symbol: "600519", Side: match.Sell, Type: match.Limit, Price: d(110), Qty: 500}
	s.FreezeFor(sell, decimal.Zero)
	selfBuy := buyLimit(3, 110, 500)
	s.FreezeFor(selfBuy, decimal.Zero)
	selfBuy.FilledQty = 500
	s.OnTrade(&match.Trade{Symbol: "600519", Price: d(110), Qty: 500}, selfBuy, sell)

	snap := s.Snapshot()
	pos := snap.Positions[0]
	if pos.Qty != 1000 {
		t.Fatalf("自成交后持仓 = %d, want 1000不变", pos.Qty)
	}
	// 已实现盈亏按卖出时原成本100计: (110-100)*500=5000；
	// 成本被买回重置: (100*500+110*500)/1000=105
	if !pos.RealizedPnl.Equal(d(5000)) {
		t.Fatalf("自成交已实现盈亏 = %v, want 5000", pos.RealizedPnl)
	}
	if !pos.AvgCost.Equal(d(105)) {
		t.Fatalf("自成交后成本 = %v, want 105", pos.AvgCost)
	}
}
