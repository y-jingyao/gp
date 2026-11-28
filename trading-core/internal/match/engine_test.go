package match

import (
	"testing"

	"github.com/shopspring/decimal"
)

// fakeSettler 记录清算调用，验证撮合-清算一致性
type fakeSettler struct {
	trades   []*Trade
	released []*Order
}

func (f *fakeSettler) OnTrade(t *Trade, buy, sell *Order) { f.trades = append(f.trades, t) }
func (f *fakeSettler) OnRelease(o *Order)                  { f.released = append(f.released, o) }

type memSink struct {
	trades []*Trade
	events []*OrderEvent
}

func (m *memSink) OnTrade(t *Trade)          { m.trades = append(m.trades, t) }
func (m *memSink) OnOrderUpdate(e *OrderEvent) { m.events = append(m.events, e) }

func newTestEngine() (*Engine, *fakeSettler, *memSink) {
	st := &fakeSettler{}
	sk := &memSink{}
	return NewEngine([]string{"600519", "000001"}, st, sk, false), st, sk
}

// TestSimLiquidityMarketFill 仿真对手盘：市价单无对手盘时按最新价兜底成交
func TestSimLiquidityMarketFill(t *testing.T) {
	st := &fakeSettler{}
	sk := &memSink{}
	e := NewEngine([]string{"600519"}, st, sk, true)
	e.UpdateLastPrice("600519", d(1500))

	res, err := e.Submit(mkOrder(1, Buy, Market, 0, 300))
	if err != nil {
		t.Fatal(err)
	}
	if res.Order.Status != StatusFilled || res.Order.FilledQty != 300 {
		t.Fatalf("仿真成交失败: status=%s filled=%d", res.Order.Status, res.Order.FilledQty)
	}
	if len(res.Trades) != 1 || res.Trades[0].Liquidity != "sim" {
		t.Fatalf("应为sim成交: %+v", res.Trades)
	}
	if !res.Trades[0].Price.Equal(d(1500)) {
		t.Fatalf("仿真成交价 = %v, want 最新价1500", res.Trades[0].Price)
	}
	if res.Trades[0].SellOrderID != 0 {
		t.Fatalf("sim对手方订单ID应为0: %+v", res.Trades[0])
	}
	// 清算回调收到sim对手方订单
	if len(st.trades) != 1 {
		t.Fatalf("清算未触发: %+v", st)
	}
	// 最新价更新
	if p, ok := e.LastPrice("600519"); !ok || !p.Equal(d(1500)) {
		t.Fatalf("LastPrice = %v/%v", p, ok)
	}
}

// TestSimLiquidityOff 关闭仿真对手盘时维持IOC撤销语义
func TestSimLiquidityOff(t *testing.T) {
	e, _, _ := newTestEngine()
	e.UpdateLastPrice("600519", d(1500))
	res, _ := e.Submit(mkOrder(1, Buy, Market, 0, 300))
	if res.Order.Status != StatusCancelled {
		t.Fatalf("关闭仿真时应IOC撤销: %s", res.Order.Status)
	}
}

// TestLimitOrderNotSimFilled 限价单不触发仿真成交（残余挂簿形成盘口）
func TestLimitOrderNotSimFilled(t *testing.T) {
	st := &fakeSettler{}
	e := NewEngine([]string{"600519"}, st, nil, true)
	e.UpdateLastPrice("600519", d(1500))
	res, _ := e.Submit(mkOrder(1, Buy, Limit, 1450, 100))
	if res.Order.Status != StatusPending || len(res.Trades) != 0 {
		t.Fatalf("限价单不应被仿真成交: %+v", res.Order)
	}
	if len(st.trades) != 0 {
		t.Fatal("限价挂簿不应触发清算")
	}
}

func mkOrder(id int64, side Side, typ OrderType, price float64, qty int64) *Order {
	return &Order{ID: id, Symbol: "600519", Side: side, Type: typ, Price: d(price), Qty: qty}
}

func TestLimitFullCross(t *testing.T) {
	e, st, _ := newTestEngine()
	// 卖一挂 100x500
	res1, err := e.Submit(mkOrder(1, Sell, Limit, 100, 500))
	if err != nil || res1.Order.Status != StatusPending {
		t.Fatalf("卖单挂簿失败: %v %v", err, res1.Order.Status)
	}
	// 买 100x500 全部成交
	res2, err := e.Submit(mkOrder(2, Buy, Limit, 100, 500))
	if err != nil {
		t.Fatal(err)
	}
	if res2.Order.Status != StatusFilled {
		t.Fatalf("买单状态 = %s, want FILLED", res2.Order.Status)
	}
	if len(res2.Trades) != 1 {
		t.Fatalf("成交笔数 = %d, want 1", len(res2.Trades))
	}
	tr := res2.Trades[0]
	if !tr.Price.Equal(d(100)) || tr.Qty != 500 {
		t.Fatalf("成交 = %v x %d, want 100x500", tr.Price, tr.Qty)
	}
	if tr.BuyOrderID != 2 || tr.SellOrderID != 1 || tr.TakerOrderID != 2 {
		t.Fatalf("成交双方ID错误: %+v", tr)
	}
	if len(st.trades) != 1 {
		t.Fatalf("清算调用 = %d, want 1", len(st.trades))
	}
	// 盘口应已清空
	bids, asks, _ := e.Depth("600519", 5)
	if len(bids) != 0 || len(asks) != 0 {
		t.Fatalf("盘口未清空: bids=%d asks=%d", len(bids), len(asks))
	}
}

func TestPriceTimePriority(t *testing.T) {
	e, _, _ := newTestEngine()
	// 卖盘: 101x100(先), 100x200, 101x300(后)
	e.Submit(mkOrder(1, Sell, Limit, 101, 100))
	e.Submit(mkOrder(2, Sell, Limit, 100, 200))
	e.Submit(mkOrder(3, Sell, Limit, 101, 300))
	// 买 101 x 400: 应先吃100x200(价优)，再吃101档内先到者x100，再吃后到者x100
	res, _ := e.Submit(mkOrder(4, Buy, Limit, 101, 400))
	if len(res.Trades) != 3 {
		t.Fatalf("成交笔数 = %d, want 3", len(res.Trades))
	}
	// 第1笔: 价格优先 -> 100元档
	if res.Trades[0].SellOrderID != 2 || !res.Trades[0].Price.Equal(d(100)) {
		t.Fatalf("第1笔应成交100元档: %+v", res.Trades[0])
	}
	// 第2笔: 101元档内时间优先 -> 订单1
	if res.Trades[1].SellOrderID != 1 || !res.Trades[1].Price.Equal(d(101)) {
		t.Fatalf("第2笔应成交先到101元单: %+v", res.Trades[1])
	}
	// 第3笔: 订单3部分成交100
	if res.Trades[2].SellOrderID != 3 || res.Trades[2].Qty != 100 {
		t.Fatalf("第3笔应部分成交订单3: %+v", res.Trades[2])
	}
	// 均价校验: (100*200+101*100+101*100)/400 = 100.5
	if !res.Order.AvgPrice.Equal(d(100.5)) {
		t.Fatalf("成交均价 = %v, want 100.5", res.Order.AvgPrice)
	}
	// 订单3残余200在簿
	if o, _ := e.GetOrder("600519", 3); o == nil || o.RemainQty() != 200 {
		t.Fatalf("订单3残余应为200: %+v", o)
	}
}

func TestPassivePriceProtection(t *testing.T) {
	e, _, _ := newTestEngine()
	// 买方挂 100x100，卖方以市价单砸入 -> 成交价应为被动方挂单价100
	e.Submit(mkOrder(1, Buy, Limit, 100, 100))
	res, _ := e.Submit(mkOrder(2, Sell, Market, 0, 100))
	if !res.Trades[0].Price.Equal(d(100)) {
		t.Fatalf("成交价 = %v, want 被动方价100", res.Trades[0].Price)
	}
}

func TestMarketIOCRemainderCancelled(t *testing.T) {
	e, st, _ := newTestEngine()
	e.Submit(mkOrder(1, Sell, Limit, 100, 100))
	// 市价买300，只能成交100，残余200自动撤销
	res, _ := e.Submit(mkOrder(2, Buy, Market, 0, 300))
	if res.Order.Status != StatusCancelled || res.Order.FilledQty != 100 {
		t.Fatalf("市价残余应撤销: status=%s filled=%d", res.Order.Status, res.Order.FilledQty)
	}
	if len(st.released) != 1 || st.released[0].ID != 2 {
		t.Fatalf("残余应触发解冻: %+v", st.released)
	}
}

func TestPartialFillAndCancel(t *testing.T) {
	e, st, _ := newTestEngine()
	res, _ := e.Submit(mkOrder(1, Buy, Limit, 100, 500))
	e.Submit(mkOrder(2, Sell, Limit, 100, 200)) // 部分成交200
	if res.Order.Status != StatusPartialFilled {
		t.Fatalf("应为部分成交: %s", res.Order.Status)
	}
	o, err := e.Cancel("600519", 1)
	if err != nil {
		t.Fatal(err)
	}
	if o.Status != StatusCancelled || o.FilledQty != 200 {
		t.Fatalf("撤单状态错误: %+v", o)
	}
	if len(st.released) == 0 {
		t.Fatal("撤单应解冻")
	}
	// 已终结订单不可再撤
	if _, err := e.Cancel("600519", 1); err != ErrOrderNotFound {
		t.Fatalf("重复撤单应报错: %v", err)
	}
}

func TestClientOrderIdIdempotent(t *testing.T) {
	e, _, _ := newTestEngine()
	o := mkOrder(1, Buy, Limit, 100, 100)
	o.ClientOrderID = "strat-600519-20260528093100"
	r1, _ := e.Submit(o)
	dup := mkOrder(2, Buy, Limit, 100, 100)
	dup.ClientOrderID = o.ClientOrderID
	r2, _ := e.Submit(dup)
	if r1.Order.ID != r2.Order.ID {
		t.Fatalf("幂等失效: 重复client_order_id产生了新订单 %d", r2.Order.ID)
	}
}

func TestSymbolIsolation(t *testing.T) {
	e, _, _ := newTestEngine()
	e.Submit(mkOrder(1, Sell, Limit, 100, 100)) // 600519卖单
	o := mkOrder(2, Buy, Limit, 100, 100)
	o.Symbol = "000001" // 不同标的
	res, _ := e.Submit(o)
	if len(res.Trades) != 0 || res.Order.Status != StatusPending {
		t.Fatalf("跨标的不应成交: %+v", res.Order)
	}
	if _, err := e.Submit(mkOrder(3, Buy, Limit, 1, 100)); err != nil {
		t.Fatal(err)
	}
	bad := mkOrder(4, Buy, Limit, 1, 100)
	bad.Symbol = "999999"
	if _, err := e.Submit(bad); err != ErrSymbolNotFound {
		t.Fatalf("未知标的应报错: %v", err)
	}
}

func TestInvalidOrder(t *testing.T) {
	e, _, _ := newTestEngine()
	if _, err := e.Submit(mkOrder(1, Buy, Limit, 0, 100)); err != ErrInvalidOrder {
		t.Fatalf("限价0应拒绝: %v", err)
	}
	if _, err := e.Submit(mkOrder(2, Buy, Limit, 100, 0)); err != ErrInvalidOrder {
		t.Fatalf("数量0应拒绝: %v", err)
	}
}

var _ = decimal.Zero // 保留decimal引用，便于后续测试扩展
