package replay

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"

	"github.com/shopspring/decimal"
)

// SeedLastPrices 冷启动播种最新价：读取各标的CSV首行收盘价，
// 使仿真对手盘/市价单预冻结在回放启动前即有参考价。
// 完整CSV加载器在M3实现，此处仅做轻量首行解析。
func SeedLastPrices(csvDir string, symbols []string) (map[string]decimal.Decimal, error) {
	out := make(map[string]decimal.Decimal, len(symbols))
	for _, symbol := range symbols {
		path := filepath.Join(csvDir, symbol+".csv")
		f, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("打开行情文件失败 %s: %w", path, err)
		}
		rows, err := csv.NewReader(f).ReadAll()
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("解析行情文件失败 %s: %w", path, err)
		}
		if len(rows) < 2 || len(rows[1]) < 6 {
			return nil, fmt.Errorf("行情文件为空或格式非法 %s", path)
		}
		closePrice, err := decimal.NewFromString(rows[1][4])
		if err != nil || !closePrice.IsPositive() {
			return nil, fmt.Errorf("首行收盘价非法 %s: %v", path, rows[1])
		}
		out[symbol] = closePrice
	}
	return out, nil
}
