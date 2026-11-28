package match

import (
	"container/heap"
	"container/list"
	"fmt"

	"github.com/shopspring/decimal"
)

// priceLevel 一个价格档位：同价订单按到达先后FIFO排队（时间优先）
type priceLevel struct {
	price  decimal.Decimal
	orders *list.List // 元素为 *Order
}

func (l *priceLevel) totalQty() int64 {
	var q int64
	for e := l.orders.Front(); e != nil; e = e.Next() {
		q += e.Value.(*Order).RemainQty()
	}
	return q
}

// levelHeap 价格档位堆。买侧为最大堆（价高优先），卖侧为最小堆（价低优先）
type levelHeap struct {
	levels []*priceLevel
	bid    bool // true=买侧最大堆
}

func (h levelHeap) Len() int { return len(h.levels) }

func (h levelHeap) Less(i, j int) bool {
	if h.bid {
		return h.levels[i].price.GreaterThan(h.levels[j].price)
	}
	return h.levels[i].price.LessThan(h.levels[j].price)
}

func (h levelHeap) Swap(i, j int) { h.levels[i], h.levels[j] = h.levels[j], h.levels[i] }

func (h *levelHeap) Push(x any) { h.levels = append(h.levels, x.(*priceLevel)) }

func (h *levelHeap) Pop() any {
	old := h.levels
	n := len(old)
	lvl := old[n-1]
	old[n-1] = nil
	h.levels = old[:n-1]
	return lvl
}

// DepthEntry 盘口档位快照
type DepthEntry struct {
	Price decimal.Decimal
	Qty   int64
}

// OrderBook 单标的订单簿：买侧价降序、卖侧价升序，档内FIFO。
// 仅由所属撮合worker单线程访问，无需加锁。
type OrderBook struct {
	symbol string
	bids   levelHeap
	asks   levelHeap
	// 价格 -> 档位，O(1)定位已有档位
	bidLevels map[string]*priceLevel
	askLevels map[string]*priceLevel
	// 订单ID -> 队列元素，O(1)撤单定位
	index map[int64]*list.Element
	// 元素 -> 所属档位（撤单后清档用）
	elemLevel map[int64]*priceLevel
}

func NewOrderBook(symbol string) *OrderBook {
	return &OrderBook{
		symbol:    symbol,
		bids:      levelHeap{bid: true},
		asks:      levelHeap{bid: false},
		bidLevels: make(map[string]*priceLevel),
		askLevels: make(map[string]*priceLevel),
		index:     make(map[int64]*list.Element),
		elemLevel: make(map[int64]*priceLevel),
	}
}

// insert 将剩余量挂入对应侧盘口（仅撮合引擎调用）
func (b *OrderBook) insert(o *Order) {
	levelMap := b.sideLevels(o.Side)
	key := o.Price.String()
	lvl, ok := levelMap[key]
	if !ok {
		lvl = &priceLevel{price: o.Price, orders: list.New()}
		levelMap[key] = lvl
		if o.Side == Buy {
			heap.Push(&b.bids, lvl)
		} else {
			heap.Push(&b.asks, lvl)
		}
	}
	elem := lvl.orders.PushBack(o)
	b.index[o.ID] = elem
	b.elemLevel[o.ID] = lvl
}

// remove 从盘口摘除订单（撤单/完全成交时调用）
func (b *OrderBook) remove(orderID int64) *Order {
	elem, ok := b.index[orderID]
	if !ok {
		return nil
	}
	o := elem.Value.(*Order)
	lvl := b.elemLevel[orderID]
	lvl.orders.Remove(elem)
	delete(b.index, orderID)
	delete(b.elemLevel, orderID)
	// 档位排空后从堆中摘除，保持堆顶即最优价
	if lvl.orders.Len() == 0 {
		b.removeLevel(o.Side, lvl)
	}
	return o
}

func (b *OrderBook) removeLevel(side Side, lvl *priceLevel) {
	key := lvl.price.String()
	if side == Buy {
		delete(b.bidLevels, key)
		b.removeFromHeap(&b.bids, lvl)
	} else {
		delete(b.askLevels, key)
		b.removeFromHeap(&b.asks, lvl)
	}
}

func (b *OrderBook) removeFromHeap(h *levelHeap, target *priceLevel) {
	for i, lvl := range h.levels {
		if lvl == target {
			heap.Remove(h, i)
			return
		}
	}
}

// best 返回指定侧最优档（堆顶），空则nil
func (b *OrderBook) best(side Side) *priceLevel {
	h := &b.bids
	if side == Sell {
		h = &b.asks
	}
	if h.Len() == 0 {
		return nil
	}
	return h.levels[0]
}

// BestBid / BestAsk 最优买/卖价，供撮合与冻结估值使用
func (b *OrderBook) BestBid() (decimal.Decimal, bool) {
	if lvl := b.best(Buy); lvl != nil {
		return lvl.price, true
	}
	return decimal.Zero, false
}

func (b *OrderBook) BestAsk() (decimal.Decimal, bool) {
	if lvl := b.best(Sell); lvl != nil {
		return lvl.price, true
	}
	return decimal.Zero, false
}

// Get 按ID查订单（订单状态查询用）
func (b *OrderBook) Get(orderID int64) *Order {
	if elem, ok := b.index[orderID]; ok {
		return elem.Value.(*Order)
	}
	return nil
}

// Depth 盘口深度快照，n档，买单降序、卖单升序
func (b *OrderBook) Depth(n int) (bids, asks []DepthEntry) {
	bids = collectDepth(b.bids, n, true)
	asks = collectDepth(b.asks, n, false)
	return
}

func collectDepth(h levelHeap, n int, desc bool) []DepthEntry {
	// 复制堆后排序，避免破坏原堆结构
	cp := make([]*priceLevel, len(h.levels))
	copy(cp, h.levels)
	tmp := levelHeap{levels: cp, bid: h.bid}
	heap.Init(&tmp)
	out := make([]DepthEntry, 0, n)
	for tmp.Len() > 0 && len(out) < n {
		lvl := heap.Pop(&tmp).(*priceLevel)
		out = append(out, DepthEntry{Price: lvl.price, Qty: lvl.totalQty()})
	}
	return out
}

// sideLevels 返回指定方向的档位索引（买侧或卖侧）
func (b *OrderBook) sideLevels(side Side) map[string]*priceLevel {
	if side == Buy {
		return b.bidLevels
	}
	return b.askLevels
}

func (b *OrderBook) String() string {
	return fmt.Sprintf("OrderBook[%s] bids=%d asks=%d resting=%d",
		b.symbol, b.bids.Len(), b.asks.Len(), len(b.index))
}
