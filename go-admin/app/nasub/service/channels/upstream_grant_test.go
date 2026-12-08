package channels

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// 方案决策点 D5：管理员特批的自定义上游 host 只放宽「官方域」这一条——
// 走私语法与内网/回环拒绝原样生效；名单的增删与命中在此钉死。

var grantDBRun atomic.Int64

func grantDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), grantDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.UpstreamGrant{}, &models.Channel{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestNormalizeGrantHostShapes(t *testing.T) {
	ok := []string{"Gw.Example.COM.", "gw.example.com"}
	for _, in := range ok {
		h, err := normalizeGrantHost(in)
		if err != nil || h != "gw.example.com" {
			t.Fatalf("normalizeGrantHost(%q) = %q, %v, want gw.example.com", in, h, err)
		}
	}
	bad := map[string]string{
		"":                       "空",
		"https://gw.example.com": "协议",
		"gw.example.com:8443":    "端口",
		"gw.example.com/path":    "路径",
		"*.example.com":          "通配符",
		"127.0.0.1":              "回环",
		"localhost":              "localhost",
		"10.0.0.5":               "内网",
		"10.0.0.5:80":            "内网端口",
		"intranet":               "无后缀",
	}
	for in, why := range bad {
		if h, err := normalizeGrantHost(in); err == nil {
			t.Fatalf("normalizeGrantHost(%q) = %q, want refused（%s）", in, h, why)
		}
	}
}

// Grant → the set widens by exactly that host → revoke → it closes again.
// Re-granting the same host is one row with the newest note.
func TestGrantRevokeCycle(t *testing.T) {
	db := grantDB(t)
	ctx := context.Background()

	row, err := GrantUpstreamHost(ctx, db, "Gw.Example.Com.", "企业自建网关", 1, "admin")
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if row.Host != "gw.example.com" || row.CreateBy != 1 {
		t.Fatalf("granted row = %+v, want the lowercase host and the actor", row)
	}
	set := UpstreamGrantSet(ctx, db)
	if _, ok := set["gw.example.com"]; !ok || len(set) != 1 {
		t.Fatalf("set = %v, want exactly gw.example.com", set)
	}

	again, err := GrantUpstreamHost(ctx, db, "gw.example.com", "换了个事由", 2, "root")
	if err != nil {
		t.Fatalf("re-grant: %v", err)
	}
	if again.Id != row.Id {
		t.Fatalf("re-grant made row %d, want the same row %d (a set, not a log)", again.Id, row.Id)
	}
	var n int64
	db.Model(&models.UpstreamGrant{}).Count(&n)
	if n != 1 {
		t.Fatalf("%d grant rows, want 1", n)
	}

	if err := RevokeUpstreamHost(ctx, db, row.Id, 1, "admin"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if len(UpstreamGrantSet(ctx, db)) != 0 {
		t.Fatalf("the revoked host still widens the set")
	}
	if err := RevokeUpstreamHost(ctx, db, row.Id, 1, "admin"); err == nil {
		t.Fatalf("revoking twice answered ok, want not-found")
	}

	// 软删行被重新登记时救回来：同一行、事由更新。
	back, err := GrantUpstreamHost(ctx, db, "gw.example.com", "再次特批", 1, "admin")
	if err != nil {
		t.Fatalf("re-grant after revoke: %v", err)
	}
	if back.Id != row.Id || len(UpstreamGrantSet(ctx, db)) != 1 {
		t.Fatalf("re-grant after revoke = %+v, want the row restored", back)
	}
}

// The grant widens exactly the two official-domain checks, by host and only
// by host: everything else (bad shapes, the official domains themselves) is
// untouched. The paste checks run before the whitelist, so a granted host
// still cannot smuggle.
func TestGrantedHostsWidenOnlyTheOfficialDomainChecks(t *testing.T) {
	granted := map[string]struct{}{"gw.example.com": {}}

	// Azure：官方域照常、特批 host 放行、名单外照拒。
	if _, err := azureEndpoint("https://docs-x.openai.azure.com", granted); err != nil {
		t.Fatalf("official azure host refused: %v", err)
	}
	if got, err := azureEndpoint("https://gw.example.com", granted); err != nil || got != "https://gw.example.com" {
		t.Fatalf("granted azure host = %q, %v, want passthrough", got, err)
	}
	if _, err := azureEndpoint("https://other.example.com", granted); err == nil {
		t.Fatalf("an ungranted custom host passed the azure check")
	}
	// 特批 host 也躲不过走私与内网检查（这些在 upstreamURL，先于白名单）。
	if _, err := azureEndpoint("https://gw.example.com#:443", granted); err == nil {
		t.Fatalf("a smuggled granted host passed")
	}
	if _, err := azureEndpoint("https://127.0.0.1", granted); err == nil {
		t.Fatalf("loopback passed")
	}

	// AWS Claude 代理：同一条 widening。
	if !awsClaudeProxyBaseOK("https://gw.example.com", granted) {
		t.Fatalf("granted aws host refused")
	}
	if awsClaudeProxyBaseOK("https://other.example.com", granted) {
		t.Fatalf("an ungranted custom host passed the aws check")
	}
	if !awsClaudeProxyBaseOK("https://bedrock-runtime.us-east-1.amazonaws.com", nil) {
		t.Fatalf("the official aws host no longer passes with an empty grant set")
	}

	// nil 名单 = 从前的一切照旧。
	if _, err := azureEndpoint("https://gw.example.com", nil); err == nil {
		t.Fatalf("a nil grant set let a custom host through")
	}
}

// The empty/missing-table paths fail closed: an unread table reads as an
// empty set, so the official domains remain and nothing opens up by accident.
func TestUpstreamGrantSetFailsClosed(t *testing.T) {
	if got := UpstreamGrantSet(context.Background(), nil); len(got) != 0 {
		t.Fatalf("nil orm = %v, want an empty set", got)
	}
	// 没迁移过的库：AutoMigrate 没建表。
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if got := UpstreamGrantSet(context.Background(), db); len(got) != 0 {
		t.Fatalf("a table-less db = %v, want an empty set", got)
	}
}

// The parse path threads the set: an Azure 三段式 with a granted resource
// host resolves; the same paste without the grant is a 400. This is the
// supplier-facing half of D5 — what the whitelist change buys them.
func TestParseAzureKeyHonoursTheGrant(t *testing.T) {
	raw := "gw.example.com|sk-abc|2024-10-01"
	if _, base, _, err := parseAzureKey(raw, map[string]struct{}{"gw.example.com": {}}); err != nil || base != "https://gw.example.com" {
		t.Fatalf("granted parse = %q, %v, want the pasted host as the base", base, err)
	}
	if _, _, _, err := parseAzureKey(raw, nil); err == nil {
		t.Fatalf("the same paste without the grant passed")
	}
}
