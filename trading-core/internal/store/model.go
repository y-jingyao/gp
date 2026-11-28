package store

import (
	"time"

	"github.com/shopspring/decimal"

	"simtrade/trading-core/internal/account"
	"simtrade/trading-core/internal/match"
)

// 以下模型与 deploy/mysql/init/01_schema.sql 一一对应（GORM只做CRUD，不AutoMigrate）

type OrderModel struct {
	ID            int64           `gorm:"primaryKey"`
	ClientOrderID string          `gorm:"size:64;uniqueIndex"`
	Symbol        string          `gorm:"size:16;index:idx_symbol_status,priority:1"`
	Side          string          `gorm:"size:8"`
	Type          string          `gorm:"size:8"`
	Price         decimal.Decimal `gorm:"type:decimal(12,3)"`
	Qty           int64           `gorm:"column:qty"`
	FilledQty     int64           `gorm:"column:filled_qty"`
	AvgPrice      decimal.Decimal `gorm:"type:decimal(12,3)"`
	Status        string          `gorm:"size:20;index:idx_symbol_status,priority:2"`
	Source        string          `gorm:"size:16"`
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

func (OrderModel) TableName() string { return "orders" }

type TradeModel struct {
	ID          uint64          `gorm:"primaryKey;autoIncrement"`
	TradeID     string          `gorm:"size:64;uniqueIndex"`
	Symbol      string          `gorm:"size:16;index:idx_symbol_time,priority:1"`
	Side        string          `gorm:"size:4"`  // buy/sell（主动方，即用户成交方向）
	BuyOrderID  int64
	SellOrderID int64
	Price       decimal.Decimal `gorm:"type:decimal(12,3)"`
	Qty         int64
	Liquidity   string          `gorm:"size:8"`
	TradedAt    time.Time       `gorm:"index:idx_symbol_time,priority:2"`
	CreatedAt   time.Time
}

func (TradeModel) TableName() string { return "trades" }

type AccountModel struct {
	ID        uint64 `gorm:"primaryKey;autoIncrement"`
	UserID    int64  `gorm:"uniqueIndex"`
	Available decimal.Decimal `gorm:"type:decimal(20,3)"`
	Frozen    decimal.Decimal `gorm:"type:decimal(20,3)"`
	UpdatedAt time.Time
}

func (AccountModel) TableName() string { return "accounts" }

type PositionModel struct {
	ID          uint64 `gorm:"primaryKey;autoIncrement"`
	AccountID   uint64 `gorm:"uniqueIndex:uk_account_symbol,priority:1"`
	Symbol      string `gorm:"size:16;uniqueIndex:uk_account_symbol,priority:2"`
	Qty         int64
	AvgCost     decimal.Decimal `gorm:"type:decimal(12,3)"`
	RealizedPnl decimal.Decimal `gorm:"type:decimal(20,3)"`
	UpdatedAt   time.Time
}

func (PositionModel) TableName() string { return "positions" }

type KlineModel struct {
	ID     uint64          `gorm:"primaryKey;autoIncrement"`
	Symbol string          `gorm:"size:16;uniqueIndex:uk_symbol_ts,priority:1"`
	Ts     time.Time       `gorm:"index:idx_kline_ts;uniqueIndex:uk_symbol_ts,priority:2"`
	Open   decimal.Decimal `gorm:"type:decimal(12,3)"`
	High   decimal.Decimal `gorm:"type:decimal(12,3)"`
	Low    decimal.Decimal `gorm:"type:decimal(12,3)"`
	Close  decimal.Decimal `gorm:"type:decimal(12,3)"`
	Volume int64
}

func (KlineModel) TableName() string { return "kline_bars" }

// KlineRange 一次区间查询结果（按时间升序）
type KlineBar struct {
	Ts     time.Time
	Open   decimal.Decimal
	High   decimal.Decimal
	Low    decimal.Decimal
	Close  decimal.Decimal
	Volume int64
}

type SymbolModel struct {
	ID   uint64 `gorm:"primaryKey;autoIncrement"`
	Code string `gorm:"size:16;uniqueIndex"`
	Name string `gorm:"size:64"`
	Type string `gorm:"size:16"`
}

func (SymbolModel) TableName() string { return "symbols" }

// ---------------- 领域对象 <-> 模型 转换 ----------------

func orderToModel(o *match.Order) *OrderModel {
	return &OrderModel{
		ID:            o.ID,
		ClientOrderID: o.ClientOrderID,
		Symbol:        o.Symbol,
		Side:          o.Side.String(),
		Type:          o.Type.String(),
		Price:         o.Price,
		Qty:           o.Qty,
		FilledQty:     o.FilledQty,
		AvgPrice:      o.AvgPrice,
		Status:        string(o.Status),
		Source:        o.Source,
		CreatedAt:     o.CreatedAt,
	}
}

func tradeToModel(t *match.Trade) *TradeModel {
	return &TradeModel{
		TradeID:     t.TradeID,
		Symbol:      t.Symbol,
		Side:        t.TakerSide.String(),
		BuyOrderID:  t.BuyOrderID,
		SellOrderID: t.SellOrderID,
		Price:       t.Price,
		Qty:         t.Qty,
		Liquidity:   t.Liquidity,
		TradedAt:    t.TradedAt,
	}
}

func positionToModel(accountID uint64, p *account.Position) *PositionModel {
	return &PositionModel{
		AccountID:   accountID,
		Symbol:      p.Symbol,
		Qty:         p.Qty,
		AvgCost:     p.AvgCost,
		RealizedPnl: p.RealizedPnl,
	}
}

