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
)

// WorkbenchGuard 是 SupplierGuard 的另一面：穿工作台角色（nasub_portal*）的
// 账号必须带供应商档案。取消供应商身份时角色随档案一起摘掉，但此前签发的
// 令牌在有效期内仍带着 rolekey、仍过 Casbin 的上号白名单——而「无档案」在
// 上号路径里被当成管理员自带号（永不出账）。角色是配置、档案才是事实。
func TestWorkbenchGuardNeedsTheProfile(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(testAuditDSN(t)), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.PortalProfile{}, &models.AuditLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sdk.Runtime.SetDbByTenant("*", db)
	if err := db.Create(&models.PortalProfile{UserId: 7}).Error; err != nil {
		t.Fatalf("seed profile: %v", err)
	}

	// 每个用例一台引擎：身份中间件按用例写 claims，处理函数只在放行时才跑
	reached := 0
	serve := func(roleKey string, userID int) (int, map[string]any) {
		r := gin.New()
		r.Use(func(c *gin.Context) {
			claims := jwt.MapClaims{"identity": float64(userID), "nice": "who"}
			if roleKey != "" {
				claims["rolekey"] = roleKey
			}
			c.Set(jwt.JwtPayloadKey, claims)
			c.Next()
		})
		r.POST("/api/v1/nasub/channels", func(c *gin.Context) {
			WorkbenchGuard()(c)
			if c.IsAborted() {
				return
			}
			reached++
			c.JSON(http.StatusOK, gin.H{"code": 200})
		})
		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodPost, "/api/v1/nasub/channels", nil)
		r.ServeHTTP(w, req)
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}

	for _, tc := range []struct {
		name     string
		roleKey  string
		userID   int
		wantCode int
		reaches  bool
	}{
		{"供应商：角色与档案齐全", models.RoleKeyPortal, 7, 200, true},
		{"总代角色带档案", models.RoleKeyPortalMaster, 7, 200, true},
		{"平台管理员不带档案：不归它管", "admin", 8, 200, true},
		{"没有角色声明的令牌：交给后面的链", "", 8, 200, true},
		{"供应商角色、档案已摘（旧令牌）", models.RoleKeyPortal, 8, 403, false},
		{"总代角色、档案已摘", models.RoleKeyPortalMaster, 8, 403, false},
		{"子供应商角色、档案已摘", models.RoleKeyPortalSub, 8, 403, false},
	} {
		before := reached
		code, body := serve(tc.roleKey, tc.userID)
		if code != http.StatusOK || int(body["code"].(float64)) != tc.wantCode {
			t.Errorf("%s: http %d body %v; want business code %d", tc.name, code, body, tc.wantCode)
		}
		if got := reached-before == 1; got != tc.reaches {
			t.Errorf("%s: handler reached = %v, want %v", tc.name, got, tc.reaches)
		}
	}

	// 拒绝留痕：一条 user.workspace_without_profile，动作名说明是哪一面拦的
	var rows []models.AuditLog
	if err := db.Where("action = ?", "user.workspace_without_profile").Find(&rows).Error; err != nil {
		t.Fatalf("read refusals: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("%d refusal rows, want 3 (the three profile-less workspace accounts)", len(rows))
	}
	if rows[0].Success || rows[0].ActorId != 8 || rows[0].TargetId != "/api/v1/nasub/channels" {
		t.Errorf("refusal row = success %v actor %d target %q; want a failed row by user 8 naming the route",
			rows[0].Success, rows[0].ActorId, rows[0].TargetId)
	}

	// 档案读不出来：拒绝而不是放行
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db handle: %v", err)
	}
	_ = sqlDB.Close()
	if code, body := serve(models.RoleKeyPortal, 7); code != http.StatusOK || int(body["code"].(float64)) != 500 {
		t.Fatalf("unreadable profile: http %d body %v; want business code 500", code, body)
	}
}
