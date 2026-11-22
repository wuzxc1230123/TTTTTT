// Package programapi serves the supplier program API: the new-api-compatible
// paths a script calls with a ptl_ token (design doc D4). It is the only part
// of the module that answers in new-api's envelope — {success, message, data}
// — so a supplier's program works against it unchanged.
package programapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// rateWindow is 120 calls per user per 180s (the design's §4.3): a script
// flooding the shared page rate is stopped without touching anyone else.
var tokens = rateWindow{limit: 120, per: 180 * time.Second}

type rateWindow struct {
	limit int
	per   time.Duration
	mu    sync.Mutex
	start time.Time
	used  map[int64]int
}

func (w *rateWindow) take(key int64) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if now := time.Now(); now.Sub(w.start) >= w.per {
		w.start, w.used = now, map[int64]int{}
	}
	n := min(1, w.limit-w.used[key])
	w.used[key] += n
	return n
}

// errEnvelope answers in new-api's shape.
func errEnvelope(c *gin.Context, status int, msg string) {
	c.AbortWithStatusJSON(status, gin.H{"success": false, "message": msg, "data": nil})
}

// Identity is the owner a ptl_ token resolves to.
type Identity struct {
	UserID   int64
	Username string
}

// Authenticate resolves the Bearer token: SHA-256 against nasub_api_token,
// then the owner's profile existence and enabled status (B2: a disabled
// owner's tokens fail at once; an expired one too).
func Authenticate(orm *gorm.DB, header string) (Identity, error) {
	if len(header) < 7 || header[:7] != "Bearer " {
		return Identity{}, errors.New("未提供 API 令牌")
	}
	clear := header[7:]
	if len(clear) < 8 || clear[:4] != "ptl_" {
		return Identity{}, errors.New("令牌格式不正确")
	}
	sum := sha256.Sum256([]byte(clear))
	var token struct {
		Id       int
		UserId   int
		Username string
		Status   string
		Profile  int64
		Expires  int64
	}
	err := orm.Raw(`
		SELECT t.id, u.user_id AS user_id, u.username, u.status,
		  (SELECT COUNT(*) FROM nasub_portal_profile p WHERE p.user_id = u.user_id) AS profile,
		  t.expires_at AS expires
		FROM nasub_api_token t JOIN sys_user u ON u.user_id = t.user_id
		WHERE t.token_hash = ?`, hex.EncodeToString(sum[:])).Scan(&token).Error
	if err != nil || token.Id == 0 {
		return Identity{}, errors.New("令牌无效")
	}
	if token.Expires > 0 && token.Expires < time.Now().Unix() {
		return Identity{}, errors.New("令牌已过期")
	}
	if token.Status != "2" {
		return Identity{}, errors.New("账号已停用")
	}
	if token.Profile == 0 {
		return Identity{}, errors.New("令牌所有者不是供应商")
	}
	orm.Exec("UPDATE nasub_api_token SET last_used_at = ? WHERE id = ?", time.Now().Unix(), token.Id)
	return Identity{UserID: int64(token.UserId), Username: token.Username}, nil
}

// caller is the channels.Caller a program acts as: the token's owner, always
// a supplier.
func (id Identity) caller() channels.Caller {
	return channels.Caller{UserID: id.UserID, Username: id.Username, Supplier: true}
}

// Register mounts the new-api-compatible paths on r's root (NOT under
// /api/v1: the compatibility is the point, D4). Every handler answers in
// new-api's envelope.
func Register(r *gin.Engine) {
	auth := func(fn func(c *gin.Context, id Identity)) gin.HandlerFunc {
		return func(c *gin.Context) {
			id, err := Authenticate(runtime.Orm(), c.GetHeader("Authorization"))
			if err != nil {
				errEnvelope(c, http.StatusUnauthorized, err.Error())
				return
			}
			if tokens.take(id.UserID) == 0 {
				errEnvelope(c, http.StatusTooManyRequests, "请求过于频繁，请稍后再试")
				return
			}
			fn(c, id)
		}
	}
	// 渠道
	r.GET("/api/channel", auth(channelsList))
	r.POST("/api/channel", auth(channelsCreate))
	r.GET("/api/channel/:id", auth(channelGet))
	r.DELETE("/api/channel/:id", auth(channelDelete))
	r.POST("/api/channel/:id/status", auth(channelStatus))
	r.GET("/api/channel/test/:id", auth(channelTest))
	r.GET("/api/channel/models", auth(channelModels))
	// 自见日志与统计
	r.GET("/api/log/self", auth(logsSelf))
	r.GET("/api/log/self/stat", auth(logsSelfStat))
	r.GET("/api/data/self", auth(dataSelf))
}

func ok(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": data})
}

func fail(c *gin.Context, err error) {
	var ce *channelsErr
	if errors.As(err, &ce) {
		errEnvelope(c, ce.Status, ce.Msg)
		return
	}
	errEnvelope(c, http.StatusBadGateway, "上游暂时不可用")
}

// channelsErr adapts the domain's connection.Error for the envelope.
type channelsErr struct {
	Status int
	Msg    string
}

func (e *channelsErr) Error() string { return e.Msg }

func adapt(err error) error {
	if err == nil {
		return nil
	}
	// 域层错误（*connection.Error）的文案是受控的定长文本，可作客户端文案；
	// 其余（GORM/Mongo/内部错误）可能引用 SQL 与拓扑，只进服务端日志，
	// 程序端拿到固定文案。
	var ce *connection.Error
	if errors.As(err, &ce) {
		return &channelsErr{Status: http.StatusBadRequest, Msg: ce.Msg}
	}
	log.Printf("programapi: %v", err)
	return &channelsErr{Status: http.StatusInternalServerError, Msg: "系统暂时不可用，请稍后再试"}
}

func idOf(c *gin.Context) (int, error) {
	n, err := strconv.Atoi(c.Param("id"))
	if err != nil || n <= 0 {
		return 0, errors.New("无效的渠道 id")
	}
	return n, nil
}

// ---- 渠道 ----

func channelsList(c *gin.Context, id Identity) {
	s := channels.Service{}
	list, count, _, err := s.List(c.Request.Context(), id.caller(), channels.ListQuery{})
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, gin.H{"items": list, "total": count})
}

func channelsCreate(c *gin.Context, id Identity) {
	var req channels.CreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errEnvelope(c, http.StatusBadRequest, "参数不合法")
		return
	}
	orm := runtime.Orm()
	made, err := channels.Create(c.Request.Context(), orm, runtime.Box(), id.UserID, false, req)
	if err != nil {
		fail(c, adapt(err))
		return
	}
	ids := make([]int, len(made))
	newapiIDs := make([]int, len(made))
	for i, m := range made {
		ids[i], newapiIDs[i] = m.ID, m.NewAPIID
	}
	_ = audit.Write(c.Request.Context(), orm, audit.Record{ActorID: int(id.UserID), ActorName: id.Username,
		Action: "channel.create", Target: "channel", TargetID: "token", Success: true,
		Detail: audit.Detail{"count": len(made), "mode": req.Mode, "via": "token"}})
	ok(c, gin.H{"ids": ids, "newapi_ids": newapiIDs})
}

func channelGet(c *gin.Context, id Identity) {
	n, err := idOf(c)
	if err != nil {
		errEnvelope(c, http.StatusBadRequest, err.Error())
		return
	}
	s := channels.Service{}
	item, err := s.Get(c.Request.Context(), id.caller(), n)
	if err != nil {
		fail(c, adapt(err))
		return
	}
	ok(c, item)
}

func channelDelete(c *gin.Context, id Identity) {
	n, err := idOf(c)
	if err != nil {
		errEnvelope(c, http.StatusBadRequest, err.Error())
		return
	}
	s := channels.Service{}
	pending, err := s.SoftDelete(c.Request.Context(), id.caller(), n, int(id.UserID), id.Username)
	if err != nil {
		fail(c, adapt(err))
		return
	}
	ok(c, gin.H{"pending_pools": pending})
}

func channelStatus(c *gin.Context, id Identity) {
	n, err := idOf(c)
	if err != nil {
		errEnvelope(c, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Status int `json:"status"`
	}
	_ = c.ShouldBindJSON(&req)
	s := channels.Service{}
	pending, err := s.SetStatus(c.Request.Context(), id.caller(), n, req.Status, int(id.UserID), id.Username)
	if err != nil {
		fail(c, adapt(err))
		return
	}
	ok(c, gin.H{"pending_pools": pending})
}

func channelTest(c *gin.Context, id Identity) {
	n, err := idOf(c)
	if err != nil {
		errEnvelope(c, http.StatusBadRequest, err.Error())
		return
	}
	s := channels.Service{}
	okRes, msg, secs, err := s.Test(c.Request.Context(), id.caller(), n, 0, newapi.TestOptions{}, int(id.UserID), id.Username)
	if err != nil {
		fail(c, adapt(err))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": okRes, "message": msg, "time": secs, "data": nil})
}

func channelModels(c *gin.Context, id Identity) {
	s := channels.Service{}
	types, err := s.Types(c.Request.Context(), id.caller())
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, types)
}

// ---- 日志与统计（自见） ----

func selfFilter(c *gin.Context) (newapi.Filter, bool) {
	f, err := newapi.ParseFilter(c.Request.URL.Query())
	if err != nil {
		errEnvelope(c, http.StatusBadRequest, err.Error())
		return f, false
	}
	return f, true
}

func logsSelf(c *gin.Context, id Identity) {
	f, okF := selfFilter(c)
	if !okF {
		return
	}
	orm := runtime.Orm()
	ms, err := channels.LogScope(c.Request.Context(), orm, id.caller(), false, 0)
	if err != nil {
		fail(c, err)
		return
	}
	page, err := channels.Logs(c.Request.Context(), orm, id.caller(), false, f, ms, 0)
	if err != nil {
		fail(c, adapt(err))
		return
	}
	ok(c, page)
}

func logsSelfStat(c *gin.Context, id Identity) {
	f, okF := selfFilter(c)
	if !okF {
		return
	}
	orm := runtime.Orm()
	ms, err := channels.LogScope(c.Request.Context(), orm, id.caller(), false, 0)
	if err != nil {
		fail(c, err)
		return
	}
	page, err := channels.Logs(c.Request.Context(), orm, id.caller(), false, f, ms, 0)
	if err != nil {
		fail(c, adapt(err))
		return
	}
	ok(c, page.Stat)
}

func dataSelf(c *gin.Context, id Identity) {
	f, okF := selfFilter(c)
	if !okF {
		return
	}
	orm := runtime.Orm()
	ms, err := channels.LogScope(c.Request.Context(), orm, id.caller(), false, 0)
	if err != nil {
		fail(c, err)
		return
	}
	rows, _, err := channels.Stats(c.Request.Context(), id.caller(), false, f, ms)
	if err != nil {
		fail(c, adapt(err))
		return
	}
	ok(c, rows)
}

var _ = json.Marshal
