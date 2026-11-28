package replay

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func d(v float64) decimal.Decimal { return decimal.NewFromFloat(v) }

func mkEngine(t *testing.T, symbols []string, minutes []time.Time) *Engine {
	t.Helper()
	bars := make(map[string][]Bar, len(symbols))
	for _, sym := range symbols {
		list := make([]Bar, 0, len(minutes))
		for _, m := range minutes {
			list = append(list, Bar{Time: m, Open: d(100), High: d(101), Low: d(99), Close: d(100), Volume: 1000})
		}
		bars[sym] = list
	}
	return NewEngine(bars, minutes, Handlers{})
}

func times(day int, hhmm ...string) []time.Time {
	loc := time.FixedZone("CST", 8*3600)
	out := make([]time.Time, 0, len(hhmm))
	for _, hm := range hhmm {
		t, err := time.ParseInLocation("2006-01-02 15:04", "2026-05-"+two(day)+" "+hm, loc)
		if err != nil {
			panic(err)
		}
		out = append(out, t)
	}
	return out
}

func two(n int) string {
	return time.Date(2000, 1, n, 0, 0, 0, 0, time.UTC).Format("02")
}

func TestStateTransitionsAndProgress(t *testing.T) {
	minutes := times(28, "09:31", "09:32", "09:33")
	e := mkEngine(t, []string{"600519", "000001"}, minutes)
	e.Start()
	defer e.Stop()

	if s := e.StartReplay(); s != StateRunning {
		t.Fatalf("Start=%s, want RUNNING", s)
	}
	if s := e.Pause(); s != StatePaused {
		t.Fatalf("Pause=%s, want PAUSED", s)
	}
	if s := e.Resume(); s != StateRunning {
		t.Fatalf("Resume=%s, want RUNNING", s)
	}
	if sp := e.SetSpeed(8); sp != 8 {
		t.Fatalf("SetSpeed=%d, want 8", sp)
	}
	// 重置后进度为0
	if s := e.ResetReplay(); s != StateIdle {
		t.Fatalf("Reset=%s, want IDLE", s)
	}
	if st := e.Status(); st.State != StateIdle || st.ProgressPct != 0 || st.TotalMinutes != 3 {
		t.Fatalf("重置后状态错误: %+v", st)
	}
}

// TestTickPublish 速度1时1个真实tick推进1个虚拟分钟，双标的同时收到K线
func TestTickPublish(t *testing.T) {
	minutes := times(28, "09:31", "09:32")
	got := map[string]int{}
	ticks := 0
	e := NewEngine(mkTestBars(minutes), minutes, Handlers{
		OnQuote: func(symbol string, b Bar) { got[symbol]++ },
		OnTick:  func(t time.Time) { ticks++ },
	})
	e.Start()
	defer e.Stop()
	if s := e.StartReplay(); s != StateRunning {
		t.Fatal("启动失败")
	}
	waitCond(t, func() bool { return ticks >= 2 }, 3*time.Second)
	if ticks != 2 {
		t.Fatalf("OnTick次数=%d, want 2", ticks)
	}
	if got["600519"] != 2 || got["000001"] != 2 {
		t.Fatalf("标的推送次数=%v, want 各2次", got)
	}
	if st := e.Status(); st.State != StateFinished || st.ProgressPct != 100 {
		t.Fatalf("完成后状态=%+v, want FINISHED/100%%", st)
	}
}

// TestFinishedCallbacks 全部推进完触发OnFinished
func TestFinishedCallbacks(t *testing.T) {
	minutes := times(28, "09:31")
	finished := make(chan struct{}, 1)
	e := NewEngine(mkTestBars(minutes), minutes, Handlers{
		OnFinished: func() { finished <- struct{}{} },
	})
	e.Start()
	defer e.Stop()
	e.StartReplay()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("未触发OnFinished")
	}
}

// TestResetClearsState 重置后重新从起点回放
func TestResetClearsState(t *testing.T) {
	minutes := times(28, "09:31", "09:32")
	quotes := 0
	e := NewEngine(mkTestBars(minutes), minutes, Handlers{OnQuote: func(string, Bar) { quotes++ }})
	e.Start()
	defer e.Stop()
	e.StartReplay()
	waitCond(t, func() bool { return quotes >= 2 }, 3*time.Second)
	e.ResetReplay()
	quotes = 0
	e.StartReplay()
	waitCond(t, func() bool { return quotes >= 2 }, 3*time.Second)
	if quotes != 2 {
		t.Fatalf("重置后首tick quote=%d, want 2(双标的)", quotes)
	}
	if st := e.Status(); st.CurrentTime.Format("15:04") != "09:31" {
		t.Fatalf("重置后当前时间 = %v, want 09:31", st.CurrentTime)
	}
}

func mkTestBars(minutes []time.Time) map[string][]Bar {
	bars := make(map[string][]Bar)
	for _, sym := range []string{"600519", "000001"} {
		list := make([]Bar, 0, len(minutes))
		for _, m := range minutes {
			list = append(list, Bar{Time: m, Open: d(100), High: d(101), Low: d(99), Close: d(100), Volume: 1000})
		}
		bars[sym] = list
	}
	return bars
}

func waitCond(t *testing.T, cond func() bool, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("条件超时")
}
