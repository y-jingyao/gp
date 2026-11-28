package gateway

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"simtrade/trading-core/internal/bus"
	"simtrade/trading-core/internal/replay"
)

// ReplayAdmin 回放管理接口（后台演示专用，普通交易界面不暴露入口）
// 路由前缀 /admin，需 X-Admin-Token 鉴权
type ReplayAdmin struct {
	engine   *replay.Engine
	pusher   *bus.Pusher
	adminTok string
}

func NewReplayAdmin(engine *replay.Engine, pusher *bus.Pusher, adminToken string) *ReplayAdmin {
	return &ReplayAdmin{engine: engine, pusher: pusher, adminTok: adminToken}
}

func (a *ReplayAdmin) auth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetHeader("X-Admin-Token") != a.adminTok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"code": http.StatusUnauthorized, "message": "管理密钥无效", "data": nil,
			})
		}
	}
}

// Routes 注册回放管理路由
func (a *ReplayAdmin) Routes(r *gin.Engine) {
	admin := r.Group("/admin", a.auth())
	{
		admin.POST("/replay/start", a.start)
		admin.POST("/replay/pause", a.pause)
		admin.POST("/replay/resume", a.resume)
		admin.POST("/replay/speed", a.setSpeed)
		admin.POST("/replay/seek", a.seek)
		admin.POST("/replay/reset", a.reset)
		admin.GET("/replay/status", a.status)
	}
}

type replayReq struct {
	Speed int `json:"speed"`
}

func (a *ReplayAdmin) start(c *gin.Context) {
	var req replayReq
	_ = c.ShouldBindJSON(&req)
	if req.Speed > 0 {
		a.engine.SetSpeed(req.Speed)
	}
	st := a.engine.StartReplay()
	a.pusher.PublishReplayStatus(a.engine.Status())
	ok(c, st)
}

func (a *ReplayAdmin) pause(c *gin.Context) {
	st := a.engine.Pause()
	a.pusher.PublishReplayStatus(a.engine.Status())
	ok(c, st)
}

func (a *ReplayAdmin) resume(c *gin.Context) {
	st := a.engine.Resume()
	a.pusher.PublishReplayStatus(a.engine.Status())
	ok(c, st)
}

func (a *ReplayAdmin) setSpeed(c *gin.Context) {
	var req replayReq
	_ = c.ShouldBindJSON(&req)
	sp := a.engine.SetSpeed(req.Speed)
	a.pusher.PublishReplayStatus(a.engine.Status())
	ok(c, sp)
}

type seekReq struct {
	Time   string `json:"time"`   // "2006-01-02 15:04:05" Asia/Shanghai（与minute二选一）
	Minute int    `json:"minute"` // 分钟索引 0..TotalMinutes-1，进度条拖动用（精确）
}

func (a *ReplayAdmin) seek(c *gin.Context) {
	var req seekReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	var prog replay.Progress
	var err error
	if req.Minute >= 0 {
		prog, err = a.engine.SeekIndex(req.Minute)
	} else if req.Time != "" {
		loc, errL := time.LoadLocation("Asia/Shanghai")
		if errL != nil {
			fail(c, http.StatusInternalServerError, "时区加载失败")
			return
		}
		t, errP := time.ParseInLocation("2006-01-02 15:04:05", req.Time, loc)
		if errP != nil {
			fail(c, http.StatusBadRequest, "时间格式非法: "+req.Time)
			return
		}
		prog, err = a.engine.Seek(t)
	} else {
		fail(c, http.StatusBadRequest, "缺少time或minute参数")
		return
	}
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	a.pusher.PublishReplayStatus(prog)
	ok(c, prog)
}

func (a *ReplayAdmin) reset(c *gin.Context) {
	st := a.engine.ResetReplay()
	a.pusher.PublishReplayStatus(a.engine.Status())
	ok(c, st)
}

func (a *ReplayAdmin) status(c *gin.Context) {
	ok(c, a.engine.Status())
}