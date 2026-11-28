package match

import (
	"time"

	"github.com/shopspring/decimal"
)

// Side 订单方向
type Side int8

const (
	Buy Side = iota + 1
	Sell
)

func (s Side) String() string {
	if s == Buy {
		return "buy"
	}
	return "sell"
}

// OrderType 订单类型
type OrderType int8

const (
	Limit OrderType = iota + 1
	Market
)

func (t OrderType) String() string {
	if t == Limit {
		return "limit"
	}
	return "market"
}

// OrderStatus 订单状态机: PENDING -> PARTIAL_FILLED -> FILLED / CANCELLED
type OrderStatus string

const (
	StatusPending       OrderStatus = "PENDING"
	StatusPartialFilled OrderStatus = "PARTIAL_FILLED"
	StatusFilled        OrderStatus = "FILLED"
	StatusCancelled     OrderStatus = "CANCELLED"
)

// Order 订单。价格用 decimal 保证资金精度；Seq 为全局递增序号，实现时间优先
type Order struct {
	ID            int64
	ClientOrderID string
	Symbol        string
	Side          Side
	Type          OrderType
	Price         decimal.Decimal // 限价单价格；市价单为0
	Qty           int64           // 委托数量（股）
	FilledQty     int64           // 已成交数量
	AvgPrice      decimal.Decimal // 成交均价
	Status        OrderStatus
	Source        string // user / strategy
	Seq           int64  // 进入订单簿的时间优先序号
	CreatedAt     time.Time
	// FrozenAmount 买入冻结总额（由账户模块在下单时记录，成交/撤单时按量释放）
	FrozenAmount decimal.Decimal
}

// RemainQty 剩余未成交数量
func (o *Order) RemainQty() int64 { return o.Qty - o.FilledQty }

// IsDone 订单是否已终结（完全成交或已撤销）
func (o *Order) IsDone() bool {
	return o.Status == StatusFilled || o.Status == StatusCancelled
}

// Trade 成交流水（撮合产出）
type Trade struct {
	TradeID      string
	Symbol       string
	BuyOrderID   int64
	SellOrderID  int64
	Price        decimal.Decimal // 成交价=被动方挂单价
	Qty          int64
	Liquidity    string // real / sim（仿真对手盘标记）
	TakerOrderID int64  // 主动方订单
	TakerSide    Side   // 主动方买卖方向（用户视角的买卖）
	TradedAt     time.Time
}

// OrderEvent 订单状态变更事件（广播/落库用）
type OrderEvent struct {
	Order     *Order
	FillQty   int64         // 本次成交量（撤单为0）
	FillPrice decimal.Decimal
}
