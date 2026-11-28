package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config 交易核心服务配置，对应 config/config.yaml
type Config struct {
	Server struct {
		Port       int    `yaml:"port"`
		AdminToken string `yaml:"admin_token"`
	} `yaml:"server"`

	MySQL struct {
		DSN string `yaml:"dsn"`
	} `yaml:"mysql"`

	Redis struct {
		Addr     string `yaml:"addr"`
		Password string `yaml:"password"`
		DB       int    `yaml:"db"`
	} `yaml:"redis"`

	Replay struct {
		CSVDir       string `yaml:"csv_dir"`
		DefaultSpeed int    `yaml:"default_speed"`
	} `yaml:"replay"`

	Market struct {
		SimLiquidity        bool    `yaml:"sim_liquidity"`
		SimSeed             int64   `yaml:"sim_seed"`
		MarketOrderFreezePct float64 `yaml:"market_order_freeze_pct"`
	} `yaml:"market"`
}

// Load 读取并解析 YAML 配置文件；支持环境变量覆盖管理密钥
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取配置文件失败: %w", err)
	}
	cfg := &Config{}
	if err := yaml.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("解析配置文件失败: %w", err)
	}
	if token := os.Getenv("ADMIN_TOKEN"); token != "" {
		cfg.Server.AdminToken = token
	}
	return cfg, nil
}
