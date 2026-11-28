package main

import (
	"flag"
	"fmt"
	"log"

	"github.com/gin-gonic/gin"

	"simtrade/trading-core/internal/account"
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

	// 启动恢复：未终结订单视为撤销、冻结回归可用、持仓重建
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

	// 撮合引擎 + 事件管道（最新价/落库/账户快照）
	prices := gateway.NewPriceRegistry()
	pipeline := gateway.NewEventPipeline(repo, prices, accSvc, defaultUserID)
	engine := match.NewEngine(codes, accSvc, pipeline, cfg.Market.SimLiquidity)

	// 冷启动：用CSV首行收盘价播种最新价，保证仿真对手盘在回放启动前可用
	if seeds, err := replay.SeedLastPrices(cfg.Replay.CSVDir, codes); err != nil {
		log.Printf("警告: 最新价播种失败(市价单/仿真对手盘暂不可用): %v", err)
	} else {
		for symbol, price := range seeds {
			engine.UpdateLastPrice(symbol, price)
			prices.Set(symbol, price)
		}
		log.Printf("最新价播种完成: %v", seeds)
	}

	// HTTP网关
	app := gateway.NewApp(engine, accSvc, repo, prices, symbols, defaultUserID)
	r := gin.Default()
	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "ok"})
	})
	app.Routes(r)

	log.Printf("trading-core 启动于 :%d，标的: %v", cfg.Server.Port, codes)
	if err := r.Run(fmt.Sprintf(":%d", cfg.Server.Port)); err != nil {
		log.Fatalf("HTTP服务启动失败: %v", err)
	}
}
