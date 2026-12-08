package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"
	"github.com/go-admin-team/go-admin-core/v2/sdk"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/accountstate"
)

// ActiveGuard 每请求读一次账号状态（停用立即生效）。库读不出来时按最后一次
// 读得到的结论把关：停用过的账号照样被挡在外面，而不是在故障窗口里长驱直入；
// 没有结论的账号（新访客）照旧放行——库抖一下不能把全体供应商锁死。
func TestActiveGuardKeepsADisabledAccountOutWhenTheDatabaseCannotAnswer(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(testAuditDSN(t)), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.AuditLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Exec(`CREATE TABLE sys_user (user_id INTEGER PRIMARY KEY, status TEXT)`).Error; err != nil {
		t.Fatalf("sys_user: %v", err)
	}
	seed := func(id int, status string) {
		if err := db.Exec(`INSERT INTO sys_user (user_id, status) VALUES (?, ?)`, id, status).Error; err != nil {
			t.Fatalf("seed user %d: %v", id, err)
		}
	}
	seed(7, "2") // 启用
	seed(8, "1") // 停用
	seed(10, "2")
	sdk.Runtime.SetDbByTenant("*", db)

	reached := map[int]int{}
	serve := func(userID int) int {
		r := gin.New()
		r.Use(func(c *gin.Context) {
			c.Set(jwt.JwtPayloadKey, jwt.MapClaims{"identity": float64(userID), "nice": "who"})
			c.Next()
		})
		r.POST("/api/v1/nasub/channels", func(c *gin.Context) {
			ActiveGuard()(c)
			if c.IsAborted() {
				return
			}
			reached[userID]++
			c.JSON(http.StatusOK, gin.H{"code": 200})
		})
		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodPost, "/api/v1/nasub/channels", nil)
		r.ServeHTTP(w, req)
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != http.StatusOK {
			t.Fatalf("user %d: http %d", userID, w.Code)
		}
		return int(body["code"].(float64))
	}

	// 库读得到：启用放行，停用被挡。
	if code := serve(7); code != 200 {
		t.Fatalf("an active account: code %d, want 200", code)
	}
	if code := serve(8); code != 403 {
		t.Fatalf("a disabled account: code %d, want 403", code)
	}
	// 在本进程里被停用（还没来得及发请求就被停）：守卫已经知道。
	accountstate.Remember(10, false)

	// 库读不到了。
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db handle: %v", err)
	}
	_ = sqlDB.Close()
	if code := serve(8); code != 403 {
		t.Fatalf("the database is down: the disabled account got code %d, want 403 — the outage must not let it in", code)
	}
	if code := serve(10); code != 403 {
		t.Fatalf("the database is down: the account disabled in this process got code %d, want 403", code)
	}
	if code := serve(7); code != 200 {
		t.Fatalf("the database is down: the active account got code %d, want 200 — the outage must not lock it out", code)
	}
	if code := serve(99); code != 200 {
		t.Fatalf("the database is down: an account never checked got code %d, want 200 — nothing is known against it", code)
	}
	for id, want := range map[int]int{7: 2, 99: 1} {
		if reached[id] != want {
			t.Errorf("user %d reached the handler %d times, want %d", id, reached[id], want)
		}
	}
}
