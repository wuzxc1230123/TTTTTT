package apis

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"
	"github.com/go-admin-team/go-admin-core/v2/sdk"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
)

var testCallerDSNRun atomic.Int64

// callerUnder answers nasubCaller's view of a request that carries the given
// token claims. The "*" tenant slot points at a fresh sqlite memory library
// (seed may plant rows in it first), so the supplier lookup runs against a
// table: a caller without a profile reads as an admin, as in the process.
func callerUnder(t *testing.T, claims jwt.MapClaims, seed func(*gorm.DB)) channels.Caller {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), testCallerDSNRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.PortalProfile{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if seed != nil {
		seed(db)
	}
	previous := sdk.Runtime.GetDbByTenant("*")
	sdk.Runtime.SetDbByTenant("*", db)
	t.Cleanup(func() { sdk.Runtime.SetDbByTenant("*", previous) })

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/nasub/supplies", nil)
	c.Set(jwt.JwtPayloadKey, claims)
	return nasubCaller(c)
}

// A role's reach rides in the token (PayloadFunc writes sys_role.data_scope
// under "datascope"): scope 1 sees everything, every other scope — and a
// token that carries none — sees the caller's own rows.
func TestNasubCallerReadsTheDataScopeFromTheToken(t *testing.T) {
	got := callerUnder(t, jwt.MapClaims{"identity": float64(1), "nice": "admin", "datascope": "1"}, nil)
	if !got.AllData || got.Supplier || !reflect.DeepEqual(got.Scope(), channels.Filter{}) {
		t.Fatalf("scope-1 admin: AllData=%v Supplier=%v scope=%+v, want the whole table", got.AllData, got.Supplier, got.Scope())
	}
	for name, claims := range map[string]jwt.MapClaims{
		"scoped admin":            {"identity": float64(2), "nice": "scoped", "datascope": "5"},
		"token without the claim": {"identity": float64(2), "nice": "scoped"},
	} {
		got := callerUnder(t, claims, nil)
		if got.AllData || reflect.DeepEqual(got.Scope(), channels.Filter{}) {
			t.Fatalf("%s: AllData=%v scope=%+v, want own rows only", name, got.AllData, got.Scope())
		}
	}
}

// The profile outranks the role: a master agent whose role happens to hold
// scope 1 still reads the family — itself and its sub-suppliers — and
// nothing beyond.
func TestNasubCallerKeepsASupplierInsideTheFamily(t *testing.T) {
	const master, sub = 3, 4
	seed := func(db *gorm.DB) {
		// familyUserIDs reads the create_by chain off sys_user; only the two
		// columns it names are needed.
		if err := db.Exec("CREATE TABLE sys_user (user_id integer PRIMARY KEY, create_by integer)").Error; err != nil {
			t.Fatalf("sys_user: %v", err)
		}
		if err := db.Exec("INSERT INTO sys_user (user_id, create_by) VALUES (?, 1), (?, ?)", master, sub, master).Error; err != nil {
			t.Fatalf("sys_user rows: %v", err)
		}
		rows := []models.PortalProfile{
			{UserId: master, CreatedAt: time.Now(), Level: models.LevelMaster},
			{UserId: sub, CreatedAt: time.Now(), Level: models.LevelSub},
		}
		if err := db.Create(&rows).Error; err != nil {
			t.Fatalf("profiles: %v", err)
		}
	}
	got := callerUnder(t, jwt.MapClaims{"identity": float64(master), "nice": "master", "datascope": "1"}, seed)
	want := channels.Filter{UserIDs: []int64{master, sub}}
	if !got.Supplier || got.Level != models.LevelMaster || !reflect.DeepEqual(got.Scope(), want) {
		t.Fatalf("master agent: Supplier=%v Level=%d scope=%+v, want the family %+v", got.Supplier, got.Level, got.Scope(), want)
	}
}
