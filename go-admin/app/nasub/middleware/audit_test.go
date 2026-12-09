package middleware

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"
	"github.com/go-admin-team/go-admin-core/v2/sdk"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// testAuditDSNRun 让每次开库（含 -count=N 的重跑）都拿一份全新的共享内存
// 库：名字固定时第二遍会撞上第一遍写入的审计行。
var testAuditDSNRun atomic.Int64

func testAuditDSN(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), testAuditDSNRun.Add(1))
}

// newAuditTestEnv 建一台挂了 Audit() 的 gin 引擎 + 一个 sqlite 内存库：
// sdk.Runtime 的 "*" 租户槽指到它，middleware 里 runtime.Orm() 就落在测试库。
func newAuditTestEnv(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(testAuditDSN(t)), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.AuditLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sdk.Runtime.SetDbByTenant("*", db)

	r := gin.New()
	// 身份中间件：模拟 JWT 之后的状态（claims 键与框架一致：identity/nice）
	r.Use(func(c *gin.Context) {
		c.Set(jwt.JwtPayloadKey, jwt.MapClaims{"identity": float64(7), "nice": "tester"})
		c.Next()
	})
	write := func(c *gin.Context) {
		Audit()(c)
		c.JSON(http.StatusOK, gin.H{"code": 200})
	}
	r.POST("/api/v1/nasub/channels", write)
	r.POST("/api/v1/nasub/channels/:id/test", write)
	r.POST("/api/v1/nasub/pools/test", write)
	r.GET("/api/v1/nasub/channels", write)
	r.POST("/api/v1/nasub/other", write)
	return r, db
}

func TestAuditMiddleware(t *testing.T) {
	r, db := newAuditTestEnv(t)
	do := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req, _ := http.NewRequest(method, path, nil)
		r.ServeHTTP(w, req)
		return w
	}
	count := func(t *testing.T) int {
		t.Helper()
		var n int64
		if err := db.Model(&models.AuditLog{}).Count(&n).Error; err != nil {
			t.Fatalf("count: %v", err)
		}
		return int(n)
	}

	if w := do("GET", "/api/v1/nasub/channels"); w.Code != 200 {
		t.Fatalf("GET status = %d", w.Code)
	}
	if n := count(t); n != 0 {
		t.Fatalf("GET recorded %d rows, want 0 (只记写操作)", n)
	}

	// nasub 只剩播报，映射表为空：所有写路由都走兜底行（动作降级 http.post）
	do("POST", "/api/v1/nasub/channels")
	do("POST", "/api/v1/nasub/channels/9/test")
	if n := count(t); n != 2 {
		t.Fatalf("unmapped writes recorded %d rows, want 2", n)
	}

	do("POST", "/api/v1/nasub/other?x=1")
	if n := count(t); n != 3 {
		t.Fatalf("writes recorded %d rows, want 3", n)
	}

	rows := []models.AuditLog{}
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatalf("find: %v", err)
	}
	if rows[0].ActorId != 7 || rows[0].ActorName != "tester" {
		t.Errorf("actor = %d/%q, want 7/tester", rows[0].ActorId, rows[0].ActorName)
	}
	if rows[0].Action != "http.post" {
		t.Errorf("unmapped action = %s, want http.post (降级)", rows[0].Action)
	}
	var d map[string]any
	if err := json.Unmarshal(rows[2].Detail, &d); err != nil {
		t.Fatalf("detail json: %v", err)
	}
	if d["http_route"] != "/api/v1/nasub/other" || d["query"] != "x=1" {
		t.Errorf("detail route/query = %v/%v", d["http_route"], d["query"])
	}
	if ok, _ := d["http_status"].(float64); ok != 200 {
		t.Errorf("detail http_status = %v, want 200", d["http_status"])
	}
}

// 目标 id 从映射表声明的路径参数取；业务失败（response 助手写入的
// "status" 非 200）记成功=false。
func TestAuditMiddlewareTargetIDAndFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(testAuditDSN(t)), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.AuditLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sdk.Runtime.SetDbByTenant("*", db)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(jwt.JwtPayloadKey, jwt.MapClaims{"identity": float64(7), "nice": "tester"})
		c.Next()
	})
	r.POST("/api/v1/nasub/pools/test", func(c *gin.Context) {
		// response.Error 先把业务码写进 "status"，Audit 的后置阶段才读得到
		// （真链路里 handler 在 c.Next() 内跑，顺序天然如此）
		c.Set("status", 500)
		Audit()(c)
		c.JSON(http.StatusOK, gin.H{"code": 500, "msg": "boom"})
	})
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/nasub/pools/test", nil)
	r.ServeHTTP(w, req)

	var row models.AuditLog
	if err := db.First(&row).Error; err != nil {
		t.Fatalf("audit row missing: %v", err)
	}
	if row.Success {
		t.Error("business 500 recorded as success, want false")
	}
}

// covered 路由（服务层已埋点）的失败由中间件补记：服务层只在成功时落笔，
// 连失败一并跳过的话，被拒的敏感写——越权 404、参数校验不过——在审计表里
// 查无此事。成功照旧只留服务层那一行。nasub 只剩播报、映射表为空，covered
// 机制由本测试自备条目验证（测完恢复）。
func TestAuditMiddlewareRecordsCoveredFailures(t *testing.T) {
	installed := []string{
		"POST /api/v1/nasub/channels",
		"POST /api/v1/nasub/channels/:id/test",
		"PUT /api/v1/nasub/channels/:id/key",
		"PUT /api/v1/nasub/users/:id/rates",
	}
	auditRoutes[installed[0]] = auditRoute{action: "channel.create", target: "channel", covered: true}
	auditRoutes[installed[1]] = auditRoute{action: "channel.test", target: "channel", idParam: "id", covered: true}
	auditRoutes[installed[2]] = auditRoute{action: "channel.edit", target: "channel", idParam: "id", covered: true}
	auditRoutes[installed[3]] = auditRoute{action: "rate.grant", target: "rate_apply", idParam: "id", covered: true}
	t.Cleanup(func() {
		for _, k := range installed {
			delete(auditRoutes, k)
		}
	})

	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(testAuditDSN(t)), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.AuditLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sdk.Runtime.SetDbByTenant("*", db)

	// 处理函数的业务结果由 refused 决定：response.Error 会把业务码留在
	// "status"，Audit 的后置阶段读它（真链路里 handler 在 c.Next() 内跑）
	refused := false
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(jwt.JwtPayloadKey, jwt.MapClaims{"identity": float64(7), "nice": "tester"})
		c.Next()
	})
	handle := func(c *gin.Context) {
		if refused {
			c.Set("status", 500)
		}
		Audit()(c)
		c.JSON(http.StatusOK, gin.H{"code": 200})
	}
	r.POST("/api/v1/nasub/channels", handle)
	r.POST("/api/v1/nasub/channels/:id/test", handle)
	r.PUT("/api/v1/nasub/channels/:id/key", handle)
	r.PUT("/api/v1/nasub/users/:id/rates", handle)

	do := func(method, path string) {
		w := httptest.NewRecorder()
		req, _ := http.NewRequest(method, path, nil)
		r.ServeHTTP(w, req)
	}
	count := func(t *testing.T) int64 {
		t.Helper()
		var n int64
		if err := db.Model(&models.AuditLog{}).Count(&n).Error; err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}

	// 成功：covered 路由不落中间件行（服务层那一行负责）
	do("POST", "/api/v1/nasub/channels")
	do("POST", "/api/v1/nasub/channels/9/test")
	do("PUT", "/api/v1/nasub/channels/9/key")
	if n := count(t); n != 0 {
		t.Fatalf("successful covered writes left %d middleware rows, want 0", n)
	}

	// 失败：三条 covered 路由各补一行，动作名与目标 id 取自映射表
	refused = true
	do("POST", "/api/v1/nasub/channels/77/test")
	do("PUT", "/api/v1/nasub/channels/8/key")
	do("PUT", "/api/v1/nasub/users/4/rates")

	var rows []models.AuditLog
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatalf("find: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("%d rows for three refused covered writes, want 3", len(rows))
	}
	for i, want := range []struct{ action, target, id string }{
		{"channel.test", "channel", "77"},
		{"channel.edit", "channel", "8"},
		{"rate.grant", "rate_apply", "4"},
	} {
		if rows[i].Success {
			t.Errorf("%s: a refused write recorded as success", want.action)
		}
		if rows[i].Action != want.action || rows[i].TargetType != want.target || rows[i].TargetId != want.id {
			t.Errorf("row %d = %s/%s/%q, want %s/%s/%q", i, rows[i].Action, rows[i].TargetType, rows[i].TargetId,
				want.action, want.target, want.id)
		}
	}
	var d map[string]any
	if err := json.Unmarshal(rows[0].Detail, &d); err != nil {
		t.Fatalf("detail json: %v", err)
	}
	status, _ := d["http_status"].(float64)
	if d["http_route"] != "/api/v1/nasub/channels/:id/test" || status != 200 {
		t.Errorf("detail = %v; want the route and the HTTP status alongside", d)
	}
}
