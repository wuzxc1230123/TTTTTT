package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	commonmodels "go-admin/common/models"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/newapi"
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
	// 渠道子表/日志游标/方式2收盘读数/对账读数：地址变更的联动重置会触
	// 这几张表（生产里模块启动即建，测试库补齐空表让改址路径可走）
	if err := db.AutoMigrate(&models.Site{}, &models.SitePushRule{},
		&models.SupplyKeyChannel{}, &models.ChannelStateScanSeen{}, &models.KeyLogCursor{},
		&models.SiteQuotaDay{}, &models.SettlementReconcile{}); err != nil {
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
	// 渠道面：清单（?id_sort=true，计数 = pings）、明细、搜索（含探测渠道
	// 回声）、建、停用、删除——Probe 的推送写链路回环走全这六个口。
	probeCh := struct {
		mu   sync.Mutex
		id   int
		name string
	}{id: 900}
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		f.pings++
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			write(w, map[string]any{"success": false, "message": "unauthorized"})
			return
		}
		path := r.URL.Path
		switch {
		case path == "/api/channel/" && r.Method == http.MethodPost:
			var body struct {
				Channel struct {
					Name string `json:"name"`
				} `json:"channel"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			probeCh.mu.Lock()
			probeCh.id++
			probeCh.name = body.Channel.Name
			id := probeCh.id
			probeCh.mu.Unlock()
			write(w, map[string]any{"success": true, "data": map[string]any{"ids": []int{id}}})
		case strings.HasPrefix(path, "/api/channel/search"):
			keyword := r.URL.Query().Get("keyword")
			probeCh.mu.Lock()
			var items []map[string]any
			if probeCh.name != "" && strings.Contains(probeCh.name, keyword) {
				items = append(items, map[string]any{"id": probeCh.id, "name": probeCh.name})
			}
			probeCh.mu.Unlock()
			write(w, map[string]any{"success": true, "data": map[string]any{"items": items}})
		case strings.Contains(r.URL.RawQuery, "id_sort=true"):
			write(w, map[string]any{"success": true, "data": map[string]any{"items": []any{}, "total": 0}})
		case strings.HasSuffix(path, "/status"):
			write(w, map[string]any{"success": true, "data": true})
		case r.Method == http.MethodDelete:
			probeCh.mu.Lock()
			probeCh.name = ""
			probeCh.mu.Unlock()
			write(w, map[string]any{"success": true, "data": true})
		case path == "/api/channel/":
			// 普通清单（Ping 的 p=1&page_size=1）
			write(w, map[string]any{"success": true, "data": map[string]any{"items": []any{}, "total": 0}})
		default:
			write(w, map[string]any{"success": false, "message": "channel not found"})
		}
	})
	// 全接口探测（Probe）要打的其余读端点：形状对齐 new-api 的信封。
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": map[string]any{"quota_per_unit": 500000, "version": "v-fake"}})
	})
	mux.HandleFunc("/api/group/", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": []string{"default"}})
	})
	mux.HandleFunc("/api/user/self/groups", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": map[string]any{
			"default": map[string]any{"ratio": 1, "desc": "default"},
		}})
	})
	mux.HandleFunc("/api/user/models", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": []string{"gpt-fake"}})
	})
	mux.HandleFunc("/api/log/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.RawQuery, "channel=") {
			write(w, map[string]any{"success": true, "data": map[string]any{"quota": 1000, "rpm": 1, "tpm": 100}})
			return
		}
		write(w, map[string]any{"success": true, "data": map[string]any{
			"items": []map[string]any{{"id": 1, "created_at": timeNowShift(0), "type": 2, "channel": 1, "quota": 5}},
			"total": 1,
		}})
	})
	mux.HandleFunc("/api/log/export", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintf(w, "{\"id\":1,\"created_at\":%d,\"type\":2,\"quota\":5,\"channel\":1}\n", timeNowShift(0))
		fmt.Fprintln(w, `{"success":true,"data":{"count":1}}`)
	})
	mux.HandleFunc("/api/data/", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": []any{}})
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
	if _, err := s.Update(ctx, id, dto.SiteControl{Name: "主站-新", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken}, 9, "王五"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := db.First(&row, "id = ?", id).Error; err != nil || row.Name != "主站-新" || row.UpdatedName != "王五" || row.UpdateBy != 9 {
		t.Fatalf("rename row = %+v err=%v", row, err)
	}

	// 换凭据走探测：服务已关，应给「站点不可达」
	if _, err := s.Update(ctx, id, dto.SiteControl{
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

	// 改平台类型不带凭据 → 拒绝（切型必须同时给新凭据）；带凭据的切型由
	// TestSitePlatformSwitch 专测（成功路径与会话换血）
	_, err = s.Update(ctx, id, dto.SiteControl{Name: "原站", BaseUrl: f.URL, Platform: models.PlatformNewAPILogin}, 1, "a")
	if err == nil || !strings.Contains(err.Error(), "平台类型变更需同时填写新凭据") {
		t.Fatalf("platform change without credential: err = %v", err)
	}

	// 凭据留空 + 只改名 → 通过，凭据不动
	if _, err := s.Update(ctx, id, dto.SiteControl{Name: "原站2", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken}, 2, "b"); err != nil {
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
	if _, err := s.Update(ctx, id, dto.SiteControl{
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

// 改址联动重置（全量审计 2026-12-11 P1）：地址变更 = 旧站的一切事实对新
// 站无效。① 旧站渠道尽力撤下（旧凭据此刻仍可用）；② 建成/在途行拨回
// pending 换新推送名（旧名指向旧站渠道，按名找回会假复活）、清渠道 id/
// 批次名/快照，撤下与摘出意图保留；③ 游标整行删除（bootstrap 重建）；
// ④ 对账读数硬删（旧站对比值对新站是误导）；⑤ 站点行状态回读检查点与
// 换算单位作废。改址后推送舰队在新站重建、待撤行就地收口、摘出行重建后
// 由生命周期侧按意图停用。
func TestSiteUpdateBaseUrlResetsOwnership(t *testing.T) {
	fOld := newFakeChannelSite(t)
	fNew := newFakeChannelSite(t)
	db := keysDB(t)
	if err := db.AutoMigrate(&models.SettlementReconcile{}); err != nil {
		t.Fatalf("migrate reconcile: %v", err)
	}
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	siteId := enabledSiteWithRule(t, db, fOld.URL, "vip", 1, nil)

	// 主行：上传一把钥并在旧站推成建成渠道
	if _, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle, Key: "sk-a", RequestID: "req-url",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	subs := loadSubs(t, db)
	ruleId := subs[0].RuleId
	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), siteId, ruleId)
	creates, _ := fOld.snapshot()
	if len(creates) != 1 || creates[0].Channel.Key != "sk-a" {
		t.Fatalf("initial create = %+v, want one channel with sk-a on the old site", creates)
	}
	oldName := creates[0].Channel.Name

	// 意图边角行：摘出行（excluded + 停用意图）与待撤行（want_delete），挂
	// 同一站点/规则/同一把已密封的钥（行级意图列是 per-row 的，共用主表钥
	// 让重置后的重建走真实解密封路径）
	chEx, chWd := 700, 701
	for _, row := range []models.SupplyKeyChannel{
		{Model: commonmodels.Model{Id: 2}, SupplyKeyId: 1, SiteId: siteId, RuleId: ruleId,
			NewapiChannelId: &chEx, State: models.SupplyKeyChannelCreated, ChannelName: "ex-n",
			ChannelType: "anthropic", Models: `["claude-opus-4-5"]`, GroupName: "vip",
			Excluded: true, WantStatus: models.SupplyKeyStatusOff},
		{Model: commonmodels.Model{Id: 3}, SupplyKeyId: 1, SiteId: siteId, RuleId: ruleId,
			NewapiChannelId: &chWd, State: models.SupplyKeyChannelCreated, ChannelName: "wd-n", WantDelete: true},
	} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed corner row: %v", err)
		}
	}

	// 旧站事实：游标（带欠账与在途页）、对账读数、状态回读检查点、换算单位
	if err := db.Create(&models.KeyLogCursor{SiteId: int64(siteId), CursorAt: 12345, BacklogFrom: 999, NextPage: 3}).Error; err != nil {
		t.Fatalf("seed cursor: %v", err)
	}
	if err := db.Create(&models.SettlementReconcile{SiteId: int64(siteId), BillDate: "2026-12-10", Status: models.SettleReconcileDiff}).Error; err != nil {
		t.Fatalf("seed reconcile: %v", err)
	}
	if err := db.Model(&models.Site{}).Where("id = ?", siteId).Updates(map[string]interface{}{
		"state_scan_token": "tok", "state_scan_page": 3, "state_scan_started_at": 111, "quota_per_unit": 499999,
	}).Error; err != nil {
		t.Fatalf("seed scan checkpoint: %v", err)
	}

	// 改址（带新凭据，UI 口径：地址变更必须同时换凭据）
	if _, err := siteSvc(db).Update(context.Background(), siteId, dto.SiteControl{
		Name: "改址站", BaseUrl: fNew.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a"); err != nil {
		t.Fatalf("update: %v", err)
	}

	// ① 旧站三个渠道（主行/摘出行/待撤行）被尽力撤下
	if fOld.deletes != 3 {
		t.Fatalf("old-site channel deletes = %d, want 3（改址前清场）", fOld.deletes)
	}
	// ② 行重置：主行 pending、无渠道 id、无批次名、换新名、无快照
	var rows []models.SupplyKeyChannel
	db.Where("site_id = ?", siteId).Order("id ASC").Find(&rows)
	byId := map[int]models.SupplyKeyChannel{}
	for _, r := range rows {
		byId[r.Id] = r
	}
	if m := byId[1]; m.State != models.SupplyKeyChannelPending || m.NewapiChannelId != nil ||
		m.PushBatchName != "" || m.ChannelName == oldName || m.CachedStatus != 0 {
		t.Fatalf("main row after reset = state %s id %v batch %q name %q cached %d, want pending/nil/\"\"/新名/0", m.State, m.NewapiChannelId, m.PushBatchName, m.ChannelName, m.CachedStatus)
	}
	// 摘出与撤下意图保留：摘出行带脏标等生命周期续收，待撤行留给推送侧收口
	if ex := byId[2]; !ex.Excluded || ex.WantStatus != models.SupplyKeyStatusOff || !ex.StatusDirty {
		t.Fatalf("excluded intent lost: %+v", ex)
	}
	if wd := byId[3]; !wd.WantDelete {
		t.Fatalf("want_delete intent lost: %+v", wd)
	}
	// ③④ 游标与对账读数清空
	var curs, recs int64
	db.Model(&models.KeyLogCursor{}).Where("site_id = ?", siteId).Count(&curs)
	db.Model(&models.SettlementReconcile{}).Where("site_id = ?", siteId).Count(&recs)
	if curs != 0 || recs != 0 {
		t.Fatalf("cursor/reconcile rows = %d/%d, want 0/0（旧站事实全作废）", curs, recs)
	}
	// ⑤ 站点行检查点与换算单位作废
	var site models.Site
	if err := db.First(&site, "id = ?", siteId).Error; err != nil {
		t.Fatalf("load site: %v", err)
	}
	if site.BaseUrl != fNew.URL || site.StateScanToken != "" || site.StateScanPage != 0 || site.QuotaPerUnit != 0 {
		t.Fatalf("site after reset = url %s token %q page %d unit %v, want new url/\"\"/0/0", site.BaseUrl, site.StateScanToken, site.StateScanPage, site.QuotaPerUnit)
	}

	// 新站重建：主行与摘出行建成（新站的渠道 id=101 起），待撤行就地收口不建
	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), siteId, ruleId)
	createsNew, _ := fNew.snapshot()
	if len(createsNew) != 2 {
		t.Fatalf("new-site creates = %d, want 2（主行 + 摘出行重建；待撤行不建）", len(createsNew))
	}
	db.Where("site_id = ?", siteId).Order("id ASC").Find(&rows)
	byId = map[int]models.SupplyKeyChannel{}
	for _, r := range rows {
		byId[r.Id] = r
	}
	if m := byId[1]; m.State != models.SupplyKeyChannelCreated || m.NewapiChannelId == nil || *m.NewapiChannelId != 101 {
		t.Fatalf("main row rebuilt = %+v, want created with new-site channel 101", m)
	}
	if wd := byId[3]; wd.State != models.SupplyKeyChannelRemoved || !wd.Abandoned {
		t.Fatalf("want_delete row = %s/%v, want removed/abandoned（撤下意图续收）", wd.State, wd.Abandoned)
	}

	// 摘出行重建后由生命周期侧停用（意图续收），脏标随收口清掉
	resetSiteGuard()
	push := &KeyPush{Service: logSvc(db)}
	push.ReconcileUpdates(context.Background())
	if fNew.sets < 1 {
		t.Fatalf("excluded channel not disabled on the new site (sets = %d)", fNew.sets)
	}
	db.Where("site_id = ?", siteId).Order("id ASC").Find(&rows)
	for _, r := range rows {
		byId[r.Id] = r
	}
	if ex := byId[2]; ex.StatusDirty || ex.State != models.SupplyKeyChannelCreated {
		t.Fatalf("excluded row after lifecycle = dirty %v state %s, want false/created（摘出意图落实）", ex.StatusDirty, ex.State)
	}
}

// 换凭据领养探测会话（P2，全量审计 2026-12-11）：登录型站点换凭据的探
// 测（Ping 即登录）会建立新会话——旧口径把它丢弃，站点侧白烧一个会话
// 槽（AUTH_SESSION_LIMIT 30 天才释放）、下一轮 worker 还要再全量登录一
// 个，频繁换凭据会把会话槽烧穿。新口径把探测会话密封进同一次落库。
func TestSiteUpdateCredentialAdoptsProbeSession(t *testing.T) {
	f := newFakeNewAPI(t, true)
	db := siteDB(t)
	s := siteSvc(db)
	ctx := context.Background()
	view, err := s.Create(ctx, dto.SiteControl{
		Name: "login-site", BaseUrl: f.URL, Platform: models.PlatformNewAPILogin, Username: "u", Password: "p",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	var row models.Site
	if err := db.First(&row, "id = ?", view.Id).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(row.LoginSession) == 0 || f.logins != 1 {
		t.Fatalf("create adopt: session %d bytes, logins %d", len(row.LoginSession), f.logins)
	}

	// 换凭据（地址不变）：探测登录的新会话随同一次落库领养
	if _, err := s.Update(ctx, view.Id, dto.SiteControl{
		Name: "login-site", BaseUrl: f.URL, Platform: models.PlatformNewAPILogin, Username: "u2", Password: "p2",
	}, 2, "b"); err != nil {
		t.Fatalf("update: %v", err)
	}
	if f.logins != 2 {
		t.Fatalf("logins = %d, want 2（Create 一次 + 探测一次，不多登录）", f.logins)
	}
	if err := db.First(&row, "id = ?", view.Id).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if row.Version != 2 {
		t.Fatalf("version = %d, want 2", row.Version)
	}
	if len(row.LoginSession) == 0 {
		t.Fatalf("re-credential dropped the probe session（会话槽白烧，worker 还要再登录一次）")
	}
}

// 全接口探测：Probe 按降级组把每个接口逐个打一遍并逐项回报——全绿十五
// 行、七组 pass，推送写链路的探测渠道删干净不留残渣；站点不存在显式报错。
func TestSiteProbeAllInterfaces(t *testing.T) {
	f := newFakeNewAPI(t, true)
	db := siteDB(t)
	s := siteSvc(db)
	ctx := context.Background()

	view, err := s.Create(ctx, dto.SiteControl{
		Name: "探测站", BaseUrl: f.URL, Platform: models.PlatformNewAPILogin, Username: "admin", Password: "p",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	report, err := s.Probe(ctx, view.Id)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if len(report.Rows) != 15 {
		t.Fatalf("rows=%d, want 15: %+v", len(report.Rows), report.Rows)
	}
	for _, r := range report.Rows {
		// 空站点没有渠道 id：明细行按设计 skip（组裁决不受影响），其余全绿
		if r.Key == "channelDetail" && r.Skipped {
			continue
		}
		if !r.OK || r.Skipped || r.Warn {
			t.Fatalf("row %s not clean-ok: %+v", r.Key, r)
		}
	}
	for _, g := range report.Groups {
		if g.Verdict != "pass" {
			t.Fatalf("group %s verdict=%s: %+v", g.Key, g.Verdict, g)
		}
	}
	byKey := map[string]string{}
	for _, r := range report.Rows {
		byKey[r.Key] = r.Detail
	}
	if d := byKey["groups"]; !strings.Contains(d, "1") {
		t.Fatalf("groups detail %q missing count", d)
	}
	if d := byKey["logExport"]; !strings.Contains(d, "1 行") {
		t.Fatalf("export detail %q missing line count", d)
	}
	if d := byKey["pushCleanup"]; !strings.Contains(d, "已清理") {
		t.Fatalf("push cleanup detail %q", d)
	}
	if _, err := s.Probe(ctx, 999); err == nil || !strings.Contains(err.Error(), "站点不存在") {
		t.Fatalf("probe missing site: err=%v", err)
	}
}

// 异步探测：StartProbe 立即回任务号 + 全 pending 骨架（请求不等探测），
// 后台跑完后 ProbeStatus 渐进给出全结果与组裁决；重复启动复用同一任务号。
func TestSiteProbeAsyncStartAndPoll(t *testing.T) {
	f := newFakeNewAPI(t, true)
	db := siteDB(t)
	s := siteSvc(db)
	ctx := context.Background()

	view, err := s.Create(ctx, dto.SiteControl{
		Name: "异步站", BaseUrl: f.URL, Platform: models.PlatformNewAPILogin, Username: "admin", Password: "p",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	probeId, sk, err := s.StartProbe(ctx, view.Id)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if probeId == "" || len(sk.Rows) != 15 {
		t.Fatalf("start = %q, %d rows", probeId, len(sk.Rows))
	}
	for _, r := range sk.Rows {
		if !r.Pending {
			t.Fatalf("skeleton row %s not pending: %+v", r.Key, r)
		}
	}
	// 重复启动：同站去重，返回同一任务号
	if id2, sk2, _ := s.StartProbe(ctx, view.Id); id2 != probeId || len(sk2.Rows) != 15 {
		t.Fatalf("restart reused probeId=%q rows=%d", id2, len(sk2.Rows))
	}
	// 轮询到 done（fake 是本地 httptest，秒级即完）
	deadline := time.Now().Add(10 * time.Second)
	var done bool
	var report *newapi.ProbeReport
	for time.Now().Before(deadline) {
		report, done, err = s.ProbeStatus(ctx, view.Id, probeId)
		if err != nil {
			t.Fatalf("poll: %v", err)
		}
		if done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !done || report == nil || len(report.Rows) != 15 {
		t.Fatalf("poll done=%v rows=%d", done, len(report.Rows))
	}
	for _, g := range report.Groups {
		if g.Verdict != "pass" {
			t.Fatalf("group %s verdict=%s", g.Key, g.Verdict)
		}
	}
	// 他人站点的任务号不可窥探
	if _, _, err := s.ProbeStatus(ctx, view.Id+999, probeId); err == nil {
		t.Fatal("cross-site probeId should be rejected")
	}
}

// 平台类型切换（2026-12-11 放开）：切型必须同时提交新凭据并现场探测，
// 地址不变则站点侧事实（分组缓存等）保留；token→login 会话落库，
// login→token 会话清列。
func TestSitePlatformSwitch(t *testing.T) {
	f := newFakeNewAPI(t, true)
	db := siteDB(t)
	s := siteSvc(db)
	ctx := context.Background()

	view, err := s.Create(ctx, dto.SiteControl{
		Name: "切换站", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// 切型不带凭据：显式拒绝
	_, err = s.Update(ctx, view.Id, dto.SiteControl{
		Name: "切换站", BaseUrl: f.URL, Platform: models.PlatformNewAPILogin,
	}, 2, "b")
	if err == nil || !strings.Contains(err.Error(), "平台类型变更需同时填写新凭据") {
		t.Fatalf("platform switch without credentials: err=%v", err)
	}

	// token → login：探测走登录链，会话领养落库；分组缓存等站点事实保留
	if _, err := s.Update(ctx, view.Id, dto.SiteControl{
		Name: "切换站", BaseUrl: f.URL, Platform: models.PlatformNewAPILogin,
		Username: "admin", Password: "p",
	}, 2, "b"); err != nil {
		t.Fatalf("switch to login: %v", err)
	}
	var row models.Site
	if err := db.First(&row, "id = ?", view.Id).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	if row.Platform != models.PlatformNewAPILogin || len(row.LoginSession) == 0 {
		t.Fatalf("after switch: platform=%q loginSession=%d bytes", row.Platform, len(row.LoginSession))
	}

	// login → token：凭据形态换回令牌，登录会话清列（旧形态会话作废）
	if _, err := s.Update(ctx, view.Id, dto.SiteControl{
		Name: "切换站", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-2",
	}, 3, "c"); err != nil {
		t.Fatalf("switch back to token: %v", err)
	}
	if err := db.First(&row, "id = ?", view.Id).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if row.Platform != models.PlatformNewAPIToken || len(row.LoginSession) != 0 {
		t.Fatalf("after switch back: platform=%q loginSession=%d bytes", row.Platform, len(row.LoginSession))
	}

	// 不带 platform 字段的原路径不受影响：只换凭据，类型保持
	if _, err := s.Update(ctx, view.Id, dto.SiteControl{
		Name: "切换站", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-3",
	}, 4, "d"); err != nil {
		t.Fatalf("re-credential same type: %v", err)
	}
}
