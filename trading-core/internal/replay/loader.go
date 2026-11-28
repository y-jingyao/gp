package replay

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/shopspring/decimal"

	"simtrade/trading-core/internal/store"
)

// Bar 一根K线（与CSV规范一致：time,open,high,low,close,volume）
type Bar struct {
	Time   time.Time
	Open   decimal.Decimal
	High   decimal.Decimal
	Low    decimal.Decimal
	Close  decimal.Decimal
	Volume int64
}

// LoadFromDB 从MySQL kline_bars 表加载全部标的的1分钟K线（回放统一数据源）。
// 校验规则与 CSV 版一致：时间严格递增、无重复、OHLC包络合法、量非负。
// 返回 map[symbol][]Bar，并给出全局时间轴并集（升序去重），驱动同步回放。
func LoadFromDB(repo *store.Repo, symbols []string) (map[string][]Bar, []time.Time, error) {
	data := make(map[string][]Bar, len(symbols))
	timeset := make(map[int64]struct{}, 150000)
	for _, symbol := range symbols {
		rows, err := repo.LoadKlines(symbol)
		if err != nil {
			return nil, nil, fmt.Errorf("加载K线 %s 失败: %w", symbol, err)
		}
		if len(rows) == 0 {
			return nil, nil, fmt.Errorf("K线数据为空 %s，请先执行 import_kline.py 导入", symbol)
		}
		bars := make([]Bar, 0, len(rows))
		var prev time.Time
		for _, row := range rows {
			t := row.Ts
			if !prev.IsZero() && !t.After(prev) {
				return nil, nil, fmt.Errorf("K线时间非严格递增 %s: %s <= %s",
					symbol, t.Format("15:04:05"), prev.Format("15:04:05"))
			}
			prev = t
			o, h, l, c, v := row.Open, row.High, row.Low, row.Close, row.Volume
			if !o.IsPositive() || !h.IsPositive() || !l.IsPositive() || !c.IsPositive() {
				return nil, nil, fmt.Errorf("%s K线价格须为正 @ %v", symbol, t)
			}
			if h.LessThan(o) || h.LessThan(c) || l.GreaterThan(o) || l.GreaterThan(c) {
				return nil, nil, fmt.Errorf("%s OHLC包络非法 @ %v", symbol, t)
			}
			if v < 0 {
				return nil, nil, fmt.Errorf("%s 成交量非法 @ %v", symbol, t)
			}
			bars = append(bars, Bar{Time: t, Open: o, High: h, Low: l, Close: c, Volume: v})
			timeset[t.Unix()] = struct{}{}
		}
		data[symbol] = bars
	}

	timeline := make([]time.Time, 0, len(timeset))
	for unix := range timeset {
		timeline = append(timeline, time.Unix(unix, 0))
	}
	sort.Slice(timeline, func(i, j int) bool { return timeline[i].Before(timeline[j]) })
	return data, timeline, nil
}

// Load 从CSV目录加载并校验全部标的的1分钟K线。
// 校验规则：时间严格递增、无重复、OHLC包络合法、量非负，均与Python侧校验一致。
// 返回 map[symbol][]Bar，并给出全局时间轴并集（升序去重），驱动同步回放。
func Load(csvDir string, symbols []string) (map[string][]Bar, []time.Time, error) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return nil, nil, fmt.Errorf("时区加载失败: %w", err)
	}

	data := make(map[string][]Bar, len(symbols))
	timeset := make(map[int64]struct{})
	for _, symbol := range symbols {
		path := filepath.Join(csvDir, symbol+".csv")
		f, err := os.Open(path)
		if err != nil {
			return nil, nil, fmt.Errorf("打开行情文件失败 %s: %w", path, err)
		}
		rows, err := csv.NewReader(f).ReadAll()
		f.Close()
		if err != nil {
			return nil, nil, fmt.Errorf("解析行情文件失败 %s: %w", path, err)
		}
		if len(rows) < 2 {
			return nil, nil, fmt.Errorf("行情文件为空 %s", path)
		}
		header := rows[0]
		if len(header) != 6 ||
			header[0] != "time" || header[1] != "open" || header[2] != "high" ||
			header[3] != "low" || header[4] != "close" || header[5] != "volume" {
			return nil, nil, fmt.Errorf("CSV表头规范不符 %s: %v", path, header)
		}

		bars := make([]Bar, 0, len(rows)-1)
		var prev time.Time
		for i, row := range rows[1:] {
			if len(row) != 6 {
				return nil, nil, fmt.Errorf("%s 第%d行字段数=%d", path, i+2, len(row))
			}
			t, err := time.ParseInLocation("2006-01-02 15:04:05", row[0], loc)
			if err != nil {
				return nil, nil, fmt.Errorf("%s 第%d行时间非法: %v", path, i+2, row[0])
			}
			if !prev.IsZero() && !t.After(prev) {
				return nil, nil, fmt.Errorf("%s 第%d行时间非严格递增: %s <= %s",
					path, i+2, t.Format("15:04:05"), prev.Format("15:04:05"))
			}
			prev = t

			o, errO := decimal.NewFromString(row[1])
			h, errH := decimal.NewFromString(row[2])
			l, errL := decimal.NewFromString(row[3])
			c, errC := decimal.NewFromString(row[4])
			if errO != nil || errH != nil || errL != nil || errC != nil {
				return nil, nil, fmt.Errorf("%s 第%d行数值非法", path, i+2)
			}
			v := decimal.Zero
			if row[5] != "" {
				vv, errV := decimal.NewFromString(row[5])
				if errV != nil {
					return nil, nil, fmt.Errorf("%s 第%d行数值非法: %v", path, i+2, row[5])
				}
				v = vv
			}
			if !o.IsPositive() || !h.IsPositive() || !l.IsPositive() || !c.IsPositive() {
				return nil, nil, fmt.Errorf("%s 第%d行价格须为正", path, i+2)
			}
			if h.LessThan(o) || h.LessThan(c) || l.GreaterThan(o) || l.GreaterThan(c) {
				return nil, nil, fmt.Errorf("%s 第%d行OHLC包络非法: o=%v h=%v l=%v c=%v",
					path, i+2, o, h, l, c)
			}
			if !v.IsInteger() || v.IsNegative() {
				return nil, nil, fmt.Errorf("%s 第%d行成交量非法: %v", path, i+2, row[5])
			}
			bars = append(bars, Bar{Time: t, Open: o, High: h, Low: l, Close: c, Volume: v.IntPart()})
			timeset[t.Unix()] = struct{}{}
		}
		data[symbol] = bars
	}

	timeline := make([]time.Time, 0, len(timeset))
	for unix := range timeset {
		timeline = append(timeline, time.Unix(unix, 0).In(loc))
	}
	sort.Slice(timeline, func(i, j int) bool { return timeline[i].Before(timeline[j]) })
	return data, timeline, nil
}
