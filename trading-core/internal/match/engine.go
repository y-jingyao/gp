package match

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shopspring/decimal"
)

var (
	ErrSymbolNotFound  = errors.New("标的不存在")
	ErrOrderNotFound   = errors.New("订单不存在或已终结")
	ErrInvalidOrder    = errors.New("订单参数非法")
	ErrDuplicateClient = errors.New("client_order_id重复")
)

// Settler 清算回调：撮合worker内同步调用，保证资金/持仓与撮合结果严格一致。
// 由 account 模块实现，match 不反向依赖 account（接口解耦）。
type Settler interface {
	// OnTrade 成交清算（买卖双方）。sim单方的对手盘由调用方折算
	OnTrade(t *Trade, buyOrder, sellOrder *Order)
	// OnRelease 订单终结时释放未成交部分的冻结（撤单/市价残余）
	OnRelease(o *Order)
}

// Sink 事件出口：成交与订单更新广播（M3接Redis/WS，M2可接内存实现）
type Sink interface {
	OnTrade(t *Trade)
	OnOrderUpdate(e *OrderEvent)
}

type nopSink struct{}

func (nopSink) OnTrade(*Trade)          {}
func (nopSink) OnOrderUpdate(*OrderEvent) {}

// SubmitResult 下单结果
type SubmitResult struct {
	Order  *Order
	Trades []*Trade
}

type cmdKind int8

const (
	cmdSubmit cmdKind = iota + 1
	cmdCancel
	cmdDepth
	cmdGetOrder
	cmdSetLastPrice
	cmdGetLastPrice
)

type command struct {
	kind      cmdKind
	order     *Order
	orderID   int64
	depthN    int
	lastPrice decimal.Decimal
	reply     chan any
}

// worker 单标的撮合actor：独占该标的订单簿，所有操作串行，无需任何锁
type worker struct {
	symbol    string
	book      *OrderBook
	cmd       chan command
	engine    *Engine
	lastPrice decimal.Decimal // 最新成交价（真实成交/仿真成交/行情回放驱动）
}

// Engine 撮合引擎：管理全部标的worker，路由指令，分配全局序号
type Engine struct {
	mu       sync.RWMutex
	workers  map[string]*worker
	settler  Settler
	sink     Sink
	seq      atomic.Int64 // 时间优先序号
	orderSeq atomic.Int64 // 订单ID
	tradeSeq atomic.Int64 // 成交流水号
	// 仿真对手盘开关：市价单对手盘枯竭时按最新价兜底成交，保证演示链路可执行
	simLiquidity bool
	// client_order_id 幂等索引
	clientIDs sync.Map
}

func NewEngine(symbols []string, settler Settler, sink Sink, simLiquidity bool) *Engine {
	if sink == nil {
		sink = nopSink{}
	}
	e := &Engine{
		workers:      make(map[string]*worker, len(symbols)),
		settler:      settler,
		sink:         sink,
		simLiquidity: simLiquidity,
	}
	for _, s := range symbols {
		w := &worker{
			symbol: s,
			book:   NewOrderBook(s),
			cmd:    make(chan command, 256),
			engine: e,
		}
		e.workers[s] = w
		go w.run()
	}
	return e
}

// NextOrderID 分配全局订单ID
func (e *Engine) NextOrderID() int64 { return e.orderSeq.Add(1) }

// GetByClientID 按 client_order_id 查询已接收订单（幂等检查，须在冻结前调用）
func (e *Engine) GetByClientID(clientOrderID string) (*Order, bool) {
	if clientOrderID == "" {
		return nil, false
	}
	if o, ok := e.clientIDs.Load(clientOrderID); ok {
		return o.(*Order), true
	}
	return nil, false
}

// Submit 提交订单：路由到标的worker串行撮合，返回终态订单与成交列表。
// 幂等：相同 client_order_id 直接返回首个订单，不重复撮合。
func (e *Engine) Submit(o *Order) (*SubmitResult, error) {
	if o.Symbol == "" || o.Qty <= 0 {
		return nil, ErrInvalidOrder
	}
	if o.Type == Limit && !o.Price.IsPositive() {
		return nil, ErrInvalidOrder
	}
	if o.ClientOrderID != "" {
		if existing, loaded := e.clientIDs.LoadOrStore(o.ClientOrderID, o); loaded {
			return &SubmitResult{Order: existing.(*Order)}, nil
		}
	}
	w, err := e.worker(o.Symbol)
	if err != nil {
		return nil, err
	}
	o.Status = StatusPending
	o.CreatedAt = time.Now()
	o.AvgPrice = decimal.Zero
	reply := make(chan any, 1)
	w.cmd <- command{kind: cmdSubmit, order: o, reply: reply}
	res := <-reply
	return res.(*SubmitResult), nil
}

// Cancel 撤销未完全成交订单
func (e *Engine) Cancel(symbol string, orderID int64) (*Order, error) {
	w, err := e.worker(symbol)
	if err != nil {
		return nil, err
	}
	reply := make(chan any, 1)
	w.cmd <- command{kind: cmdCancel, orderID: orderID, reply: reply}
	res := <-reply
	if err, ok := res.(error); ok {
		return nil, err
	}
	return res.(*Order), nil
}

// Depth 查询盘口深度快照
func (e *Engine) Depth(symbol string, n int) (bids, asks []DepthEntry, err error) {
	w, err := e.worker(symbol)
	if err != nil {
		return nil, nil, err
	}
	reply := make(chan any, 1)
	w.cmd <- command{kind: cmdDepth, depthN: n, reply: reply}
	res := <-reply
	d := res.([2][]DepthEntry)
	return d[0], d[1], nil
}

// GetOrder 查询订单当前状态（在簿订单副本）
func (e *Engine) GetOrder(symbol string, orderID int64) (*Order, error) {
	w, err := e.worker(symbol)
	if err != nil {
		return nil, err
	}
	reply := make(chan any, 1)
	w.cmd <- command{kind: cmdGetOrder, orderID: orderID, reply: reply}
	res := <-reply
	if res == nil {
		return nil, ErrOrderNotFound
	}
	return res.(*Order), nil
}

// UpdateLastPrice 行情驱动更新最新价（回放tick/外部行情源调用）
func (e *Engine) UpdateLastPrice(symbol string, price decimal.Decimal) {
	w, err := e.worker(symbol)
	if err != nil {
		return
	}
	reply := make(chan any, 1)
	w.cmd <- command{kind: cmdSetLastPrice, lastPrice: price, reply: reply}
	<-reply
}

// LastPrice 查询标的最新成交价
func (e *Engine) LastPrice(symbol string) (decimal.Decimal, bool) {
	w, err := e.worker(symbol)
	if err != nil {
		return decimal.Zero, false
	}
	reply := make(chan any, 1)
	w.cmd <- command{kind: cmdGetLastPrice, reply: reply}
	price := (<-reply).(decimal.Decimal)
	return price, price.IsPositive()
}

func (e *Engine) worker(symbol string) (*worker, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	w, ok := e.workers[symbol]
	if !ok {
		return nil, ErrSymbolNotFound
	}
	return w, nil
}

// ---------------- worker 内部：全部单线程执行 ----------------

func (w *worker) run() {
	for c := range w.cmd {
		switch c.kind {
		case cmdSubmit:
			c.reply <- w.submit(c.order)
		case cmdCancel:
			c.reply <- w.cancel(c.orderID)
		case cmdDepth:
			bids, asks := w.book.Depth(c.depthN)
			c.reply <- [2][]DepthEntry{bids, asks}
		case cmdGetOrder:
			c.reply <- w.book.Get(c.orderID)
		case cmdSetLastPrice:
			w.lastPrice = c.lastPrice
			c.reply <- struct{}{}
		case cmdGetLastPrice:
			c.reply <- w.lastPrice
		}
	}
}

// submit 撮合入口：先吃对手盘；市价残余优先仿真对手盘兜底，仍无果则IOC撤销；
// 限价残余挂簿（不触发仿真成交，保留盘口深度用于展示）
func (w *worker) submit(o *Order) *SubmitResult {
	o.Seq = w.engine.seq.Add(1)
	trades := w.match(o)

	if o.Type == Market && o.RemainQty() > 0 &&
		w.engine.simLiquidity && w.lastPrice.IsPositive() {
		trades = append(trades, w.simFill(o, w.lastPrice))
	}

	if o.Type == Market && o.RemainQty() > 0 {
		// 市价单对手盘耗尽且无参考价，残余自动撤销（IOC语义；FilledQty>0即部分成交后撤销）
		o.Status = StatusCancelled
		w.engine.settler.OnRelease(o)
		w.engine.sink.OnOrderUpdate(&OrderEvent{Order: o})
	} else if o.RemainQty() > 0 {
		w.book.insert(o)
		if o.FilledQty == 0 {
			w.engine.sink.OnOrderUpdate(&OrderEvent{Order: o})
		}
	}
	return &SubmitResult{Order: o, Trades: trades}
}

// cancel 撤单：从簿上摘除并解冻未成交部分
func (w *worker) cancel(orderID int64) any {
	o := w.book.remove(orderID)
	if o == nil {
		return ErrOrderNotFound
	}
	// FilledQty>0 即部分成交后撤销，终态统一记为 CANCELLED
	o.Status = StatusCancelled
	w.engine.settler.OnRelease(o)
	w.engine.sink.OnOrderUpdate(&OrderEvent{Order: o})
	return o
}

// match 价格优先、时间优先连续竞价。成交价=被动方挂单价
func (w *worker) match(taker *Order) []*Trade {
	var trades []*Trade
	opposite := Sell
	if taker.Side == Sell {
		opposite = Buy
	}
	for taker.RemainQty() > 0 {
		lvl := w.book.best(opposite)
		if lvl == nil {
			break // 对手盘耗尽
		}
		// 限价单检查价格是否可匹配
		if taker.Type == Limit {
			if taker.Side == Buy && lvl.price.GreaterThan(taker.Price) {
				break // 卖一价高于买价，不可成交
			}
			if taker.Side == Sell && lvl.price.LessThan(taker.Price) {
				break // 买一价低于卖价，不可成交
			}
		}
		front := lvl.orders.Front()
		maker := front.Value.(*Order)
		qty := min(taker.RemainQty(), maker.RemainQty())
		trade := w.execute(taker, maker, lvl.price, qty)
		trades = append(trades, trade)
		if maker.RemainQty() == 0 {
			w.book.remove(maker.ID)
		}
	}
	return trades
}

// simFill 仿真对手盘兜底成交：以最新价撮合残余量。
// 对手方为虚拟订单（ID=0, Source=sim），账户清算只结算用户侧；
// 限价单不触发本逻辑（残余挂簿形成盘口深度）。
func (w *worker) simFill(o *Order, price decimal.Decimal) *Trade {
	qty := o.RemainQty()
	simSide := Sell
	if o.Side == Sell {
		simSide = Buy
	}
	simOrder := &Order{
		ID: 0, Symbol: w.symbol, Side: simSide, Source: "sim",
		Qty: qty, FilledQty: qty, Status: StatusFilled,
	}
	trade := &Trade{
		TradeID:      fmt.Sprintf("T%012d", w.engine.tradeSeq.Add(1)),
		Symbol:       w.symbol,
		Price:        price,
		Qty:          qty,
		Liquidity:    "sim",
		TakerOrderID: o.ID,
		TakerSide:    o.Side, // 主动方方向=用户方向
		TradedAt:     time.Now(),
	}
	buy, sell := o, simOrder
	if o.Side == Sell {
		trade.BuyOrderID, trade.SellOrderID = 0, o.ID
		buy, sell = simOrder, o
	} else {
		trade.BuyOrderID, trade.SellOrderID = o.ID, 0
	}
	w.applyFill(o, price, qty)
	w.lastPrice = price
	w.engine.settler.OnTrade(trade, buy, sell)
	w.engine.sink.OnTrade(trade)
	w.engine.sink.OnOrderUpdate(&OrderEvent{Order: o, FillQty: qty, FillPrice: price})
	return trade
}

// execute 生成一笔成交：更新双边订单、清算、广播、落库出口
func (w *worker) execute(taker, maker *Order, price decimal.Decimal, qty int64) *Trade {
	trade := &Trade{
		TradeID:      fmt.Sprintf("T%012d", w.engine.tradeSeq.Add(1)),
		Symbol:       w.symbol,
		Price:        price,
		Qty:          qty,
		Liquidity:    "real",
		TakerOrderID: taker.ID,
		TakerSide:    taker.Side, // 主动方方向=用户视角方向
		TradedAt:     time.Now(),
	}
	if taker.Side == Buy {
		trade.BuyOrderID, trade.SellOrderID = taker.ID, maker.ID
	} else {
		trade.BuyOrderID, trade.SellOrderID = maker.ID, taker.ID
	}

	w.applyFill(taker, price, qty)
	w.applyFill(maker, price, qty)
	w.lastPrice = price

	buy, sell := taker, maker
	if taker.Side == Sell {
		buy, sell = maker, taker
	}
	w.engine.settler.OnTrade(trade, buy, sell)

	w.engine.sink.OnTrade(trade)
	if maker.IsDone() || maker.FilledQty > 0 {
		w.engine.sink.OnOrderUpdate(&OrderEvent{Order: maker, FillQty: qty, FillPrice: price})
	}
	w.engine.sink.OnOrderUpdate(&OrderEvent{Order: taker, FillQty: qty, FillPrice: price})
	return trade
}

// applyFill 更新订单成交量/均价/状态
func (w *worker) applyFill(o *Order, price decimal.Decimal, qty int64) {
	totalCost := o.AvgPrice.Mul(decimal.NewFromInt(o.FilledQty)).Add(price.Mul(decimal.NewFromInt(qty)))
	o.FilledQty += qty
	o.AvgPrice = totalCost.Div(decimal.NewFromInt(o.FilledQty))
	if o.RemainQty() == 0 {
		o.Status = StatusFilled
	} else {
		o.Status = StatusPartialFilled
	}
}
