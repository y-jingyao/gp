package gateway

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

	"simtrade/trading-core/internal/account"
	"simtrade/trading-core/internal/match"
	"simtrade/trading-core/internal/store"
)

// App 业务网关：HTTP接口层，编排 校验->冻结->撮合->落库 全流程
type App struct {
	engine  *match.Engine
	acc     *account.Service
	repo    *store.Repo
	prices  *PriceRegistry
	symbols map[string]store.SymbolModel
	userID  int64
}

func NewApp(engine *match.Engine, acc *account.Service, repo *store.Repo,
	prices *PriceRegistry, symbols []store.SymbolModel, userID int64) *App {
	app := &App{
		engine:  engine,
		acc:     acc,
		repo:    repo,
		prices:  prices,
		symbols: make(map[string]store.SymbolModel, len(symbols)),
		userID:  userID,
	}
	for _, s := range symbols {
		app.symbols[s.Code] = s
	}
	return app
}

// Routes 注册业务路由（回放管理路由在M3单独注册）
func (a *App) Routes(r *gin.Engine) {
	v1 := r.Group("/api/v1")
	{
		v1.POST("/orders", a.submitOrder)
		v1.DELETE("/orders/:id", a.cancelOrder)
		v1.GET("/orders", a.listOrders)
		v1.GET("/trades", a.listTrades)
		v1.GET("/account", a.getAccount)
		v1.GET("/symbols", a.listSymbols)
		v1.GET("/depth", a.getDepth)
	}
}

// ok / fail 统一响应封装 {code, message, data}
func ok(c *gin.Context, data any)  { c.JSON(http.StatusOK, gin.H{"code": 0, "message": "ok", "data": data}) }
func fail(c *gin.Context, status int, msg string) {
	c.JSON(status, gin.H{"code": status, "message": msg, "data": nil})
}

type submitOrderReq struct {
	Symbol        string `json:"symbol" binding:"required"`
	Side          string `json:"side" binding:"required,oneof=buy sell"`
	Type          string `json:"type" binding:"required,oneof=limit market"`
	Price         string `json:"price"` // decimal字符串，避免浮点精度问题
	Qty           int64  `json:"qty" binding:"required,gt=0"`
	ClientOrderID string `json:"client_order_id"`
	Source        string `json:"source"` // user/strategy，默认user
}

func (a *App) submitOrder(c *gin.Context) {
	var req submitOrderReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if _, ok := a.symbols[req.Symbol]; !ok {
		fail(c, http.StatusBadRequest, "标的不存在: "+req.Symbol)
		return
	}
	if req.Qty%100 != 0 {
		fail(c, http.StatusBadRequest, "数量须为100的整数倍（A股整手）")
		return
	}

	var side match.Side
	var typ match.OrderType
	var price decimal.Decimal
	if req.Side == "buy" {
		side = match.Buy
	} else {
		side = match.Sell
	}
	if req.Type == "limit" {
		typ = match.Limit
		p, err := decimal.NewFromString(req.Price)
		if err != nil || !p.IsPositive() {
			fail(c, http.StatusBadRequest, "限价单价格必须为正数")
			return
		}
		price = p
	} else {
		typ = match.Market
		price = decimal.Zero
	}

	// 市价单参考价：对手盘最优价 -> 最新成交价 -> 撮合引擎行情价 逐级兜底
	var refPrice decimal.Decimal
	if typ == match.Market && side == match.Buy {
		_, asks, err := a.engine.Depth(req.Symbol, 1)
		if err == nil && len(asks) > 0 {
			refPrice = asks[0].Price
		} else if p, ok2 := a.prices.Get(req.Symbol); ok2 {
			refPrice = p
		} else if p, ok3 := a.engine.LastPrice(req.Symbol); ok3 {
			refPrice = p
		}
	}

	// 幂等检查必须先于资金冻结：重复提交直接返回原订单，不重复冻结/撮合
	if req.ClientOrderID != "" {
		if existing, exists := a.engine.GetByClientID(req.ClientOrderID); exists {
			ok(c, orderDTO(existing))
			return
		}
	}

	source := req.Source
	if source == "" {
		source = "user"
	}
	order := &match.Order{
		ID:            a.engine.NextOrderID(),
		ClientOrderID: req.ClientOrderID,
		Symbol:        req.Symbol,
		Side:          side,
		Type:          typ,
		Price:         price,
		Qty:           req.Qty,
		Source:        source,
	}

	// 先冻结后撮合；撮合层拒绝则回滚冻结
	if err := a.acc.FreezeFor(order, refPrice); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	res, err := a.engine.Submit(order)
	if err != nil {
		a.acc.OnRelease(order)
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	ok(c, orderDTO(res.Order))
}

func (a *App) cancelOrder(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		fail(c, http.StatusBadRequest, "订单ID非法")
		return
	}
	symbol := c.Query("symbol")
	if symbol == "" {
		fail(c, http.StatusBadRequest, "缺少symbol参数")
		return
	}
	order, err := a.engine.Cancel(symbol, id)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	ok(c, orderDTO(order))
}

func (a *App) listOrders(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	list, err := a.repo.ListOrders(c.Query("symbol"), strings.ToUpper(c.Query("status")), limit)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]gin.H, 0, len(list))
	for i := range list {
		o := &list[i]
		out = append(out, gin.H{
			"id": o.ID, "client_order_id": o.ClientOrderID, "symbol": o.Symbol,
			"side": o.Side, "type": o.Type, "price": o.Price, "qty": o.Qty,
			"filled_qty": o.FilledQty, "avg_price": o.AvgPrice, "status": o.Status,
			"source": o.Source, "created_at": o.CreatedAt,
		})
	}
	ok(c, out)
}

func (a *App) listTrades(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	list, err := a.repo.ListTrades(c.Query("symbol"), limit)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]gin.H, 0, len(list))
	for i := range list {
		t := &list[i]
		out = append(out, gin.H{
			"trade_id": t.TradeID, "symbol": t.Symbol, "side": t.Side,
			"price": t.Price, "qty": t.Qty,
			"buy_order_id": t.BuyOrderID, "sell_order_id": t.SellOrderID,
			"liquidity": t.Liquidity, "traded_at": t.TradedAt,
		})
	}
	ok(c, out)
}

func (a *App) getAccount(c *gin.Context) {
	snap := a.acc.Snapshot()
	lastPrices := a.prices.Snapshot()

	positions := make([]gin.H, 0, len(snap.Positions))
	marketValue := decimal.Zero
	for i := range snap.Positions {
		p := &snap.Positions[i]
		last := lastPrices[p.Symbol]
		if last.IsZero() {
			last = p.AvgCost // 无成交价时按成本估值
		}
		mv := last.Mul(decimal.NewFromInt(p.Qty))
		marketValue = marketValue.Add(mv)
		positions = append(positions, gin.H{
			"symbol": p.Symbol, "qty": p.Qty, "available_qty": p.AvailableQty(),
			"avg_cost": p.AvgCost, "last_price": last,
			"float_pnl":    last.Sub(p.AvgCost).Mul(decimal.NewFromInt(p.Qty)),
			"realized_pnl": p.RealizedPnl, "market_value": mv,
		})
	}
	ok(c, gin.H{
		"available":   snap.Available,
		"frozen":      snap.Frozen,
		"market_value": marketValue,
		"total_asset": snap.Available.Add(snap.Frozen).Add(marketValue),
		"positions":   positions,
	})
}

func (a *App) listSymbols(c *gin.Context) {
	out := make([]gin.H, 0, len(a.symbols))
	for _, s := range a.symbols {
		out = append(out, gin.H{"code": s.Code, "name": s.Name, "type": s.Type})
	}
	ok(c, out)
}

func (a *App) getDepth(c *gin.Context) {
	symbol := c.Query("symbol")
	if symbol == "" {
		fail(c, http.StatusBadRequest, "缺少symbol参数")
		return
	}
	n, _ := strconv.Atoi(c.DefaultQuery("n", "5"))
	bids, asks, err := a.engine.Depth(symbol, n)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	toPairs := func(entries []match.DepthEntry) [][2]any {
		pairs := make([][2]any, 0, len(entries))
		for _, e := range entries {
			pairs = append(pairs, [2]any{e.Price, e.Qty})
		}
		return pairs
	}
	ok(c, gin.H{"symbol": symbol, "bids": toPairs(bids), "asks": toPairs(asks)})
}

func orderDTO(o *match.Order) gin.H {
	return gin.H{
		"order_id": o.ID, "client_order_id": o.ClientOrderID, "symbol": o.Symbol,
		"side": o.Side.String(), "type": o.Type.String(), "price": o.Price,
		"qty": o.Qty, "filled_qty": o.FilledQty, "avg_price": o.AvgPrice,
		"status": o.Status,
	}
}
