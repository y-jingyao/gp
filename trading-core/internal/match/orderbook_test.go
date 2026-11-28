package match

import (
	"testing"

	"github.com/shopspring/decimal"
)

func d(v float64) decimal.Decimal { return decimal.NewFromFloat(v) }

func limitOrder(id int64, side Side, price float64, qty int64) *Order {
	return &Order{
		ID:     id,
		Symbol: "600519",
		Side:   side,
		Type:   Limit,
		Price:  d(price),
		Qty:    qty,
		Status: StatusPending,
	}
}

func TestInsertAndBestPrices(t *testing.T) {
	b := NewOrderBook("600519")
	b.insert(limitOrder(1, Buy, 100.0, 100))
	b.insert(limitOrder(2, Buy, 101.5, 200))
	b.insert(limitOrder(3, Buy, 99.0, 300))
	b.insert(limitOrder(4, Sell, 105.0, 100))
	b.insert(limitOrder(5, Sell, 103.5, 200))

	bid, ok := b.BestBid()
	if !ok || !bid.Equal(d(101.5)) {
		t.Fatalf("BestBid = %v, want 101.5", bid)
	}
	ask, ok := b.BestAsk()
	if !ok || !ask.Equal(d(103.5)) {
		t.Fatalf("BestAsk = %v, want 103.5", ask)
	}
}

func TestLevelFIFO(t *testing.T) {
	b := NewOrderBook("600519")
	o1 := limitOrder(1, Buy, 100, 100)
	o2 := limitOrder(2, Buy, 100, 200)
	o3 := limitOrder(3, Buy, 100, 300)
	b.insert(o1)
	b.insert(o2)
	b.insert(o3)

	lvl := b.best(Buy)
	if lvl == nil || lvl.orders.Len() != 3 {
		t.Fatalf("档内订单数 = %v, want 3", lvl)
	}
	// 同价档内必须按到达顺序排队（时间优先）
	want := []int64{1, 2, 3}
	i := 0
	for e := lvl.orders.Front(); e != nil; e = e.Next() {
		if e.Value.(*Order).ID != want[i] {
			t.Fatalf("档内第%d单 = %d, want %d", i, e.Value.(*Order).ID, want[i])
		}
		i++
	}
	if got := lvl.totalQty(); got != 600 {
		t.Fatalf("档位总量 = %d, want 600", got)
	}
}

func TestRemoveAndEmptyLevelGC(t *testing.T) {
	b := NewOrderBook("600519")
	b.insert(limitOrder(1, Buy, 100, 100))
	b.insert(limitOrder(2, Buy, 101, 200))
	b.insert(limitOrder(3, Sell, 105, 100))

	if o := b.remove(2); o == nil || o.ID != 2 {
		t.Fatalf("remove(2) 失败")
	}
	// 101档位被排空后，最优买价应降为100
	bid, _ := b.BestBid()
	if !bid.Equal(d(100)) {
		t.Fatalf("BestBid = %v, want 100（空档位未回收）", bid)
	}
	if b.bids.Len() != 1 {
		t.Fatalf("买侧档位数 = %d, want 1", b.bids.Len())
	}
	if o := b.remove(999); o != nil {
		t.Fatalf("remove不存在订单应返回nil")
	}
}

func TestDepth(t *testing.T) {
	b := NewOrderBook("600519")
	b.insert(limitOrder(1, Buy, 100, 100))
	b.insert(limitOrder(2, Buy, 100, 200)) // 与1同档聚合
	b.insert(limitOrder(3, Buy, 99, 300))
	b.insert(limitOrder(4, Sell, 101, 100))
	b.insert(limitOrder(5, Sell, 102, 200))

	bids, asks := b.Depth(5)
	if len(bids) != 2 || len(asks) != 2 {
		t.Fatalf("深度档数 bids=%d asks=%d, want 2/2", len(bids), len(asks))
	}
	if !bids[0].Price.Equal(d(100)) || bids[0].Qty != 300 {
		t.Fatalf("买一 = %v/%d, want 100/300（同价聚合）", bids[0].Price, bids[0].Qty)
	}
	if !asks[0].Price.Equal(d(101)) || asks[0].Qty != 100 {
		t.Fatalf("卖一 = %v/%d, want 101/100", asks[0].Price, asks[0].Qty)
	}
	// 原堆结构未被Depth破坏
	if bid, _ := b.BestBid(); !bid.Equal(d(100)) {
		t.Fatalf("Depth后最优买价被污染: %v", bid)
	}
}
