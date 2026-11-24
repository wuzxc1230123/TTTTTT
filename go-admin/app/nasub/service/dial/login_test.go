package dial

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"time"
	"sync/atomic"
	"testing"
)

// sub2api 的登录流（真实形状，源自 sub2api-main backend/internal/handler）：
// POST /api/v1/auth/login {email,password} → {code:0,data:{access_token,…}}，
// 后续 Authorization: Bearer <access_token>；401 触发驱动重登一次。
func TestLoginFlowSub2API(t *testing.T) {
	var logins, meCalls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Email, Password string }
		json.NewDecoder(r.Body).Decode(&body)
		if body.Email != "ops@sub2api.dev" || body.Password != "pw" {
			w.Write([]byte(`{"code":1,"message":"bad credentials"}`))
			return
		}
		logins.Add(1)
		w.Write([]byte(`{"code":0,"message":"success","data":{"access_token":"tok-` + loginsStr(logins.Load()) + `","token_type":"Bearer"}}`))
	})
	mux.HandleFunc("GET /api/v1/admin/groups", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-1" && r.Header.Get("Authorization") != "Bearer tok-2" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"code":401,"message":"unauthorized"}`))
			return
		}
		// 第一次调用打一个 401，验证驱动自动重登并重试
		if meCalls.CompareAndSwap(0, 1) {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"code":401,"message":"token expired"}`))
			return
		}
		meCalls.Add(1)
		w.Write([]byte(`{"code":0,"message":"success","data":{"items":[{"id":1,"name":"default"},{"id":2,"name":"vip"}],"total":2,"page":1,"page_size":100}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	desc, err := SubAPIDescriptor()
	if err != nil {
		t.Fatal(err)
	}
	drv, err := NewDriver(srv.URL, `{"username":"ops@sub2api.dev","password":"pw"}`, desc, Options{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if err := drv.Ping(ctx); err != nil {
		t.Fatalf("ping（登录 + 探测 + 401 重登重试）: %v", err)
	}
	groups, err := drv.Groups(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 2 || groups[0].Name != "default" || groups[1].Name != "vip" {
		t.Fatalf("groups: %v", groups)
	}
	if _, err := drv.Unit(ctx); err != nil {
		t.Fatalf("sub2api 预设声明了静态单位（1 美元 = 1e6 配额）：Unit 不应失败：%v", err)
	}
	if logins.Load() < 2 {
		t.Fatalf("预期登录 ≥2 次（首次 + 401 重登），实际 %d", logins.Load())
	}
}

func loginsStr(n int32) string {
	return map[int32]string{1: "1", 2: "2", 3: "3"}[n]
}

// A token-in-body login dialect (Authorization Bearer style) works too.
func TestLoginFlowTokenBody(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":0,"data":{"access_token":"tok-1"}}`))
	})
	mux.HandleFunc("GET /api/v1/admin/groups", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"code":0,"data":{"items":[{"id":1,"name":"g"}],"total":1}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	desc, err := SubAPIDescriptor()
	if err != nil {
		t.Fatal(err)
	}
	desc.Auth.Login.Cookie = ""
	desc.Auth.Login.TokenPath = "$.data.access_token"
	drv, err := NewDriver(srv.URL, `{"username":"u","password":"p"}`, desc, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := drv.Ping(context.Background()); err != nil {
		t.Fatalf("token-body login: %v", err)
	}
}

// ExpiresPath(可选)驱动的主动续登:token 短寿命(2 秒)时,ensureLogin 应
// 在过期前主动重登(而不是等一次 401 被动重试)——签发窗口限速的站点会拒绝
// 401 驱动的重登,池会停摆到窗口结束。这条路径靠 preset 的 expiresPath 声明。
func TestLoginExpiresPathProactiveRelogin(t *testing.T) {
	var logins atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Email, Password string }
		json.NewDecoder(r.Body).Decode(&body)
		if body.Email != "ops@sub2api.dev" || body.Password != "pw" {
			w.Write([]byte(`{"code":1,"message":"bad credentials"}`))
			return
		}
		n := logins.Add(1)
		// expires_in: 2 秒 —— 短寿命令牌,触发 ensureLogin 的主动续登
		w.Write([]byte(`{"code":0,"data":{"access_token":"tok-` + loginsStr(n) + `","expires_in":2}}`))
	})
	groupsOK := func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":0,"data":{"items":[{"id":1,"name":"default"}],"total":1}}`))
	}
	mux.HandleFunc("GET /api/v1/admin/groups", groupsOK)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	desc, err := SubAPIDescriptor()
	if err != nil {
		t.Fatal(err)
	}
	drv, err := NewDriver(srv.URL, `{"username":"ops@sub2api.dev","password":"pw"}`, desc, Options{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := drv.Ping(ctx); err != nil {
		t.Fatalf("ping1: %v", err)
	}
	first := logins.Load()
	// 过期临近(2s < 60s skew):下一次 ensureLogin 应主动重登
	time.Sleep(2500 * time.Millisecond)
	if _, err := drv.Groups(ctx); err != nil {
		t.Fatalf("groups after expiry: %v", err)
	}
	if logins.Load() <= first {
		t.Fatalf("过期后应主动重登(ExpiresPath 缺失时 tokenExpires 不生效)")
	}
}

// 无 ExpiresPath 声明的方言保持旧行为:token 缓存直至 401 被动重试。
func TestLoginNoExpiresPathKeepsTokenUntil401(t *testing.T) {
	var logins atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Email, Password string }
		json.NewDecoder(r.Body).Decode(&body)
		n := logins.Add(1)
		w.Write([]byte(`{"code":0,"data":{"access_token":"tok-` + loginsStr(n) + `"}}`))
	})
	mux.HandleFunc("GET /api/v1/admin/groups", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":0,"data":{"items":[],"total":0}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	desc, err := SubAPIDescriptor()
	if err != nil {
		t.Fatal(err)
	}
	desc.Auth.Login.TokenPath = "$.data.access_token"
	desc.Auth.Login.ExpiresPath = "" // 不声明寿命
	drv, err := NewDriver(srv.URL, `{"username":"ops@sub2api.dev","password":"pw"}`, desc, Options{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := drv.Ping(ctx); err != nil {
		t.Fatalf("ping1: %v", err)
	}
}
