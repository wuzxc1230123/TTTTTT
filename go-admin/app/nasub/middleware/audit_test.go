package middleware

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"
	"github.com/go-admin-team/go-admin-core/v2/sdk"
	"github.com/glebarez/sqlite"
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

	// 服务层已埋点的路由（映射表 covered）跳过：上号/测试由 domain 行负责
	do("POST", "/api/v1/nasub/channels")
	do("POST", "/api/v1/nasub/channels/9/test")
	if n := count(t); n != 0 {
		t.Fatalf("covered routes recorded %d rows, want 0 (避免一操作两行)", n)
	}

	// 未埋点路由（pool.test）与完全未映射的新写路由都要有行
	do("POST", "/api/v1/nasub/pools/test")
	do("POST", "/api/v1/nasub/other?x=1")
	if n := count(t); n != 2 {
		t.Fatalf("uncovered writes recorded %d rows, want 2", n)
	}

	rows := []models.AuditLog{}
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatalf("find: %v", err)
	}
	if rows[0].ActorId != 7 || rows[0].ActorName != "tester" {
		t.Errorf("actor = %d/%q, want 7/tester", rows[0].ActorId, rows[0].ActorName)
	}
	if rows[0].Action != "pool.test" || rows[0].TargetType != "pool" {
		t.Errorf("pool.test row = %s/%s, want pool.test/pool", rows[0].Action, rows[0].TargetType)
	}
	if rows[1].Action != "http.post" {
		t.Errorf("unmapped action = %s, want http.post (降级)", rows[1].Action)
	}
	var d map[string]any
	if err := json.Unmarshal(rows[1].Detail, &d); err != nil {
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
