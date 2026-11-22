package dial

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// sub2api 的渠道面（accounts）端到端，形状取自 sub2api-main backend 的
// 真实 handler：分页包装、201 创建回对象本体、状态为字符串、启停走
// PUT accounts/:id 的 status 字段（binding: oneof active inactive error）。
func TestSub2APIChannels(t *testing.T) {
	var createdBody atomic.Value
	var putBody atomic.Value
	account := `{"id":9,"name":"s-acc","status":"active","platform":"claude","type":"apikey",
		"priority":5,"notes":"","error_message":"","created_at":"2026-11-20T10:00:00Z","updated_at":"2026-11-20T10:00:00Z"}`
	mux := http.NewServeMux()
	sess := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Authorization") != "Bearer tok-1" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"code":401,"message":"unauthorized"}`))
			return false
		}
		return true
	}
	mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":0,"message":"success","data":{"access_token":"tok-1","token_type":"Bearer"}}`))
	})
	mux.HandleFunc("GET /api/v1/admin/groups", func(w http.ResponseWriter, r *http.Request) {
		if !sess(w, r) {
			return
		}
		w.Write([]byte(`{"code":0,"message":"success","data":{"items":[{"id":7,"name":"default","status":"active"}],"total":1}}`))
	})
	mux.HandleFunc("GET /api/v1/admin/accounts", func(w http.ResponseWriter, r *http.Request) {
		if !sess(w, r) {
			return
		}
		w.Write([]byte(`{"code":0,"message":"success","data":{"items":[` + account + `],"total":1,"page":1,"page_size":50}}`))
	})
	mux.HandleFunc("GET /api/v1/admin/accounts/9", func(w http.ResponseWriter, r *http.Request) {
		if !sess(w, r) {
			return
		}
		w.Write([]byte(`{"code":0,"message":"success","data":` + account + `}`))
	})
	mux.HandleFunc("POST /api/v1/admin/accounts", func(w http.ResponseWriter, r *http.Request) {
		if !sess(w, r) {
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		createdBody.Store(body)
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"code":0,"message":"success","data":` + account + `}`))
	})
	mux.HandleFunc("PUT /api/v1/admin/accounts/9", func(w http.ResponseWriter, r *http.Request) {
		if !sess(w, r) {
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if len(body) > 0 {
			putBody.Store(body)
		}
		w.Write([]byte(`{"code":0,"message":"success"}`))
	})
	mux.HandleFunc("DELETE /api/v1/admin/accounts/9", func(w http.ResponseWriter, r *http.Request) {
		if !sess(w, r) {
			return
		}
		w.Write([]byte(`{"code":0,"message":"success"}`))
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

	// create：201 + 对象本体 → idPath 提取 id=9；body 按模板绑定
	ids, err := drv.Create(ctx, CreateInput{Mode: ModeSingle, Channel: Channel{
		Name: "s-acc", Group: "default", Status: StatusEnabled,
		BaseURL: strPtr("https://claude.example"),
		MultiKey: KeyMaterial{Mode: ModeSingle, Keys: []string{"sk-claude-key"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != 9 {
		t.Fatalf("ids（idPath 提取）: %v", ids)
	}
	body, _ := createdBody.Load().(map[string]any)
	if body["name"] != "s-acc" || body["platform"] != "anthropic" || body["type"] != "apikey" {
		t.Fatalf("create body: %v", body)
	}
	creds, _ := body["credentials"].(map[string]any)
	if creds == nil || creds["api_key"] != "sk-claude-key" || creds["base_url"] != "https://claude.example" {
		t.Fatalf("credentials: %v", creds)
	}
	// 组名解析成组 id（模板组名 default → mock 组表里的 id 7）
	gids, _ := body["group_ids"].([]any)
	if len(gids) != 1 || gids[0] != float64(7) && gids[0] != int64(7) {
		t.Fatalf("group_ids: %v", body["group_ids"])
	}
	if _, has := body["status"]; has {
		t.Fatal("create body 不应携带 status（sub2api 账号创建无该字段）")
	}

	// list：分页 items 解码
	rows, total, err := drv.ListChannels(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(rows) != 1 || rows[0].ID != 9 || rows[0].Name != "s-acc" ||
		rows[0].Status != StatusEnabled {
		t.Fatalf("list: total=%d rows=%+v", total, rows)
	}

	// get：声明了 :id 端点
	got, err := drv.GetChannel(ctx, 9)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != 9 || got.Name != "s-acc" {
		t.Fatalf("get: %+v", got)
	}

	// update：只改名
	if err = drv.Update(ctx, 9, "s-acc-2", nil, ""); err != nil {
		t.Fatal(err)
	}

	// delete
	if err = drv.DeleteChannel(ctx, 9); err != nil {
		t.Fatal(err)
	}

	// setStatus：PUT accounts/:id 携带 {"status":"inactive"}（sub2api 的
	// Update binding 接受 active/inactive/error，禁用必发 inactive）
	changed, err := drv.SetStatus(ctx, 9, StatusDisabled)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatalf("setStatus changed: %v", changed)
	}
	sb, _ := putBody.Load().(map[string]any)
	if sb["status"] != "inactive" {
		t.Fatalf("setStatus body: %v", sb)
	}
}

// 组解析失败必须拒绝创建（fail fast）：悄悄发一个没有分组的账号，上游
// 永远路由不到它——那是无声地废掉渠道。
func TestSub2APICreateUnknownGroupFails(t *testing.T) {
	var created int
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":0,"message":"success","data":{"access_token":"tok-1","token_type":"Bearer"}}`))
	})
	mux.HandleFunc("GET /api/v1/admin/groups", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":0,"message":"success","data":{"items":[{"id":7,"name":"default","status":"active"}],"total":1}}`))
	})
	mux.HandleFunc("POST /api/v1/admin/accounts", func(w http.ResponseWriter, r *http.Request) {
		created++
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"code":0,"message":"success","data":{"id":9}}`))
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
	_, err = drv.Create(context.Background(), CreateInput{Mode: ModeSingle, Channel: Channel{
		Name: "s-acc", Group: "no-such-group", Status: StatusEnabled,
		BaseURL: strPtr("https://claude.example"),
		MultiKey: KeyMaterial{Mode: ModeSingle, Keys: []string{"sk-1"}},
	}})
	if err == nil {
		t.Fatal("未知组必须报错，而不是静默创建无分组账号")
	}
	if created != 0 {
		t.Fatalf("报错前不得触达上游，实际调用 %d 次", created)
	}
}
