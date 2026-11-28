package store

import (
	"fmt"
	"log"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"simtrade/trading-core/internal/account"
	"simtrade/trading-core/internal/match"
)

// Repo 业务数据持久化仓库（GORM/MySQL）。
// 实现 match.Sink：撮合事件流直接落库，保证订单/成交可追溯。
type Repo struct {
	db *gorm.DB
}

func NewRepo(dsn string) (*Repo, error) {
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		return nil, fmt.Errorf("连接MySQL失败: %w", err)
	}
	return &Repo{db: db}, nil
}

// OnTrade 实现 match.Sink：成交流水落库
func (r *Repo) OnTrade(t *match.Trade) {
	if err := r.db.Create(tradeToModel(t)).Error; err != nil {
		log.Printf("[store] 成交流水落库失败 %s: %v", t.TradeID, err)
	}
}

// OnOrderUpdate 实现 match.Sink：订单状态变更落库（按主键upsert）
func (r *Repo) OnOrderUpdate(e *match.OrderEvent) {
	m := orderToModel(e.Order)
	if m.ClientOrderID == "" {
		m.ClientOrderID = fmt.Sprintf("auto-%d", m.ID)
	}
	if err := r.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns([]string{"filled_qty", "avg_price", "status", "updated_at"}),
	}).Create(m).Error; err != nil {
		log.Printf("[store] 订单落库失败 %d: %v", m.ID, err)
	}
}

// SaveAccount 账户与持仓快照落库（全量upsert）
func (r *Repo) SaveAccount(userID int64, snap account.Snapshot) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		acc := AccountModel{UserID: userID, Available: snap.Available, Frozen: snap.Frozen}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"available", "frozen", "updated_at"}),
		}).Create(&acc).Error; err != nil {
			return err
		}
		if acc.ID == 0 {
			if err := tx.Where("user_id = ?", userID).First(&acc).Error; err != nil {
				return err
			}
		}
		for i := range snap.Positions {
			p := positionToModel(acc.ID, &snap.Positions[i])
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "account_id"}, {Name: "symbol"}},
				DoUpdates: clause.AssignmentColumns([]string{"qty", "avg_cost", "realized_pnl", "updated_at"}),
			}).Create(p).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// LoadSymbols 标的清单
func (r *Repo) LoadSymbols() ([]SymbolModel, error) {
	var list []SymbolModel
	return list, r.db.Order("id").Find(&list).Error
}

// ListOrders 订单查询（支持标的/状态过滤）
func (r *Repo) ListOrders(symbol, status string, limit int) ([]OrderModel, error) {
	q := r.db.Order("id DESC").Limit(limit)
	if symbol != "" {
		q = q.Where("symbol = ?", symbol)
	}
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var list []OrderModel
	return list, q.Find(&list).Error
}

// ListTrades 成交流水查询
func (r *Repo) ListTrades(symbol string, limit int) ([]TradeModel, error) {
	q := r.db.Order("id DESC").Limit(limit)
	if symbol != "" {
		q = q.Where("symbol = ?", symbol)
	}
	var list []TradeModel
	return list, q.Find(&list).Error
}

// LoadAccountID 查询单用户账户主键
func (r *Repo) LoadAccountID(userID int64) (uint64, error) {
	var acc AccountModel
	return acc.ID, r.db.Where("user_id = ?", userID).First(&acc).Error
}

// LoadAccountBalance 读取账户可用资金（服务启动初始化用）
func (r *Repo) LoadAccountBalance(userID int64) (decimal.Decimal, error) {
	var acc AccountModel
	err := r.db.Where("user_id = ?", userID).First(&acc).Error
	return acc.Available, err
}

// RecoverAccount 启动恢复：未终结订单一律撤销，冻结资金回归可用。
// 订单簿不持久化，重启即视为新交易日（回放重置语义），避免内存与DB状态分叉。
func (r *Repo) RecoverAccount(userID int64) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&OrderModel{}).
			Where("status IN ?", []string{"PENDING", "PARTIAL_FILLED"}).
			Update("status", "CANCELLED").Error; err != nil {
			return err
		}
		return tx.Model(&AccountModel{}).Where("user_id = ?", userID).
			Updates(map[string]any{
				"available": gorm.Expr("available + frozen"),
				"frozen":    0,
			}).Error
	})
}

// LoadPositions 加载账户全部持仓（重启恢复用）
func (r *Repo) LoadPositions(userID int64) ([]PositionModel, error) {
	accID, err := r.LoadAccountID(userID)
	if err != nil {
		return nil, err
	}
	var list []PositionModel
	return list, r.db.Where("account_id = ? AND qty > 0", accID).Find(&list).Error
}

// LoadKlines 加载标的全量1分钟K线（升序），用于回放引擎启动
func (r *Repo) LoadKlines(symbol string) ([]KlineBar, error) {
	var rows []KlineModel
	if err := r.db.Where("symbol = ?", symbol).Order("ts ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]KlineBar, 0, len(rows))
	for i := range rows {
		out = append(out, KlineBar{
			Ts: rows[i].Ts, Open: rows[i].Open, High: rows[i].High,
			Low: rows[i].Low, Close: rows[i].Close, Volume: rows[i].Volume,
		})
	}
	return out, nil
}

// LoadKlinesWindow 加载标的 [from, to] 区间K线（升序），seek/追加用
func (r *Repo) LoadKlinesWindow(symbol string, from, to time.Time) ([]KlineBar, error) {
	var rows []KlineModel
	q := r.db.Where("symbol = ?", symbol).Order("ts ASC")
	if !from.IsZero() {
		q = q.Where("ts >= ?", from)
	}
	if !to.IsZero() {
		q = q.Where("ts <= ?", to)
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]KlineBar, 0, len(rows))
	for i := range rows {
		out = append(out, KlineBar{
			Ts: rows[i].Ts, Open: rows[i].Open, High: rows[i].High,
			Low: rows[i].Low, Close: rows[i].Close, Volume: rows[i].Volume,
		})
	}
	return out, nil
}
