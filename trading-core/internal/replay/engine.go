package replay

import (
	"fmt"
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
	ctlSeek
)

// control 控制命令。Seek 用 target 字段传目标时间
type control struct {
	kind  controlKind
	speed int
	target time.Time
	reply chan any
}

// Engine 历史行情回放引擎。
// 单一控制goroutine持有全部可变状态(actor模型)，免锁；虚拟时钟按分钟推进，
// 同步广播各标的有K线数据（标的间推送隔离：无该分钟数据的标的跳过）。
// baseTick 语义：1x 时每 tickInterval = baseTick/speed 的真实时长推一个虚拟分钟。
// baseTick=1s 为原演示语义（1秒=1分钟），baseTick=60s 为现实语义（1分钟=1分钟）。
type Engine struct {
	bars     map[string][]Bar
	timeline []time.Time
	indexOf  func(t time.Time) int

	handlers Handlers
	baseTick time.Duration // 虚拟1分钟对应的真实时长（倍速的基数）

	minSpeed int // 最低倍速（默认1）
	maxSpeed int // 最高倍速（默认128，防止超大speed把timer重置到非正值）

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

// EngineOption 引擎构造选项
type EngineOption func(*Engine)

// WithBaseTick 设置虚拟1分钟真实时长（默认1s）。64x下120倍即~8ms/tick
func WithBaseTick(d time.Duration) EngineOption {
	return func(e *Engine) { e.baseTick = d }
}

// WithSpeedRange 设置倍速上下限（默认 [1,128]）
func WithSpeedRange(min, max int) EngineOption {
	return func(e *Engine) { e.minSpeed, e.maxSpeed = min, max }
}

func baseTickDefault() time.Duration { return time.Second }

func NewEngine(bars map[string][]Bar, timeline []time.Time, handlers Handlers, opts ...EngineOption) *Engine {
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
	e := &Engine{
		bars:     bars,
		timeline: timeline,
		handlers: Handlers{
			OnQuote:    fill(handlers.OnQuote),
			OnTick:     tick,
			OnReset:    reset,
			OnFinished: finished,
		},
		baseTick: baseTickDefault(),
		minSpeed: 1,
		maxSpeed: 128,
		ctrl:     make(chan control, 32),
		done:     make(chan struct{}),
		state:    StateIdle,
		speed:    1,
	}
	for _, opt := range opts {
		opt(e)
	}
	if e.minSpeed < 1 {
		e.minSpeed = 1
	}
	if e.maxSpeed < 1 {
		e.maxSpeed = 128
	}
	e.speed = e.clampSpeed(e.speed)
	return e
}

func (e *Engine) clampSpeed(s int) int {
	if s < e.minSpeed {
		return e.minSpeed
	}
	if s > e.maxSpeed {
		return e.maxSpeed
	}
	return s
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
			e.speed = e.clampSpeed(c.speed)
		}
		c.reply <- e.speed
	case ctlReset:
		e.idx = 0
		e.paused = false
		e.state = StateIdle
		e.handlers.OnReset()
		c.reply <- e.state
	case ctlSeek:
		// 跳转到目标时间：idx 定位到该时间所在位置（含该分钟）
		idx := -1
		if !c.target.IsZero() {
			idx = e.slotIndex(c.target)
		}
		if idx < 0 {
			c.reply <- "目标时间不在数据范围内"
			return
		}
		e.paused = false
		if e.state == StateFinished {
			e.state = StateIdle
		}
		e.state = StateRunning
		// 立即广播目标点行情（K线+盘口），前端画面直接跳转到该时间；
		// 已推进到 idx 分钟，下一 tick 从 idx+1 继续
		e.publishMinute(e.timeline[idx])
		e.idx = idx + 1
		if e.idx > len(e.timeline) {
			e.idx = len(e.timeline)
		}
		c.reply <- e.snapshot()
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
	if e.idx == 0 {
		// 首次 start：先播种首个行情点（保证画面/价格立即可用）
		e.advanceOne()
	}
	e.paused = false
	e.state = StateRunning
}

// advanceOne 推送当前分钟行情并推进 idx，到尾置 FINISHED 并回调
func (e *Engine) advanceOne() {
	if len(e.timeline) == 0 || e.idx >= len(e.timeline) {
		return
	}
	curr := e.timeline[e.idx]
	e.publishMinute(curr)
	e.idx++
	if e.idx >= len(e.timeline) {
		e.state = StateFinished
		e.handlers.OnFinished()
	}
}

func (e *Engine) snapshot() Progress {
	if len(e.timeline) == 0 {
		return Progress{
			State: e.state, CurrentTime: time.Time{},
			ProgressPct: 0, Speed: e.speed, TotalMinutes: 0,
		}
	}
	// 已推进的最后一分钟：idx 表示"下一分钟的下标"，idx=0 表示尚未推进，展示首根时间
	curr := e.timeline[0]
	if e.idx > 0 {
		curr = e.timeline[e.idx-1]
	}
	pct := float64(e.idx) / float64(len(e.timeline)) * 100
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
			if e.state == StateRunning && !e.paused {
				e.advanceOne()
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
	iv := e.baseTick / time.Duration(e.speed)
	if iv < time.Millisecond {
		iv = time.Millisecond // 下限1ms，防止 NewTimer(0+) 忙转
	}
	return iv
}

// slotIndex 定位时间 t 在 timeline 中的位置（ceil：t 属于哪个槽位）。
// 若 timeline 单调递增且等间隔（本项目1分钟），可直接索引计算；否则二分。
func (e *Engine) slotIndex(t time.Time) int {
	n := len(e.timeline)
	if n == 0 {
		return -1
	}
	first, last := e.timeline[0], e.timeline[n-1]
	if t.Before(first) {
		return 0
	}
	if t.After(last) {
		return n - 1
	}
	// 等间隔快路径：虚拟分钟固定60s
	step := last.Sub(first)
	if n > 1 && step > 0 && step%time.Duration(n-1) == 0 {
		slot := int(t.Sub(first) / (step / time.Duration(n-1)))
		if slot < 0 {
			slot = 0
		}
		if slot >= n {
			slot = n - 1
		}
		return slot
	}
	// 慢路径：二分
	lo, hi := 0, n
	for lo < hi {
		mid := (lo + hi) / 2
		if e.timeline[mid].Before(t) {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo >= n {
		return n - 1
	}
	return lo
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

// Seek 跳转到指定时间（立即生效，并发送该时间点的行情/盘口）
// 返回新的进度快照；时间为空或不在范围内返回错误串。
func (e *Engine) Seek(t time.Time) (Progress, error) {
	r := e.send(control{kind: ctlSeek, target: t, reply: make(chan any, 1)})
	switch v := r.(type) {
	case Progress:
		return v, nil
	case string:
		return Progress{}, fmt.Errorf("%s", v)
	default:
		return Progress{}, fmt.Errorf("seek 未知响应")
	}
}

// SeekIndex 按分钟索引跳转（0..TotalMinutes-1），进度条拖动用（无时间换算误差）
func (e *Engine) SeekIndex(minute int) (Progress, error) {
	n := len(e.timeline)
	if n == 0 {
		return Progress{}, fmt.Errorf("无数据")
	}
	if minute < 0 {
		minute = 0
	}
	if minute >= n {
		minute = n - 1
	}
	return e.Seek(e.timeline[minute])
}

func (e *Engine) ResetReplay() State {
	return e.send(control{kind: ctlReset, reply: make(chan any, 1)}).(State)
}

func (e *Engine) Status() Progress {
	return e.send(control{kind: ctlStatus, reply: make(chan any, 1)}).(Progress)
}
