package newapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// probeChannelStore 是 fake 站点的渠道表：建/查/删可变状态，探测写链路
// 的回环（建→按名找回→停用→删除复核）全走它。
type probeChannelStore struct {
	mu     sync.Mutex
	nextID int
	byName map[string]int
	byID   map[int]probeChannelRow
}

type probeChannelRow struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Status int    `json:"status"`
}

func newProbeChannelStore() *probeChannelStore {
	seed := probeChannelRow{ID: 7, Name: "ch-a", Status: 1}
	return &probeChannelStore{nextID: 100,
		byName: map[string]int{"ch-a": 7}, byID: map[int]probeChannelRow{7: seed}}
}

func (s *probeChannelStore) create(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	row := probeChannelRow{ID: s.nextID, Name: name, Status: 1}
	s.byName[name] = row.ID
	s.byID[row.ID] = row
	return row.ID
}

func (s *probeChannelStore) search(keyword string) []probeChannelRow {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []probeChannelRow
	for _, row := range s.byID {
		if strings.Contains(row.Name, keyword) {
			out = append(out, row)
		}
	}
	return out
}

func (s *probeChannelStore) get(id int) (probeChannelRow, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.byID[id]
	return row, ok
}

func (s *probeChannelStore) setStatus(id, status int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.byID[id]
	if !ok {
		return false
	}
	row.Status = status
	s.byID[id] = row
	return true
}

func (s *probeChannelStore) del(id int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if row, ok := s.byID[id]; ok {
		delete(s.byID, id)
		delete(s.byName, row.Name)
	}
}

// probeFake 组一台覆盖全部探测接口的最小 New API。healthy=false 时需凭据
// 端点统一 401；oldExport 组一台没有 /api/log/export 的老部署（其余齐全）。
type probeFake struct {
	*httptest.Server
	channels *probeChannelStore
}

func newProbeFake(t *testing.T, healthy, oldExport, denyDelete bool) *probeFake {
	t.Helper()
	store := newProbeChannelStore()
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, body any) {
		w.Header().Set("Content-Type", "application/json")
		writeJSON(w, http.StatusOK, body)
	}
	// ok：需凭据端点的成功应答；unhealthy 时统一 401。
	ok := func(w http.ResponseWriter, data any) {
		if !healthy {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"success": false, "message": "unauthorized"})
			return
		}
		write(w, map[string]any{"success": true, "data": data})
	}
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": map[string]any{
			"quota_per_unit": 500000, "version": "v1.2.3",
		}})
	})
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) {
		loginOK(w, 1)
	})
	// 渠道面：清单（?id_sort=true）、明细（/{id}）、搜索、建、停用、删除。
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		if !healthy {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"success": false, "message": "unauthorized"})
			return
		}
		path := r.URL.Path
		switch {
		case strings.HasSuffix(path, "/status"):
			id, _ := strconv.Atoi(path[len("/api/channel/") : len(path)-len("/status")])
			var body struct {
				Status int `json:"status"`
			}
			_ = jsonDecode(r, &body)
			write(w, map[string]any{"success": true, "data": store.setStatus(id, body.Status)})
		case path == "/api/channel/":
			if r.Method == http.MethodPost {
				var body struct {
					Mode    string `json:"mode"`
					Channel struct {
						Name string `json:"name"`
					} `json:"channel"`
				}
				_ = jsonDecode(r, &body)
				write(w, map[string]any{"success": true,
					"data": map[string]any{"ids": []int{store.create(body.Channel.Name)}}})
				return
			}
			if strings.Contains(r.URL.RawQuery, "id_sort=true") {
				write(w, map[string]any{"success": true, "data": map[string]any{
					"items": []probeChannelRow{{ID: 7, Name: "ch-a", Status: 1}}, "total": 3}})
				return
			}
			write(w, map[string]any{"success": true, "data": map[string]any{"items": []any{}, "total": 0}})
		case strings.HasPrefix(path, "/api/channel/search"):
			keyword := r.URL.Query().Get("keyword")
			write(w, map[string]any{"success": true, "data": map[string]any{"items": store.search(keyword)}})
		default:
			// 明细 /api/channel/{id}
			id, _ := strconv.Atoi(strings.TrimPrefix(path, "/api/channel/"))
			if r.Method == http.MethodDelete {
				if denyDelete {
					write(w, map[string]any{"success": false,
						"message": "Suppliers cannot delete or manually disable channels. To withdraw or disable a channel, contact the platform administrator."})
					return
				}
				store.del(id)
				write(w, map[string]any{"success": true, "data": true})
				return
			}
			row, found := store.get(id)
			if !found {
				write(w, map[string]any{"success": false, "message": "channel not found"})
				return
			}
			write(w, map[string]any{"success": true, "data": row})
		}
	})
	mux.HandleFunc("/api/group/", func(w http.ResponseWriter, r *http.Request) {
		ok(w, []string{"default", "vip"})
	})
	mux.HandleFunc("/api/user/self/groups", func(w http.ResponseWriter, r *http.Request) {
		ok(w, map[string]any{
			"default": map[string]any{"ratio": 1, "desc": "default"},
			"vip":     map[string]any{"ratio": 2, "desc": "vip"},
		})
	})
	mux.HandleFunc("/api/user/models", func(w http.ResponseWriter, r *http.Request) {
		ok(w, []string{"gpt-5.2", "claude-opus-4"})
	})
	mux.HandleFunc("/api/log/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.RawQuery, "channel=") {
			// /api/log/stat（LogPage 的查询里没有 channel=）
			ok(w, map[string]any{"quota": 1000000, "rpm": 3, "tpm": 900})
			return
		}
		ok(w, map[string]any{"items": []map[string]any{
			{"id": 91, "created_at": time.Now().Unix(), "type": 2, "channel": 7, "quota": 500},
		}, "total": 12})
	})
	mux.HandleFunc("/api/log/export", func(w http.ResponseWriter, r *http.Request) {
		if oldExport {
			writeJSON(w, http.StatusNotFound, map[string]any{"success": false, "message": "not found"})
			return
		}
		if !healthy {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"success": false, "message": "unauthorized"})
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintln(w, `{"id":91,"created_at":`+fmt.Sprint(time.Now().Unix())+`,"type":2,"quota":500,"channel":7}`)
		fmt.Fprintln(w, `{"success":true,"data":{"count":1}}`)
	})
	mux.HandleFunc("/api/data/", func(w http.ResponseWriter, r *http.Request) {
		ok(w, []map[string]any{
			{"created_at": time.Now().Unix(), "model_name": "gpt-5.2", "count": 2, "quota": 800},
		})
	})
	f := &probeFake{Server: httptest.NewServer(mux), channels: store}
	t.Cleanup(f.Close)
	return f
}

// jsonDecode 是 fake 端点收请求体的最小助手。
func jsonDecode(r *http.Request, v any) error {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, v)
}

func probeRow(rep *ProbeReport, key string) ProbeResult {
	for _, r := range rep.Rows {
		if r.Key == key {
			return r
		}
	}
	return ProbeResult{}
}

func probeGroup(rep *ProbeReport, key string) ProbeGroup {
	for _, g := range rep.Groups {
		if g.Key == key {
			return g
		}
	}
	return ProbeGroup{}
}

// 全绿：登录站点十五行全过、七组 pass，detail 带计数事实与美元换算；
// 写链路回环后站点上不残留探测渠道。
func TestProbeAllHappyPathLoginMode(t *testing.T) {
	srv := newProbeFake(t, true, false, false)
	c := NewLoginClient(srv.URL, "u", "p")
	rep := c.ProbeAll(context.Background())

	if len(rep.Rows) != 15 {
		t.Fatalf("rows=%d, want 15: %+v", len(rep.Rows), rep.Rows)
	}
	for _, r := range rep.Rows {
		if !r.OK || r.Skipped || r.Warn {
			t.Fatalf("row %s not clean-ok: %+v", r.Key, r)
		}
	}
	for _, g := range rep.Groups {
		if g.Verdict != "pass" {
			t.Fatalf("group %s verdict=%s: %+v", g.Key, g.Verdict, g)
		}
	}
	if d := probeRow(rep, ProbeStatus).Detail; !strings.Contains(d, "v1.2.3") {
		t.Fatalf("status detail %q missing version", d)
	}
	if d := probeRow(rep, ProbeAuth).Detail; !strings.Contains(d, "登录会话") {
		t.Fatalf("auth detail %q", d)
	}
	if d := probeRow(rep, ProbeChannels).Detail; !strings.Contains(d, "3") {
		t.Fatalf("channels detail %q missing total", d)
	}
	if d := probeRow(rep, ProbeChannelDetail).Detail; !strings.Contains(d, "ch-a") {
		t.Fatalf("channel detail %q missing first row name", d)
	}
	if d := probeRow(rep, ProbeGroups).Detail; !strings.Contains(d, "2 个分组（账号可用）") {
		t.Fatalf("groups detail %q missing count", d)
	}
	if d := probeRow(rep, ProbeLogStat).Detail; !strings.Contains(d, "$2.0000") {
		t.Fatalf("logStat detail %q missing USD conversion (quota 1000000 / 500000)", d)
	}
	if d := probeRow(rep, ProbePushCleanup).Detail; !strings.Contains(d, "已清理") {
		t.Fatalf("push cleanup detail %q", d)
	}
	if left := srv.channels.search(probeChannelMark); len(left) != 0 {
		t.Fatalf("probe channels left behind: %+v", left)
	}
}

// token 站点：无登录端点也全绿（静态 Bearer 直过）。
func TestProbeAllTokenMode(t *testing.T) {
	srv := newProbeFake(t, true, false, false)
	c := NewTokenClient(srv.URL, "sk-token")
	rep := c.ProbeAll(context.Background())
	for _, r := range rep.Rows {
		if !r.OK {
			t.Fatalf("row %s not ok: %+v", r.Key, r)
		}
	}
	if d := probeRow(rep, ProbeAuth).Detail; !strings.Contains(d, "Bearer") {
		t.Fatalf("token auth detail %q", d)
	}
}

// 老部署：导出端点缺席 → 主挂备胎接（logs 行通过），日志读取组裁决
// degrade，其余组照常 pass。
func TestProbeAllExportFallbackDegradesOnly(t *testing.T) {
	srv := newProbeFake(t, true, true, false)
	c := NewTokenClient(srv.URL, "sk-token")
	rep := c.ProbeAll(context.Background())

	if r := probeRow(rep, ProbeLogExport); !r.OK || !r.Warn {
		t.Fatalf("export row should be ok+warn: %+v", r)
	}
	if r := probeRow(rep, ProbeLogs); !r.OK {
		t.Fatalf("fallback logs row should pass: %+v", r)
	}
	if g := probeGroup(rep, ProbeGroupLogRead); g.Verdict != "degrade" {
		t.Fatalf("logRead verdict=%s, want degrade", g.Verdict)
	}
	for _, g := range rep.Groups {
		if g.Key != ProbeGroupLogRead && g.Verdict != "pass" {
			t.Fatalf("group %s verdict=%s, want pass", g.Key, g.Verdict)
		}
	}
}

// 认证失败：后续组全部 skipped（带同一原因），只打一次登录（不烧站点登录
// 限流），全组裁决 skip。
func TestProbeAllAuthFailureSkipsTheRest(t *testing.T) {
	var logins int
	mux := http.NewServeMux()
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": map[string]any{"quota_per_unit": 1}})
	})
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) {
		logins++
		writeJSON(w, http.StatusOK, map[string]any{"success": false, "message": "wrong password"})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"success": false, "message": "unauthorized"})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewLoginClient(srv.URL, "u", "p")
	rep := c.ProbeAll(context.Background())

	if !probeRow(rep, ProbeStatus).OK {
		t.Fatalf("public status row should pass: %+v", probeRow(rep, ProbeStatus))
	}
	if probeRow(rep, ProbeAuth).OK {
		t.Fatalf("auth row should fail: %+v", probeRow(rep, ProbeAuth))
	}
	skipped := 0
	for _, r := range rep.Rows {
		if r.Skipped {
			skipped++
			if r.Detail == "" {
				t.Fatalf("skipped row %s missing reason", r.Key)
			}
			continue
		}
		if r.Key != ProbeStatus && r.Key != ProbeAuth && !r.OK {
			t.Fatalf("row %s should be skipped after auth failure: %+v", r.Key, r)
		}
	}
	if skipped != 13 {
		t.Fatalf("skipped=%d, want 13", skipped)
	}
	if logins != 1 {
		t.Fatalf("logins=%d, want exactly 1 (no rate-limit burn)", logins)
	}
	for _, g := range rep.Groups {
		want := "skip"
		if g.Key == ProbeGroupStatus {
			want = "pass"
		} else if g.Key == ProbeGroupAuth {
			want = "fail"
		}
		if g.Verdict != want {
			t.Fatalf("group %s verdict=%s, want %s", g.Key, g.Verdict, want)
		}
	}
}

// 全组不可用才报错：把渠道面全部 404（清单/明细/搜索/建删全挂）
// → stateRead 与 pushWrite 两组 fail，其余组不受牵连。
func TestProbeAllGroupAllDownFails(t *testing.T) {
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, body any) {
		w.Header().Set("Content-Type", "application/json")
		writeJSON(w, http.StatusOK, body)
	}
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": map[string]any{"quota_per_unit": 500000, "version": "v1"}})
	})
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) { loginOK(w, 1) })
	mux.HandleFunc("/api/group/", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": []string{"default"}})
	})
	mux.HandleFunc("/api/user/models", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": []string{"m"}})
	})
	mux.HandleFunc("/api/log/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.RawQuery, "channel=") {
			write(w, map[string]any{"success": true, "data": map[string]any{"quota": 0, "rpm": 0, "tpm": 0}})
			return
		}
		write(w, map[string]any{"success": true, "data": map[string]any{"items": []any{}, "total": 0}})
	})
	mux.HandleFunc("/api/data/", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": []any{}})
	})
	mux.HandleFunc("/api/user/self/groups", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": map[string]any{"default": map[string]any{"ratio": 1}}})
	})
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]any{"success": false, "message": "no such table"})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewTokenClient(srv.URL, "sk-token")
	rep := c.ProbeAll(context.Background())
	if g := probeGroup(rep, ProbeGroupStateRead); g.Verdict != "fail" {
		t.Fatalf("stateRead verdict=%s, want fail: %+v", g.Verdict, g)
	}
	// 站点自己的业务拒绝理由（打码后）并进行详情
	if d := probeRow(rep, ProbeChannels).Detail; !strings.Contains(d, "站点答复：no such table") {
		t.Fatalf("channels detail %q missing masked site reply", d)
	}
	if g := probeGroup(rep, ProbeGroupPushWrite); g.Verdict != "fail" {
		t.Fatalf("pushWrite verdict=%s, want fail: %+v", g.Verdict, g)
	}
	if g := probeGroup(rep, ProbeGroupCatalog); g.Verdict != "pass" {
		t.Fatalf("catalog verdict=%s, want pass（组间不牵连）", g.Verdict)
	}
	if g := probeGroup(rep, ProbeGroupBoard); g.Verdict != "pass" {
		t.Fatalf("board verdict=%s, want pass（组间不牵连）", g.Verdict)
	}
}

// 受限站点（供应商无删/停渠道权限）：推送链路只测项目在用的能力——
// 建渠道 ✓、按名找回 ✓；清理收尾删不掉 → warn + 手动清理指引（渠道残留
// 如实呈现）；组裁决 degrade。
func TestProbeAllDeleteDeniedLeavesCleanupHint(t *testing.T) {
	srv := newProbeFake(t, true, false, true)
	c := NewTokenClient(srv.URL, "sk-token")
	rep := c.ProbeAll(context.Background())

	create := probeRow(rep, ProbePushCreate)
	if !create.OK {
		t.Fatalf("create should pass on deny site（建渠道可用）: %+v", create)
	}
	find := probeRow(rep, ProbePushFind)
	if !find.OK {
		t.Fatalf("find should pass on deny site: %+v", find)
	}
	cu := probeRow(rep, ProbePushCleanup)
	if !cu.OK || !cu.Warn {
		t.Fatalf("cleanup row should be ok+warn（残留不算接口故障）: %+v", cu)
	}
	if !strings.Contains(cu.Detail, "残留") || !strings.Contains(cu.Detail, "Suppliers cannot delete") {
		t.Fatalf("cleanup detail %q missing hint + site reply", cu.Detail)
	}
	if g := probeGroup(rep, ProbeGroupPushWrite); g.Verdict != "degrade" {
		t.Fatalf("pushWrite verdict=%s, want degrade（建+找回可用，清理受限）", g.Verdict)
	}
	// 探测渠道确实建了（受限站点的现实：残留待 UI 清理）
	if left := srv.channels.search(probeChannelMark); len(left) != 1 {
		t.Fatalf("probe channel should exist for manual cleanup: %d", len(left))
	}
	if len(rep.Rows) != 15 {
		t.Fatalf("rows=%d, want 15", len(rep.Rows))
	}
}

// 骨架：14 行全 pending、顺序与 probePlan 一致、组归属齐——异步启动时 UI
// 立即有完整列表可渲染。
func TestProbeSkeletonAllPending(t *testing.T) {
	cl := &Client{base: "http://test"}
	sk := cl.ProbeSkeleton(nil)
	if len(sk.Rows) != 15 {
		t.Fatalf("skeleton rows=%d, want 15", len(sk.Rows))
	}
	if len(sk.Groups) != 0 {
		t.Fatalf("skeleton should carry no group verdicts: %+v", sk.Groups)
	}
	for i, r := range sk.Rows {
		if !r.Pending || r.Group == "" || r.Key == "" {
			t.Fatalf("skeleton row %d not pending/完整: %+v", i, r)
		}
		if r.Group != probePlan[i].Group || r.Key != probePlan[i].Key {
			t.Fatalf("skeleton row %d order mismatch: got %s/%s want %s/%s",
				i, r.Group, r.Key, probePlan[i].Group, probePlan[i].Key)
		}
	}
}

// 流式：StreamProbe 每完成一行就 emit，行序与同步版一致、最终裁决同源。
func TestStreamProbeEmitsEveryRow(t *testing.T) {
	srv := newProbeFake(t, true, false, false)
	c := NewTokenClient(srv.URL, "sk-token")
	var emitted []ProbeResult
	rep := c.StreamProbe(context.Background(), nil, func(r ProbeResult) { emitted = append(emitted, r) })

	if len(emitted) != 15 {
		t.Fatalf("emitted=%d, want 15", len(emitted))
	}
	if len(rep.Rows) != 15 {
		t.Fatalf("report rows=%d, want 15", len(rep.Rows))
	}
	for i := range emitted {
		if emitted[i].Key != rep.Rows[i].Key || emitted[i].Pending {
			t.Fatalf("emit %d mismatch: %+v vs %+v", i, emitted[i], rep.Rows[i])
		}
	}
	if len(rep.Groups) != 7 {
		t.Fatalf("groups=%d, want 7", len(rep.Groups))
	}
}

// 模块过滤（站点勾选联动）：modules 只勾 stateRead 时，探针只出
// status/auth/stateRead/pushWrite 四组的行——logRead/catalog/board 不进
// 计划、不调接口（日志/统计端点未被请求）、裁决也只裁启用组。
func TestStreamProbeFiltersByModules(t *testing.T) {
	srv := newProbeFake(t, true, false, false)
	c := NewTokenClient(srv.URL, "sk-token")
	rep := c.StreamProbe(context.Background(), []string{"stateRead"}, func(ProbeResult) {})

	allowed := map[string]bool{ProbeGroupStatus: true, ProbeGroupAuth: true,
		ProbeGroupStateRead: true, ProbeGroupPushWrite: true}
	for _, r := range rep.Rows {
		if !allowed[r.Group] {
			t.Fatalf("row %s/%s should be filtered out by modules", r.Group, r.Key)
		}
	}
	if len(rep.Groups) != 4 {
		t.Fatalf("groups=%d, want 4（只裁启用组）: %+v", len(rep.Groups), rep.Groups)
	}
	// 行数 = 全计划的启用子集：status 1 + auth 1 + stateRead 3 + pushWrite 4
	if len(rep.Rows) != 9 {
		t.Fatalf("rows=%d, want 9", len(rep.Rows))
	}
	// 骨架同源过滤：pending 行只覆盖启用组。
	sk := c.ProbeSkeleton([]string{"stateRead"})
	if len(sk.Rows) != 9 {
		t.Fatalf("skeleton rows=%d, want 9", len(sk.Rows))
	}
	for _, r := range sk.Rows {
		if !allowed[r.Group] {
			t.Fatalf("skeleton row %s/%s should be filtered out", r.Group, r.Key)
		}
	}
}

// 分组主语义（2026-12-11 用户口径：只要「我能用的」分组）：Groups 直接取
// /api/user/self/groups（profile:read scope，几乎必有）的账号可用分组。
func TestGroupsUsesUsableGroupsAsPrimary(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/user/self/groups", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": map[string]any{
			"taidong_vt_gemini": map[string]any{"ratio": 1, "desc": "vt"},
			"default":           map[string]any{"ratio": 1, "desc": "default"},
		}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewTokenClient(srv.URL, "sk-token")
	groups, err := c.Groups(context.Background())
	if err != nil {
		t.Fatalf("groups: %v", err)
	}
	if len(groups) != 2 || groups[0] != "default" || groups[1] != "taidong_vt_gemini" {
		t.Fatalf("groups = %v, want sorted usable keys", groups)
	}
}

// 探针在细粒度权限站点：分组主路（账号可用分组）通过，detail 标注来源；
// 写链路建渠道用 default 组成功；推送目录组 pass。
func TestProbeAllGroupUsablePrimary(t *testing.T) {
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, body any) {
		w.Header().Set("Content-Type", "application/json")
		writeJSON(w, http.StatusOK, body)
	}
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": map[string]any{"quota_per_unit": 500000, "version": "v-scope"}})
	})
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) { loginOK(w, 1) })
	mux.HandleFunc("/api/user/self/groups", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": map[string]any{
			"taidong_vt_gemini": map[string]any{"ratio": 1, "desc": "vt"},
			"default":           map[string]any{"ratio": 1, "desc": "default"},
		}})
	})
	mux.HandleFunc("/api/user/models", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": []string{"m"}})
	})
	mux.HandleFunc("/api/channel/search", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": map[string]any{"items": []any{}}})
	})
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			write(w, map[string]any{"success": true, "data": map[string]any{"ids": []int{55}}})
			return
		}
		write(w, map[string]any{"success": true, "data": map[string]any{"items": []any{}, "total": 0}})
	})
	mux.HandleFunc("/api/log/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.RawQuery, "channel=") {
			write(w, map[string]any{"success": true, "data": map[string]any{"quota": 0, "rpm": 0, "tpm": 0}})
			return
		}
		write(w, map[string]any{"success": true, "data": map[string]any{"items": []any{}, "total": 0}})
	})
	mux.HandleFunc("/api/log/export", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintln(w, `{"success":true,"data":{"count":0}}`)
	})
	mux.HandleFunc("/api/data/", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": []any{}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewTokenClient(srv.URL, "sk-token")
	rep := c.ProbeAll(context.Background())

	g := probeRow(rep, ProbeGroups)
	if !g.OK || g.Warn {
		t.Fatalf("groups row should be clean ok（账号可用分组为主语义）: %+v", g)
	}
	if !strings.Contains(g.Detail, "账号可用") {
		t.Fatalf("groups detail %q missing source marker", g.Detail)
	}
	if cg := probeGroup(rep, ProbeGroupCatalog); cg.Verdict != "pass" {
		t.Fatalf("catalog verdict=%s, want pass", cg.Verdict)
	}
	// 写链路建渠道用 default 组成功
	if cr := probeRow(rep, ProbePushCreate); !cr.OK {
		t.Fatalf("create should pass: %+v", cr)
	}
}
