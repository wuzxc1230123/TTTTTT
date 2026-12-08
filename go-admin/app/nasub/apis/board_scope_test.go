package apis

import (
	"context"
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
	"go-admin/app/nasub/service/board"
	"go-admin/app/nasub/service/channels"
)

// 方案决策点 D2：/board 对供应商收窄——只出其渠道所在站点，合计只算这些
// 站点，scoped/scope 随信封下发；version+scope 同时相同才 unchanged。管理
// 员的原包原样（无 scoped 字段变化：scoped=false, scope=""）。

var boardDBRun atomic.Int64

func boardFixtureDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), boardDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.PortalProfile{}, &models.Channel{}, &models.ChannelPlacement{}, &models.BoardCache{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// storeBoard writes one cached package row with the given sites and a fresh
// heartbeat (the writer touched it just now — the read side must not call it
// stale).
func storeBoard(t *testing.T, db *gorm.DB, pkg *board.Package) {
	t.Helper()
	if err := board.Save(context.Background(), db, pkg); err != nil {
		t.Fatalf("save board: %v", err)
	}
	if err := board.Touch(context.Background(), db); err != nil {
		t.Fatalf("touch board: %v", err)
	}
}

func boardSite(id int64, up bool, requests int64) board.SiteBoard {
	return board.SiteBoard{PoolID: id, Name: fmt.Sprintf("站%d", id), Up: up, Requests: requests,
		Tokens: requests * 10, QuotaUsd: float64(requests) / 100, OnlineAccounts: 1}
}

func boardPackage() *board.Package {
	return &board.Package{GeneratedAt: 1000, WindowHours: 48, Sites: []board.SiteBoard{
		boardSite(1, true, 100),
		boardSite(2, true, 200),
		boardSite(3, false, 300),
	}, Totals: board.TotalsOf([]board.SiteBoard{boardSite(1, true, 100), boardSite(2, true, 200)})}
}

// boardUnder drives the Board handler as the given caller would see it: the
// "*" tenant slot holds the fixture library, the token carries the claims.
func boardUnder(t *testing.T, db *gorm.DB, claims jwt.MapClaims, query string) (int, map[string]any) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	previous := sdk.Runtime.GetDbByTenant("*")
	sdk.Runtime.SetDbByTenant("*", db)
	t.Cleanup(func() { sdk.Runtime.SetDbByTenant("*", previous) })

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/nasub/board"+query, nil)
	c.Set(jwt.JwtPayloadKey, claims)
	// The process's db middleware puts the tenant handle in the gin context
	// (common/middleware/db.go); MakeOrm reads it from there, not from the
	// runtime slot — the slot swap only answers nasubCaller's IsSupplier.
	c.Set("db", db.WithContext(c.Request.Context()))

	e := &ReadSide{}
	e.Context = c
	e.MakeContext(c).MakeOrm()
	e.Board(c)

	var body struct {
		Code int32          `json:"code"`
		Msg  string         `json:"msg"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the answer %q: %v", rec.Body.String(), err)
	}
	if body.Data == nil {
		body.Data = map[string]any{}
	}
	return int(body.Code), body.Data
}

// seedPlacedRow lays one channel (owned by owner) on one site. The channels
// package owns the real fixture (seedPlacedRows there); this is the local
// stand-in with the same sqlite idiom: soft-delete markers go through a bare
// UPDATE, and live rows need deleted_at = 0 backfilled (sqlite writes NULL
// for the plugin type's zero value).
func seedPlacedRow(t *testing.T, db *gorm.DB, owner, channel int, pool int64) {
	t.Helper()
	c := models.Channel{OwnerUserId: owner, AdminId: 1, Label: "标识", Name: fmt.Sprintf("c%d", channel)}
	c.Id = channel
	if err := db.Create(&c).Error; err != nil {
		t.Fatalf("seed channel %d: %v", channel, err)
	}
	p := models.ChannelPlacement{ChannelId: channel, PoolId: pool, State: models.PlacementCreated}
	if err := db.Create(&p).Error; err != nil {
		t.Fatalf("seed placement %d/%d: %v", channel, pool, err)
	}
	if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0 WHERE id = ?", channel).Error; err != nil {
		t.Fatalf("backfill channel deleted_at: %v", err)
	}
	if err := db.Exec("UPDATE nasub_channel_placement SET deleted_at = 0 WHERE channel_id = ?", channel).Error; err != nil {
		t.Fatalf("backfill placement deleted_at: %v", err)
	}
}

func boardPackageFrom(t *testing.T, data map[string]any) *board.Package {
	t.Helper()
	raw, err := json.Marshal(data["package"])
	if err != nil || data["package"] == nil {
		t.Fatalf("package missing from the answer: %v", err)
	}
	var pkg board.Package
	if err := json.Unmarshal(raw, &pkg); err != nil {
		t.Fatalf("decode package: %v", err)
	}
	return &pkg
}

// A supplier reads only the sites their channels sit on and totals over
// those; the answer carries scoped=true and the site-set stamp the client
// echoes back on its next poll.
func TestBoardForASupplierShowsOnlyTheirSites(t *testing.T) {
	db := boardFixtureDB(t)
	storeBoard(t, db, boardPackage())
	seedPlacedRow(t, db, 7, 101, 1)
	seedPlacedRow(t, db, 7, 102, 3)
	if err := db.Create(&models.PortalProfile{UserId: 7}).Error; err != nil {
		t.Fatalf("seed profile: %v", err)
	}

	code, body := boardUnder(t, db, jwt.MapClaims{"identity": float64(7)}, "")
	if code != 200 {
		t.Fatalf("status = %d, body %v", code, body)
	}
	data := body
	if data["scoped"] != true {
		t.Fatalf("scoped = %v, want true", data["scoped"])
	}
	if data["scope"] != "1,3" {
		t.Fatalf("scope = %v, want \"1,3\"", data["scope"])
	}
	pkg := boardPackageFrom(t, data)
	if len(pkg.Sites) != 2 || pkg.Sites[0].PoolID != 1 || pkg.Sites[1].PoolID != 3 {
		t.Fatalf("supplier reads sites %+v, want pools 1 and 3（2 是别人的渠道，不出现）", pkg.Sites)
	}
	if pkg.Totals.Requests != 100 { // 3 is down: not summed
		t.Fatalf("supplier totals = %+v, want site 1 alone", pkg.Totals)
	}
	if pkg.Totals.OnlineAccounts != 1 {
		t.Fatalf("supplier totals online = %d, want 1", pkg.Totals.OnlineAccounts)
	}
}

// Polling with the version and the scope stamp both: unchanged, no payload.
// The stamp moves when the supplier's channels reach or leave a site even
// though the platform's package did not — then the whole view is sent again.
func TestBoardSupplierShortCircuitNeedsVersionAndScope(t *testing.T) {
	db := boardFixtureDB(t)
	storeBoard(t, db, boardPackage())
	seedPlacedRow(t, db, 7, 101, 1)
	if err := db.Create(&models.PortalProfile{UserId: 7}).Error; err != nil {
		t.Fatalf("seed profile: %v", err)
	}
	claims := jwt.MapClaims{"identity": float64(7)}

	code, body := boardUnder(t, db, claims, "?version=1000&scope=1")
	data := body
	if code != 200 || data["unchanged"] != true || data["package"] != nil {
		t.Fatalf("settled poll = %d %v, want unchanged with no payload", code, data)
	}
	if data["scope"] != "1" || data["scoped"] != true {
		t.Fatalf("settled poll lost its scope echo: %v", data)
	}

	// The site set moved: the package is sent again — with the server's own
	// scope (the client's stamp is only an echo, never the authority).
	code, body = boardUnder(t, db, claims, "?version=1000&scope=1,2")
	data = body
	if data["unchanged"] != false || data["package"] == nil {
		t.Fatalf("a moved scope must resend the package, got %v", data)
	}
	if pkg := boardPackageFrom(t, data); len(pkg.Sites) != 1 || pkg.Sites[0].PoolID != 1 || data["scope"] != "1" {
		t.Fatalf("resend = scope %v, sites %+v, want the server's own set (pool 1)", data["scope"], pkg.Sites)
	}
}

// Admins read the package as the worker wrote it: scoped=false, every site,
// platform totals — and their short-circuit needs only the version (the old
// behaviour, kept).
func TestBoardForAnAdminIsTheWholePackage(t *testing.T) {
	db := boardFixtureDB(t)
	storeBoard(t, db, boardPackage())

	code, body := boardUnder(t, db, jwt.MapClaims{"identity": float64(1), "datascope": "1"}, "")
	data := body
	if data["scoped"] != false || data["scope"] != "" {
		t.Fatalf("admin envelope = scoped %v scope %v, want false/\"\"", data["scoped"], data["scope"])
	}
	pkg := boardPackageFrom(t, data)
	if len(pkg.Sites) != 3 || pkg.Totals.Requests != 300 {
		t.Fatalf("admin reads %d sites, totals %+v, want all sites and their sum", len(pkg.Sites), pkg.Totals)
	}

	code, body = boardUnder(t, db, jwt.MapClaims{"identity": float64(1), "datascope": "1"}, "?version=1000")
	data = body
	if code != 200 || data["unchanged"] != true || data["package"] != nil {
		t.Fatalf("admin settled poll = %v, want unchanged", data)
	}
}

// No cached package yet: the empty envelope still tells a supplier they are
// scoped (an empty site set), so the page's first paint carries the flag.
func TestBoardEmptyPackageStillScopesASupplier(t *testing.T) {
	db := boardFixtureDB(t)
	if err := db.Create(&models.PortalProfile{UserId: 7}).Error; err != nil {
		t.Fatalf("seed profile: %v", err)
	}

	code, body := boardUnder(t, db, jwt.MapClaims{"identity": float64(7)}, "")
	data := body
	if code != 200 || data["scoped"] != true || data["package"] != nil || data["generated_at"] != float64(0) {
		t.Fatalf("empty board for a supplier = %v, want scoped with no package", data)
	}
}

// The read side narrows by the same caller the channels endpoints use — one
// identity, one narrowing everywhere; the exported hook answers the very set
// the envelope's scope stamp names.
func TestBoardScopeComesFromTheSameCallerAsPoolNames(t *testing.T) {
	db := boardFixtureDB(t)
	storeBoard(t, db, boardPackage())
	seedPlacedRow(t, db, 7, 101, 1)
	if err := db.Create(&models.PortalProfile{UserId: 7}).Error; err != nil {
		t.Fatalf("seed profile: %v", err)
	}

	allowed, err := channels.SupplierSites(context.Background(), db, channels.Caller{UserID: 7, Supplier: true})
	if err != nil || len(allowed) != 1 {
		t.Fatalf("SupplierSites = %v, %v, want pool 1", allowed, err)
	}
	if board.ScopeStamp(allowed) != "1" {
		t.Fatalf("ScopeStamp = %q, want \"1\"", board.ScopeStamp(allowed))
	}
	if board.Settled("1000", "1", board.View(boardPackage(), allowed), "1") != true {
		t.Fatalf("a supplier holding the right version and scope reads as unsettled")
	}
}
