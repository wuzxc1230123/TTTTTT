package connection

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/secret"
)

// 开池（Load / RetryOnce）的行为测试，对着一个登录模式的 new-api 替身。
// 这条路此前零测试：一个池子的一笔回写失败会让整集站点弃掉，重开也只
// 在成功时才替换——页面上的失联原因一直停在最早的那一条。

// fakeSite 是登录模式的 new-api 替身。mode 决定它怎么坏：0 正常，
// 1 登录被拒，2 登录成功但管理接口拒绝令牌。
type fakeSite struct {
	mode   atomic.Int32
	logins atomic.Int32
}

func newFakeSite(t *testing.T) (*fakeSite, *httptest.Server) {
	t.Helper()
	f := &fakeSite{}
	reply := func(w http.ResponseWriter, status int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = fmt.Fprint(w, body)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) {
		f.logins.Add(1)
		if f.mode.Load() == 1 {
			reply(w, http.StatusOK, `{"success":false,"message":"用户名或密码错误"}`)
			return
		}
		exp := time.Now().Add(time.Hour).Unix()
		reply(w, http.StatusOK, fmt.Sprintf(`{"success":true,"message":"","data":{"access_token":"jwt","access_expires_at":%d,"session":{"sid":"sid-1"}}}`, exp))
	})
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		if f.mode.Load() == 2 {
			reply(w, http.StatusUnauthorized, `{"success":false,"message":"无权进行此操作，仅管理员可用"}`)
			return
		}
		reply(w, http.StatusOK, `{"success":true,"message":"","data":{"items":[],"total":0}}`)
	})
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, `{"success":true,"message":"","data":{"quota_per_unit":500000}}`)
	})
	mux.HandleFunc("/api/user/self", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, `{"success":true,"message":"","data":{"username":"admin"}}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return f, srv
}

// seedPoolRow 存一个登录模式的站点，地址指向 base。
func seedPoolRow(t *testing.T, db *gorm.DB, box *secret.Box, name, base string) int64 {
	t.Helper()
	id, _ := mergeSave(t, db, box, 0, Input{Name: name, BaseURL: base, PAT: "admin:s3cret-pass"})
	return id
}

// 一个池子的单位回写失败（应用库这一笔写不进去）只坏这一笔：池子照常
// 打开——内存里的单位就是站点刚答的——别的池子也在。此前它让整个开池
// 失败，Load 弃掉整集，worker 带着零站点空转到重启。
func TestLoadKeepsTheSetWhenTheUnitsWriteFails(t *testing.T) {
	db := newTestDB(t)
	box := newTestBox(t, 0x10)
	_, blocked := newFakeSite(t)
	_, fine := newFakeSite(t)
	idA := seedPoolRow(t, db, box, "pa", blocked.URL)
	idB := seedPoolRow(t, db, box, "pb", fine.URL)
	// 应用库拒写这一列，其余列照常（登录会话与服务身份仍要落库）。
	if err := db.Exec(`CREATE TRIGGER no_unit BEFORE UPDATE OF quota_per_unit ON nasub_pool
		BEGIN SELECT RAISE(ABORT, 'unit is read-only'); END`).Error; err != nil {
		t.Fatalf("trigger: %v", err)
	}

	pools, err := Load(context.Background(), db, box)
	if err != nil {
		t.Fatalf("Load: %v — one unwritable row must not cost the whole set", err)
	}
	for _, id := range []int64{idA, idB} {
		p := pools.Get(id)
		if p == nil || p.Reason != "" || p.API == nil || p.QuotaPerUnit != 500000 {
			t.Fatalf("pool %d = %+v, want open with the unit the site answered", id, p)
		}
	}
	var row models.Pool
	if err := db.First(&row, "id = ?", idA).Error; err != nil {
		t.Fatal(err)
	}
	if row.QuotaPerUnit != 0 {
		t.Fatalf("stored unit = %v, want the row untouched — the write must really have failed", row.QuotaPerUnit)
	}
	if row.LoginSession == nil || len(row.LoginSession) == 0 {
		t.Fatal("the login session was not persisted: the trigger must only refuse the unit column")
	}
}

// 重开只在成功时才替换，页面上的失联原因就停在最早那一条：站点从「拒绝
// 令牌」变成「登录被拒」之后，管理员看到的还是旧原因，照着它排查不到点上。
// 仍然失联的池子带上这次的原因；恢复了照常顶替。
func TestRetryOnceShowsWhyThePoolIsStillDown(t *testing.T) {
	db := newTestDB(t)
	box := newTestBox(t, 0x11)
	site, srv := newFakeSite(t)
	id := seedPoolRow(t, db, box, "p", srv.URL)
	ctx := context.Background()

	site.mode.Store(2)
	pools, err := Load(ctx, db, box)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := pools.Get(id).Reason; got != "new-api 拒绝了 PAT，请检查令牌和权限" {
		t.Fatalf("reason = %q, want the refused token", got)
	}

	site.mode.Store(1) // 换了一种坏法
	pools.RetryOnce(ctx, db, box)
	if got := pools.Get(id).Reason; got != "连接失败" {
		t.Fatalf("reason = %q, want the one of this attempt (the login was refused)", got)
	}

	site.mode.Store(0)
	pools.RetryOnce(ctx, db, box)
	if up := pools.Get(id); up.Reason != "" || up.API == nil || up.QuotaPerUnit != 500000 {
		t.Fatalf("pool = %+v, want back in place once it opens", up)
	}
}

// 换登录账号保存后，站点行里的会话与服务身份清空，重新开池按新身份登录并
// 落库；还开在旧行上的连接器（开池时记的旧版本号）不能把旧账号的会话写
// 回去——保存到重新开池之间、别的副本还没重载时，它都在跑。
func TestReconnectResetsTheSessionUnderTheNewLogin(t *testing.T) {
	db := newTestDB(t)
	box := newTestBox(t, 0x13)
	_, srv := newFakeSite(t)
	id := seedPoolRow(t, db, box, "p", srv.URL)
	ctx := context.Background()

	pools, err := Load(ctx, db, box)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if p := pools.Get(id); p == nil || p.Reason != "" || p.ServiceIdentity != "admin" {
		t.Fatalf("pool = %+v, want open as admin", p)
	}
	var before models.Pool
	if err := db.First(&before, "id = ?", id).Error; err != nil {
		t.Fatalf("reload row: %v", err)
	}
	if len(before.LoginSession) == 0 {
		t.Fatal("the first open persisted no session")
	}
	stale := poolSessionStore(db, box, id, int(before.Version)) // 还开在旧版本上的连接器

	// 管理员换成另一个登录账号保存
	m, err := Merge(db, box, id, Input{Name: "p", BaseURL: srv.URL, PAT: "ops:another-pass"})
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if _, err := Save(ctx, db, box, m, 1); err != nil {
		t.Fatalf("Save: %v", err)
	}
	var cleared models.Pool
	if err := db.First(&cleared, "id = ?", id).Error; err != nil {
		t.Fatalf("reload row: %v", err)
	}
	if len(cleared.LoginSession) != 0 || cleared.ServiceIdentity != "" {
		t.Fatalf("the old login's session (%d bytes) / identity %q survived the save",
			len(cleared.LoginSession), cleared.ServiceIdentity)
	}

	// 旧连接器续期后想把会话写回去：落空
	if err := stale.Save(`{"jwt":"old","refresh":"r","sid":"s"}`); err == nil {
		t.Fatal("a client opened on the earlier row wrote its session back")
	}
	if err := db.First(&cleared, "id = ?", id).Error; err != nil {
		t.Fatalf("reload row: %v", err)
	}
	if len(cleared.LoginSession) != 0 {
		t.Fatalf("the stale client's session (%d bytes) landed over the cleared column", len(cleared.LoginSession))
	}

	// 重新开池：按新账号登录、落新会话，服务身份是新登录名
	if _, err := Load(ctx, db, box); err != nil {
		t.Fatalf("Load after the save: %v", err)
	}
	var after models.Pool
	if err := db.First(&after, "id = ?", id).Error; err != nil {
		t.Fatalf("reload row: %v", err)
	}
	if len(after.LoginSession) == 0 {
		t.Fatal("the reopened client persisted no session")
	}
	if after.ServiceIdentity != "ops" {
		t.Fatalf("service identity = %q after switching the login; want the new login name", after.ServiceIdentity)
	}
}

// 「还没配站点」是带原因的 ErrUnavailable：runtime 靠 errors.Is 认它（此前
// 用 == 比较包装过的错误，永远不相等）；站点行读不出来则是别的错。
func TestLoadSeparatesNoPoolsFromAnUnreadableTable(t *testing.T) {
	ctx := context.Background()
	box := newTestBox(t, 0x12)

	_, err := Load(ctx, newTestDB(t), box)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Load on an empty table = %v, want ErrUnavailable", err)
	}

	bare, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if pools, err := Load(ctx, bare, box); err == nil || errors.Is(err, ErrUnavailable) || pools != nil {
		t.Fatalf("Load without the table = (%v, %v), want a plain error and no set", pools, err)
	}
}
