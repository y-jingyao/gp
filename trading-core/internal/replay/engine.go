package replay

import (
	"sync"
	"time"
)

// State 回放状态
type State string

const (
	StateIdle     State = "IDLE"
	StateRunning  State = "RUNNING"
	StatePaused   State = "PAUSED"
	StateFinished State = "FINISHED"
)

// Handlers 回放事件出口：下游（Redis桥/WebSocket/撮合引擎价格）订阅
type Handlers struct {
	// OnQuote 标的推送一根1分钟K线
	OnQuote func(symbol string, bar Bar)
	// OnTick 全局时钟推进（无论该分钟是否有K线都触发，驱动盘口/价格联动）
	OnTick func(t time.Time)
	// OnReset 回放重置（下游清空K线/盘口状态）
	OnReset func()
	// OnFinished 全量回放完成
	OnFinished func()
}

// Progress 回放进度快照
type Progress struct {
	State        State     `json:"state"`
	CurrentTime  time.Time `json:"current_time"`
	ProgressPct  float64   `json:"progress_pct"`
	Speed        int       `json:"speed"`
	TotalMinutes int       `json:"total_minutes"`
}

type controlKind int8

const (
	ctlStart controlKind = iota + 1
	ctlPause
	ctlResume
	ctlSetSpeed
	ctlReset
	ctlStatus
)

type control struct {
	kind  controlKind
	speed int
	reply chan any
}

// Engine 历史行情回放引擎。
// 单一控制goroutine持有全部可变状态(actor模型)，免锁；虚拟时钟按分钟推进，
// 同步广播各标的有K线数据（标的间推送隔离：无该分钟数据的标的跳过）。
type Engine struct {
	bars     map[string][]Bar
	timeline []time.Time

	handlers Handlers
	baseTick time.Duration // 虚拟1分钟对应的真实时长（倍速的基数）

	ctrl chan control
	done chan struct{}
	wg   sync.WaitGroup
	once sync.Once

	// 以下字段仅控制goroutine访问
	state  State
	speed  int
	idx    int
	paused bool
}

func NewEngine(bars map[string][]Bar, timeline []time.Time, handlers Handlers) *Engine {
	fill := func(f func(string, Bar)) func(string, Bar) {
		if f == nil {
			return func(string, Bar) {}
		}
		return f
	}
	tick := handlers.OnTick
	if tick == nil {
		tick = func(time.Time) {}
	}
	reset := handlers.OnReset
	if reset == nil {
		reset = func() {}
	}
	finished := handlers.OnFinished
	if finished == nil {
		finished = func() {}
	}
	if handlers.OnQuote != nil {
		fill(handlers.OnQuote)
	}
	return &Engine{
		bars:     bars,
		timeline: timeline,
		handlers: Handlers{
			OnQuote:    fill(handlers.OnQuote),
			OnTick:     tick,
			OnReset:    reset,
			OnFinished: finished,
		},
		baseTick: time.Second,
		ctrl:     make(chan control, 32),
		done:     make(chan struct{}),
		state:    StateIdle,
		speed:    1,
	}
}

// Start 启动控制循环（幂等）
func (e *Engine) Start() {
	e.once.Do(func() {
		e.wg.Add(1)
		go e.loop()
	})
}

// Stop 停止控制循环并等待退出
func (e *Engine) Stop() {
	e.Start()
	close(e.done)
	e.wg.Wait()
}

func (e *Engine) send(c control) any {
	e.ctrl <- c
	if c.reply == nil {
		return nil
	}
	return <-c.reply
}

// ---------------- 控制命令处理 ----------------

func (e *Engine) handle(c control) {
	switch c.kind {
	case ctlStart:
		e.stateStart()
		c.reply <- e.state
	case ctlPause:
		if e.state == StateRunning {
			e.state = StatePaused
		}
		e.paused = true
		c.reply <- e.state
	case ctlResume:
		e.paused = false
		if e.state == StatePaused || e.state == StateIdle {
			e.state = StateRunning
		}
		c.reply <- e.state
	case ctlSetSpeed:
		if c.speed > 0 {
			e.speed = c.speed
		}
		c.reply <- e.speed
	case ctlReset:
		e.idx = 0
		e.paused = false
		e.state = StateIdle
		e.handlers.OnReset()
		c.reply <- e.state
	case ctlStatus:
		c.reply <- e.snapshot()
	}
}

func (e *Engine) stateStart() {
	if len(e.timeline) == 0 {
		e.state = StateFinished
		return
	}
	if e.idx >= len(e.timeline) {
		e.idx = 0
	}
	e.paused = false
	if e.state == StateFinished {
		e.state = StateIdle
	}
	e.state = StateRunning
}

func (e *Engine) snapshot() Progress {
	curr := e.timeline[len(e.timeline)-1]
	if e.idx > 0 {
		curr = e.timeline[e.idx-1]
	}
	pct := 0.0
	if len(e.timeline) > 0 {
		pct = float64(e.idx) / float64(len(e.timeline)) * 100
	}
	return Progress{
		State:        e.state,
		CurrentTime:  curr,
		ProgressPct:  pct,
		Speed:        e.speed,
		TotalMinutes: len(e.timeline),
	}
}

func (e *Engine) loop() {
	defer e.wg.Done()
	// 每次tick后按 baseTick/speed 重置计时器，倍速调节立即生效
	timer := time.NewTimer(e.tickInterval())
	defer timer.Stop()

	for {
		select {
		case <-e.done:
			return
		case c := <-e.ctrl:
			e.handle(c)
			// 控制命令可能修改speed，重置计时器（非阻塞排空，避免与tick竞争阻塞）
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(e.tickInterval())
		case <-timer.C:
			if e.state == StateRunning && !e.paused && e.idx < len(e.timeline) {
				curr := e.timeline[e.idx]
				e.publishMinute(curr)
				e.idx++
				if e.idx >= len(e.timeline) {
					e.state = StateFinished
					e.handlers.OnFinished()
				}
			}
			timer.Reset(e.tickInterval())
		}
	}
}

// tickInterval 当前倍速对应的真实tick间隔（baseTick=1s虚拟分钟）
func (e *Engine) tickInterval() time.Duration {
	if e.speed <= 0 {
		return e.baseTick
	}
	return e.baseTick / time.Duration(e.speed)
}

func (e *Engine) publishMinute(t time.Time) {
	// 有该分钟K线的标的各自推送；无K线的标的跳过（标的间推送隔离）
	for symbol, bars := range e.bars {
		if i := e.barIndexFor(bars, t); i >= 0 {
			e.handlers.OnQuote(symbol, bars[i])
		}
	}
	e.handlers.OnTick(t)
}

// barIndexFor 按时间戳二分查找
func (e *Engine) barIndexFor(bars []Bar, t time.Time) int {
	lo, hi := 0, len(bars)
	for lo < hi {
		mid := (lo + hi) / 2
		if bars[mid].Time.Before(t) {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < len(bars) && bars[lo].Time.Equal(t) {
		return lo
	}
	return -1
}

// ---------------- 对外控制接口（线程安全，经channel） ----------------

func (e *Engine) StartReplay() State {
	return e.send(control{kind: ctlStart, reply: make(chan any, 1)}).(State)
}

func (e *Engine) Pause() State {
	return e.send(control{kind: ctlPause, reply: make(chan any, 1)}).(State)
}

func (e *Engine) Resume() State {
	return e.send(control{kind: ctlResume, reply: make(chan any, 1)}).(State)
}

func (e *Engine) SetSpeed(s int) int {
	return e.send(control{kind: ctlSetSpeed, speed: s, reply: make(chan any, 1)}).(int)
}

func (e *Engine) ResetReplay() State {
	return e.send(control{kind: ctlReset, reply: make(chan any, 1)}).(State)
}

func (e *Engine) Status() Progress {
	return e.send(control{kind: ctlStatus, reply: make(chan any, 1)}).(Progress)
}
