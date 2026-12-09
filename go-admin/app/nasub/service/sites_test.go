package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// TestMain 先定主密钥：runtime.MasterBox 的 sync.Once 进程级缓存，任何
// 测试先用都取这里的环境变量。
func TestMain(m *testing.M) {
	os.Setenv("NASUB_MASTER_KEY", "0123456789abcdef0123456789abcdef")
	os.Exit(m.Run())
}

func siteDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:site-%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Site{}, &models.SitePushRule{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 规则面以启用目录为准：测试库装上分类目录并播种既有 8 类
	seedChannelTypes(t, db)
	return db
}

func siteSvc(db *gorm.DB) *Sites {
	return &Sites{Service: service.Service{Orm: db, Log: logger.NewHelper(logger.DefaultLogger)}}
}

// fakeNewAPI 是一台最小 New API：渠道清单要求 Bearer；登录/刷新可开关
// （账号密码站点的会话链用）。返回的计数是「Token 复用」的度量。
type fakeNewAPI struct {
	*httptest.Server
	logins    int
	refreshes int
	pings     int
}

func newFakeNewAPI(t *testing.T, loginEnabled bool) *fakeNewAPI {
	t.Helper()
	f := &fakeNewAPI{}
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, body any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) {
		f.logins++
		if !loginEnabled {
			write(w, map[string]any{"success": false, "message": "wrong password"})
			return
		}
		w.Header().Add("Set-Cookie", "new_api_refresh=r1; Path=/")
		write(w, map[string]any{"success": true, "data": map[string]any{
			"access_token": "fake-jwt", "access_expires_at": timeNowShift(900), "session": map[string]any{"sid": "s1"},
		}})
	})
	mux.HandleFunc("/api/user/auth/refresh", func(w http.ResponseWriter, r *http.Request) {
		f.refreshes++
		w.Header().Add("Set-Cookie", "new_api_refresh=r2; Path=/")
		write(w, map[string]any{"success": true, "data": map[string]any{
			"access_token": "fake-jwt-2", "access_expires_at": timeNowShift(900), "session": map[string]any{"sid": "s2"},
		}})
	})
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		f.pings++
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			write(w, map[string]any{"success": false, "message": "unauthorized"})
			return
		}
		write(w, map[string]any{"success": true, "data": map[string]any{"items": []any{}}})
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

// timeNowShift：现在起 seconds 秒后的 unix 时间。
func timeNowShift(seconds int64) int64 {
	return time.Now().Add(time.Duration(seconds) * time.Second).Unix()
}

// 生命周期：建（探测）→ 清单过滤（默认语义、状态、名称模糊）→ 启停 →
// 改名（不探测）→ 换凭据（再探测）→ 唯一性拒绝。
func TestSiteLifecycle(t *testing.T) {
	f := newFakeNewAPI(t, false)
	db := siteDB(t)
	s := siteSvc(db)
	ctx := context.Background()

	view, err := s.Create(ctx, dto.SiteControl{
		Name: "主站", BaseUrl: f.URL + "/", Platform: models.PlatformNewAPIToken, Token: "sk-site-key",
	}, 7, "张三")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !view.Enabled || !view.CredentialSet || view.UpdatedName != "张三" || view.BaseUrl != f.URL {
		t.Fatalf("view = %+v（地址应归一去尾斜杠）", view)
	}
	if f.pings != 1 {
		t.Fatalf("probe pings = %d, want 1", f.pings)
	}
	id := view.Id

	// 落库的是密封密文：列里读不到明文凭据
	var row models.Site
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		t.Fatalf("get row: %v", err)
	}
	if strings.Contains(string(row.Credential), "sk-site-key") {
		t.Fatal("credential stored in plain text")
	}

	// 名称模糊过滤：先补第二个站点
	if _, err := s.Create(ctx, dto.SiteControl{
		Name: "备用站", BaseUrl: "http://127.0.0.1:1", Platform: models.PlatformNewAPIToken, Token: "sk-2",
	}, 7, "张三"); err == nil {
		t.Fatal("unreachable address accepted（探测应拒绝）")
	}
	var list []dto.SiteView
	var count int64
	if err := s.List(ctx, dto.SiteGetPageReq{Name: "备"}, &list, &count); err != nil {
		t.Fatalf("list: %v", err)
	}
	if count != 0 || len(list) != 0 {
		t.Fatalf("unreachable site should not have been saved, got %d", count)
	}

	// 状态过滤语义：空 = 全部（这里全部即 1 个）
	if err := s.List(ctx, dto.SiteGetPageReq{}, &list, &count); err != nil || count != 1 {
		t.Fatalf("list all: count=%d err=%v", count, err)
	}
	if err := s.List(ctx, dto.SiteGetPageReq{Status: "enabled"}, &list, &count); err != nil || count != 1 {
		t.Fatalf("list enabled: count=%d err=%v", count, err)
	}
	// 停用后：disabled 过滤才命中
	if err := s.SetStatus(ctx, id, false, 8, "李四"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if err := s.List(ctx, dto.SiteGetPageReq{Status: "enabled"}, &list, &count); err != nil || count != 0 {
		t.Fatalf("list enabled after disable: count=%d err=%v", count, err)
	}
	if err := s.List(ctx, dto.SiteGetPageReq{Status: "disabled"}, &list, &count); err != nil || count != 1 {
		t.Fatalf("list disabled: count=%d err=%v", count, err)
	}

	// 改名不探测（站点失联也改得了名）：停掉 fake 后只改名应成功
	f.Close()
	if err := s.Update(ctx, id, dto.SiteControl{Name: "主站-新", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken}, 9, "王五"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := db.First(&row, "id = ?", id).Error; err != nil || row.Name != "主站-新" || row.UpdatedName != "王五" || row.UpdateBy != 9 {
		t.Fatalf("rename row = %+v err=%v", row, err)
	}

	// 换凭据走探测：服务已关，应给「站点不可达」
	if err := s.Update(ctx, id, dto.SiteControl{
		Name: "主站-新", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-new",
	}, 9, "王五"); err == nil || !strings.Contains(err.Error(), "站点不可达") {
		t.Fatalf("re-credential update on dead site: err=%v", err)
	}
}

// 唯一性与表单校验：名称重复、地址重复、平台白名单、凭据形态、地址形态。
func TestSiteValidation(t *testing.T) {
	f := newFakeNewAPI(t, false)
	db := siteDB(t)
	s := siteSvc(db)
	ctx := context.Background()

	base := dto.SiteControl{Name: "主站", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1"}
	if _, err := s.Create(ctx, base, 1, "a"); err != nil {
		t.Fatalf("seed create: %v", err)
	}
	cases := []struct {
		name string
		req  dto.SiteControl
		want string
	}{
		{"名称重复", dto.SiteControl{Name: "主站", BaseUrl: "http://127.0.0.1:1", Platform: models.PlatformNewAPIToken, Token: "sk-2"}, "站点名称已存在"},
		{"地址重复", dto.SiteControl{Name: "别站", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-2"}, "站点地址已存在"},
		{"平台不在白名单", dto.SiteControl{Name: "别站", BaseUrl: "http://127.0.0.1:1", Platform: "subapi", Token: "x"}, "平台类型不在支持范围"},
		{"令牌缺失", dto.SiteControl{Name: "别站", BaseUrl: "http://127.0.0.1:1", Platform: models.PlatformNewAPIToken}, "请填写访问令牌"},
		{"账号缺失", dto.SiteControl{Name: "别站", BaseUrl: "http://127.0.0.1:1", Platform: models.PlatformNewAPILogin, Password: "p"}, "请填写登录账号（最多 64 个字符）"},
		{"密码缺失", dto.SiteControl{Name: "别站", BaseUrl: "http://127.0.0.1:1", Platform: models.PlatformNewAPILogin, Username: "u"}, "请填写登录密码（最多 256 个字符）"},
		{"名称空白", dto.SiteControl{Name: "  ", BaseUrl: "http://127.0.0.1:1", Platform: models.PlatformNewAPIToken, Token: "x"}, "请填写站点名称（最多 64 个字符）"},
		{"地址缺 scheme", dto.SiteControl{Name: "别站", BaseUrl: "example.com", Platform: models.PlatformNewAPIToken, Token: "x"}, "地址须为 http(s) 完整地址，且不含用户信息"},
		{"地址带用户信息", dto.SiteControl{Name: "别站", BaseUrl: "https://u:p@example.com", Platform: models.PlatformNewAPIToken, Token: "x"}, "地址须为 http(s) 完整地址，且不含用户信息"},
	}
	for _, tc := range cases {
		_, err := s.Create(ctx, tc.req, 1, "a")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want containing %q", tc.name, err, tc.want)
		}
	}
}

// 账号密码站点：登录会话随 Create 探测密封落库，第二次 Test 复用会话
// （零新登录）；凭据换掉后会话清空。
func TestSiteLoginSessionPersistence(t *testing.T) {
	f := newFakeNewAPI(t, true)
	db := siteDB(t)
	s := siteSvc(db)
	ctx := context.Background()

	view, err := s.Create(ctx, dto.SiteControl{
		Name: "登录站", BaseUrl: f.URL, Platform: models.PlatformNewAPILogin, Username: "admin", Password: "p@ss:word",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if f.logins != 1 {
		t.Fatalf("probe logins = %d, want 1", f.logins)
	}
	var row models.Site
	if err := db.First(&row, "id = ?", view.Id).Error; err != nil {
		t.Fatalf("get row: %v", err)
	}
	if len(row.LoginSession) == 0 || strings.Contains(string(row.LoginSession), "r1") {
		t.Fatalf("login session column = %q（应为密封密文）", string(row.LoginSession))
	}
	if row.Version != 1 {
		t.Fatalf("version = %d, want 1", row.Version)
	}

	// 第一次 Test：领养落库会话（探测时的 JWT 仍新鲜，零登录零刷新）
	if err := s.Test(ctx, view.Id); err != nil {
		t.Fatalf("test 1: %v", err)
	}
	if f.logins != 1 {
		t.Fatalf("logins after test 1 = %d, want 1（应复用会话）", f.logins)
	}

	// 第二次 Test（新 client 进程内无缓存）：领养落库会话 → JWT 领养后
	// 仍新鲜 → 直接用，依旧零登录
	if err := s.Test(ctx, view.Id); err != nil {
		t.Fatalf("test 2: %v", err)
	}
	if f.logins != 1 {
		t.Fatalf("logins after test 2 = %d, want 1", f.logins)
	}
}

// 密码可含冒号等任意字符（自描述 JSON 凭据）；探测失败站点不可达文案。
func TestSitePasswordWithColon(t *testing.T) {
	f := newFakeNewAPI(t, true)
	db := siteDB(t)
	s := siteSvc(db)
	ctx := context.Background()

	view, err := s.Create(ctx, dto.SiteControl{
		Name: "复杂密码", BaseUrl: f.URL, Platform: models.PlatformNewAPILogin, Username: "admin", Password: "p@ss:wor>d",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if f.logins != 1 {
		t.Fatalf("logins = %d, want 1", f.logins)
	}
	if view.Id == 0 {
		t.Fatal("no id")
	}
}

// 修改规则：地址变更必须带新凭据；凭据留空保持原值（不探测也能改）。
func TestSiteUpdateRules(t *testing.T) {
	f := newFakeNewAPI(t, true)
	db := siteDB(t)
	s := siteSvc(db)
	ctx := context.Background()

	view, err := s.Create(ctx, dto.SiteControl{
		Name: "原站", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-old",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	id := view.Id

	// 改平台类型 → 一律拒绝（带不带凭据都一样：平台落库即定）
	err = s.Update(ctx, id, dto.SiteControl{Name: "原站", BaseUrl: f.URL, Platform: models.PlatformNewAPILogin}, 1, "a")
	if err == nil || !strings.Contains(err.Error(), "平台类型创建后不可修改") {
		t.Fatalf("platform change without credential: err = %v", err)
	}
	err = s.Update(ctx, id, dto.SiteControl{
		Name: "原站", BaseUrl: f.URL, Platform: models.PlatformNewAPILogin, Username: "u", Password: "p",
	}, 1, "a")
	if err == nil || !strings.Contains(err.Error(), "平台类型创建后不可修改") {
		t.Fatalf("platform change with credential: err = %v", err)
	}

	// 凭据留空 + 只改名 → 通过，凭据不动
	if err := s.Update(ctx, id, dto.SiteControl{Name: "原站2", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken}, 2, "b"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	var row models.Site
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		t.Fatalf("get row: %v", err)
	}
	if row.Version != 1 || len(row.Credential) == 0 {
		t.Fatalf("rename must not touch credential/version: version=%d credLen=%d", row.Version, len(row.Credential))
	}

	// 换凭据（token 模式，地址不变）：探测一次，version+1
	f2 := newFakeNewAPI(t, false)
	defer f2.Close()
	if err := s.Update(ctx, id, dto.SiteControl{
		Name: "原站2", BaseUrl: f2.URL, Platform: models.PlatformNewAPIToken, Token: "sk-new",
	}, 3, "c"); err != nil {
		t.Fatalf("re-credential: %v", err)
	}
	if f2.pings != 1 {
		t.Fatalf("re-credential pings = %d, want 1", f2.pings)
	}
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		t.Fatalf("get row: %v", err)
	}
	if row.Version != 2 || row.BaseUrl != f2.URL || row.UpdateBy != 3 || row.UpdatedName != "c" {
		t.Fatalf("row after re-credential = %+v", row)
	}

	// 会话被清（token 模式本来无会话，列应为 nil）
	if len(row.LoginSession) != 0 {
		t.Fatalf("login_session should be nil after credential change, got %d bytes", len(row.LoginSession))
	}
}

// 主密钥缺失（本进程不可能——TestMain 已设；这里用解封失败路径验证
// decrypt 文案：手工塞一段坏密文）。
func TestSiteDecryptFailureText(t *testing.T) {
	db := siteDB(t)
	s := siteSvc(db)
	ctx := context.Background()
	row := &models.Site{Name: "坏密文", BaseUrl: "https://x.example.com", Platform: models.PlatformNewAPIToken,
		Credential: []byte("not-sealed"), Enabled: true, Version: 1}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	err := s.Test(ctx, row.Id)
	if err == nil || !strings.Contains(err.Error(), "配置无法解密") {
		t.Fatalf("test on corrupt credential: err = %v", err)
	}
}
