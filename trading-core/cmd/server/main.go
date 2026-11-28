package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"simtrade/trading-core/internal/account"
	"simtrade/trading-core/internal/bus"
	"simtrade/trading-core/internal/config"
	"simtrade/trading-core/internal/gateway"
	"simtrade/trading-core/internal/match"
	"simtrade/trading-core/internal/replay"
	"simtrade/trading-core/internal/store"
)

const defaultUserID int64 = 1

func main() {
	cfgPath := flag.String("config", "config/config.yaml", "配置文件路径")
	flag.Parse()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("加载配置失败: %v", err)
	}

	// 持久化
	repo, err := store.NewRepo(cfg.MySQL.DSN)
	if err != nil {
		log.Fatalf("初始化存储失败: %v", err)
	}

	// 标的清单（撮合引擎按此初始化worker）
	symbols, err := repo.LoadSymbols()
	if err != nil {
		log.Fatalf("加载标的清单失败: %v", err)
	}
	if len(symbols) == 0 {
		log.Fatal("标的清单为空，请先初始化数据库")
	}
	codes := make([]string, 0, len(symbols))
	for _, s := range symbols {
		codes = append(codes, s.Code)
	}

	// 事件总线（Redis Pub/Sub）
	pusher, err := bus.NewPusher(cfg.Redis.Addr, cfg.Redis.Password, cfg.Redis.DB)
	if err != nil {
		log.Fatalf("初始化Redis事件总线失败: %v", err)
	}

	// 启动恢复
	if err := repo.RecoverAccount(defaultUserID); err != nil {
		log.Fatalf("账户恢复失败: %v", err)
	}
	initial, err := repo.LoadAccountBalance(defaultUserID)
	if err != nil {
		log.Fatalf("加载账户失败: %v", err)
	}
	accSvc := account.NewService(initial, cfg.Market.MarketOrderFreezePct)
	if positions, err := repo.LoadPositions(defaultUserID); err != nil {
		log.Fatalf("加载持仓失败: %v", err)
	} else {
		for i := range positions {
			p := &positions[i]
			accSvc.RestorePosition(&account.Position{
				Symbol:      p.Symbol,
				Qty:         p.Qty,
				AvgCost:     p.AvgCost,
				RealizedPnl: p.RealizedPnl,
			})
		}
		if len(positions) > 0 {
			log.Printf("恢复持仓 %d 项", len(positions))
		}
	}

	// 撮合引擎 + 事件管道
	prices := gateway.NewPriceRegistry()
	pipeline := gateway.NewEventPipeline(repo, prices, accSvc, pusher, defaultUserID)
	engine := match.NewEngine(codes, accSvc, pipeline, cfg.Market.SimLiquidity)

	// 加载行情数据（MySQL kline_bars 表，回放统一数据源；也用于冷启动播种最新价）
	bars, timeline, err := replay.LoadFromDB(repo, codes)
	if err != nil {
		log.Fatalf("加载行情数据失败: %v", err)
	}
	for _, sym := range codes {
		if len(bars[sym]) > 0 {
			first := bars[sym][0]
			engine.UpdateLastPrice(sym, first.Close)
			prices.Set(sym, first.Close)
		}
	}

	// WebSocket Hub（事件总线本地出口）
	hub := gateway.NewHub()
	pusher.SetLocalHandler(hub.Publish)

	// 节流器：价格变动时广播账户浮盈，避免每 tick 都推送（高频会卡前端）
	lastAccountPush := time.Time{}
	publishAccountThrottled := func() {
		if time.Since(lastAccountPush) < 400*time.Millisecond {
			return
		}
		lastAccountPush = time.Now()
		pusher.PublishAccount(gateway.AccountPayload(accSvc.Snapshot(), prices))
	}

	// 回放引擎：K线->撮合最新价+总线广播；tick->盘口广播；重置/完成->状态广播
	replayHandlers := replay.Handlers{
		OnQuote: func(symbol string, bar replay.Bar) {
			engine.UpdateLastPrice(symbol, bar.Close)
			prices.Set(symbol, bar.Close)
			pusher.PublishQuote(symbol, bar)
			publishAccountThrottled()
		},
		OnTick: func(t time.Time) {
			for _, sym := range codes {
				bids, asks, err := engine.Depth(sym, 5)
				if err == nil {
					pusher.PublishDepth(sym, bids, asks)
				}
			}
		},
		OnReset: func() {
			pusher.PublishReplayStatus(replay.Progress{State: replay.StateIdle})
			// 重新播种最新价（保证市价单可用）
			for _, sym := range codes {
				if len(bars[sym]) > 0 {
					engine.UpdateLastPrice(sym, bars[sym][0].Close)
					prices.Set(sym, bars[sym][0].Close)
				}
			}
		},
		OnFinished: func() {
			pusher.PublishReplayStatus(replay.Progress{State: replay.StateFinished})
		},
	}
	replayEngine := replay.NewEngine(bars, timeline, replayHandlers,
		replay.WithBaseTick(60*time.Second), // 1x = 现实1分钟推1分钟
		replay.WithSpeedRange(1, 128))
	replayEngine.Start()

	// HTTP网关
	app := gateway.NewApp(engine, accSvc, repo, prices, symbols, defaultUserID)
	replayAdmin := gateway.NewReplayAdmin(replayEngine, pusher, cfg.Server.AdminToken)

	r := gin.Default()
	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	r.GET("/ws", func(c *gin.Context) {
		syms := strings.Split(c.DefaultQuery("symbols", ""), ",")
		clean := make([]string, 0, len(syms))
		for _, s := range syms {
			if s = strings.TrimSpace(s); s != "" {
				clean = append(clean, s)
			}
		}
		hub.ServeWS(c.Writer, c.Request, clean)
	})
	app.Routes(r)
	replayAdmin.Routes(r)

	log.Printf("trading-core 启动于 :%d，标的: %v", cfg.Server.Port, codes)
	if err := r.Run(fmt.Sprintf(":%d", cfg.Server.Port)); err != nil {
		log.Fatalf("HTTP服务启动失败: %v", err)
	}
}