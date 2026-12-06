package newapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// The export stream against a fake site: the NDJSON lines, the final envelope
// and its count, the Date header, and the refusals. The audit poll's page
// further down, in the shapes the sites' versions answer it.

// line is one exported log as the site writes it (new-api's Log JSON: the
// channel id is under "channel").
func line(id, at, typ, channel int, model string, quota int) string {
	return fmt.Sprintf(`{"id":%d,"user_id":2,"created_at":%d,"type":%d,"content":"token used",`+
		`"username":"alice","token_name":"tk","model_name":%q,"quota":%d,"prompt_tokens":10,"completion_tokens":5,`+
		`"use_time":2,"is_stream":false,"channel":%d,"channel_name":"c","token_id":7,"group":"default",`+
		`"ip":"10.0.0.1","request_id":"req-1","upstream_request_id":"up-1","other":"{\"admin_info\":{\"channel_affinity\":{}}}"}`,
		id, at, typ, model, quota, channel)
}

func TestStreamLogsReadsTheWholeWindow(t *testing.T) {
	served := time.Date(2026, 12, 5, 1, 2, 3, 0, time.UTC)
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.RequestURI(), r.Header.Get("Authorization")
		w.Header().Set("Date", served.Format(http.TimeFormat))
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprint(w, line(9, 1800000099, LogTypeConsume, 55, "gpt-x", 500)+"\n")
		fmt.Fprint(w, line(8, 1800000090, LogTypeTopup, 0, "", 100)+"\n")
		fmt.Fprint(w, "not json at all\n")
		fmt.Fprint(w, line(7, 1800000080, LogTypeError, 55, "gpt-x", 0)+"\n")
		fmt.Fprint(w, `{"success":true,"data":{"count":3}}`+"\n")
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "nap_test")

	var rows []LogRow
	stat, err := c.StreamLogs(context.Background(), 100, 200, func(r LogRow) error {
		rows = append(rows, r)
		return nil
	})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if gotPath != "/api/log/export?start_timestamp=100&end_timestamp=200" || gotAuth != "Bearer nap_test" {
		t.Fatalf("asked %s with %q", gotPath, gotAuth)
	}
	if stat.Lines != 3 || stat.Reported != 3 || !stat.Complete() || stat.Served != served.Unix() {
		t.Fatalf("stat = %+v, want 3 lines, a count of 3, the site's clock %d", stat, served.Unix())
	}
	if len(rows) != 3 {
		t.Fatalf("%d rows handed over, want 3 (the unparseable line is skipped)", len(rows))
	}
	if r := rows[0]; r.ID != 9 || r.CreatedAt != 1800000099 || r.Type != LogTypeConsume || r.ChannelID != 55 ||
		r.ModelName != "gpt-x" || r.Quota != 500 || r.PromptTokens != 10 || r.CompletionTokens != 5 || r.UseTime != 2 ||
		r.Username != "alice" || r.TokenID != 7 || r.RequestID != "req-1" || string(r.Other) == "" {
		t.Fatalf("first row = %+v", r)
	}
	if rows[1].Type != LogTypeTopup || rows[2].Type != LogTypeError {
		t.Fatalf("every type comes through the stream: %+v", rows)
	}
}

func TestExportConsumeLogsFoldsPerChannel(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.RequestURI()
		fmt.Fprint(w, line(9, 1800000099, LogTypeConsume, 56, "gpt-x", 7)+"\n")
		fmt.Fprint(w, line(8, 1800000098, LogTypeConsume, 55, "gpt-x", 500)+"\n")
		fmt.Fprint(w, line(7, 1800000090, LogTypeConsume, 55, "gpt-x", 5)+"\n")
		fmt.Fprint(w, line(6, 1800000080, LogTypeConsume, 0, "gpt-x", 3)+"\n") // 无渠道：不是哪个渠道的花销
		fmt.Fprint(w, `{"success":true,"data":{"count":4}}`+"\n")
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "nap_test")

	deltas, err := c.ExportConsumeLogs(context.Background(), 100, 200)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if gotPath != "/api/log/export?start_timestamp=100&end_timestamp=200&type=2" {
		t.Fatalf("asked %s, want the consume type", gotPath)
	}
	want := []LogDelta{{ChannelID: 55, QuotaSum: 505, Count: 2, Newest: 1800000098}, {ChannelID: 56, QuotaSum: 7, Count: 1, Newest: 1800000099}}
	if len(deltas) != 2 || deltas[0] != want[0] || deltas[1] != want[1] {
		t.Fatalf("deltas = %+v, want %+v in channel order", deltas, want)
	}
}

func TestStreamLogsStopsAtTheCallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, line(9, 1800000099, LogTypeConsume, 55, "gpt-x", 500)+"\n")
		fmt.Fprint(w, line(8, 1800000090, LogTypeConsume, 55, "gpt-x", 5)+"\n")
		fmt.Fprint(w, `{"success":true,"data":{"count":2}}`+"\n")
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "nap_test")

	stop := errors.New("window full")
	handed := 0
	stat, err := c.StreamLogs(context.Background(), 100, 200, func(LogRow) error {
		handed++
		return stop
	})
	if !errors.Is(err, stop) || handed != 1 || stat.Lines != 1 {
		t.Fatalf("err = %v, %d rows handed over, stat = %+v; want the callback's error after the first row", err, handed, stat)
	}
}

func TestStreamLogsRefusals(t *testing.T) {
	served := time.Date(2026, 12, 5, 1, 2, 3, 0, time.UTC)
	serve := func(t *testing.T, status int, body string, headers map[string]string) *Client {
		t.Helper()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Date", served.Format(http.TimeFormat))
			for k, v := range headers {
				w.Header().Set(k, v)
			}
			w.WriteHeader(status)
			fmt.Fprint(w, body)
		}))
		t.Cleanup(srv.Close)
		return NewClient(srv.URL, "nap_test")
	}
	ctx := context.Background()
	nothing := func(LogRow) error { return nil }

	for _, status := range []int{http.StatusNotFound, http.StatusForbidden, http.StatusMethodNotAllowed} {
		if _, err := serve(t, status, "", nil).StreamLogs(ctx, 100, 200, nothing); !errors.Is(err, ErrExportUnsupported) {
			t.Fatalf("HTTP %d = %v, want ErrExportUnsupported", status, err)
		}
	}

	c := serve(t, http.StatusTooManyRequests, "", map[string]string{"Retry-After": "7"})
	stat, err := c.StreamLogs(ctx, 100, 200, nothing)
	var rl *RateLimitedError
	if !errors.As(err, &rl) || rl.RetryAfter != 7*time.Second {
		t.Fatalf("429 = %v, want a RateLimitedError with the site's Retry-After", err)
	}
	if stat.Served != served.Unix() {
		t.Fatalf("a refusal still carries the site's clock: %+v", stat)
	}

	if _, err := serve(t, http.StatusInternalServerError, "boom sk-secret-1234567890", nil).StreamLogs(ctx, 100, 200, nothing); err == nil || strings.Contains(err.Error(), "sk-secret") {
		t.Fatalf("HTTP 500 = %v, want an error without the site's secrets", err)
	}

	// 站点用 200 加一行结果对象拒绝：关了导出 = 不支持，其余是拒绝。
	if _, err := serve(t, 200, `{"success":false,"message":"Log export is disabled"}`+"\n", nil).
		StreamLogs(ctx, 100, 200, nothing); !errors.Is(err, ErrExportUnsupported) {
		t.Fatalf("a disabled export = %v, want ErrExportUnsupported", err)
	}
	var rej *Rejected
	if _, err := serve(t, 200, `{"success":false,"message":"Another log export is running. Try again after it finishes."}`+"\n", nil).
		StreamLogs(ctx, 100, 200, nothing); !errors.As(err, &rej) {
		t.Fatalf("a concurrent export = %v, want a Rejected", err)
	}
	if _, err := serve(t, 200, `{"success":false,"message":"The time range cannot exceed 7 days"}`+"\n", nil).
		StreamLogs(ctx, 100, 200, nothing); !errors.As(err, &rej) {
		t.Fatalf("too wide a range = %v, want a Rejected", err)
	}
}

func TestStreamLogsSaysWhenTheWindowWasNotWhole(t *testing.T) {
	// 站点报的行数对不上：这一窗不能当读全了。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, line(9, 1800000099, LogTypeConsume, 55, "gpt-x", 500)+"\n")
		fmt.Fprint(w, `{"success":true,"data":{"count":3}}`+"\n")
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "nap_test")
	stat, err := c.StreamLogs(context.Background(), 100, 200, func(LogRow) error { return nil })
	if err != nil || stat.Lines != 1 || stat.Reported != 3 || stat.Complete() {
		t.Fatalf("stat = %+v err=%v, want 1 of 3 lines: not whole", stat, err)
	}

	// 结果对象没带行数（不报数的分支）：无从对账，按读全了算。
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, line(9, 1800000099, LogTypeConsume, 55, "gpt-x", 500)+"\n")
		fmt.Fprint(w, `{"success":true,"message":""}`+"\n")
	}))
	defer srv2.Close()
	stat, err = NewClient(srv2.URL, "nap_test").StreamLogs(context.Background(), 100, 200, func(LogRow) error { return nil })
	if err != nil || stat.Lines != 1 || stat.Reported != -1 || !stat.Complete() {
		t.Fatalf("stat = %+v err=%v, want a count of -1 and whole", stat, err)
	}
}

func TestStreamLogsReportsABrokenStream(t *testing.T) {
	// 站点写到一半连接断了：读到的行已交给回调，错误原样带回。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, line(9, 1800000099, LogTypeConsume, 55, "gpt-x", 500)+"\n")
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler) // 关掉连接，不写分块结尾
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "nap_test")
	var got []LogRow
	stat, err := c.StreamLogs(context.Background(), 100, 200, func(r LogRow) error {
		got = append(got, r)
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "stream:") || len(got) != 1 || stat.Lines != 1 {
		t.Fatalf("err = %v, %d rows, stat = %+v; want a stream error after the row that arrived", err, len(got), stat)
	}
}

// auditPage is /api/audit's answer: the entries behind the envelope.
func auditPage(items ...string) string {
	return fmt.Sprintf(`{"success":true,"data":{"items":[%s],"total":%d,"page":1,"page_size":100}}`,
		strings.Join(items, ","), len(items))
}

func TestChannelAuditEventsReadsTheIdWhereNewApiPutsIt(t *testing.T) {
	// 自从有 /api/audit（2026-09）起，new-api 把操作放在 other.op 下、参数放在
	// other.op.params 下：渠道 id 在 other.op.params.id，不在 other.id。
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.RequestURI()
		fmt.Fprint(w, auditPage(
			`{"action":"channel.status_update","created_at":1009,"username":"ops-alice","token_ref":"fp1","other":{"op":{"action":"channel.status_update","params":{"id":55,"status":2,"changed":true}}}}`,
			`{"action":"channel.update","created_at":1008,"username":"svc-connector","other":{"op":{"action":"channel.update","params":{"id":56,"name":"b","changed_fields":["models"]}}}}`,
			`{"action":"channel.delete","created_at":1007,"other":{"op":{"params":{"id":57,"name":"c"}}}}`,
			`{"action":"channel.multi_key_manage","created_at":1006,"other":{"op":{"params":{"action":"disable","id":"58"}}}}`, // 引号里的数字也是它
			`{"action":"channel.upstream_apply","created_at":1005,"other":{"op":{"params":{"id":59}}}}`,
			`{"action":"channel.update","created_at":1004,"other":{"op":{"params":{"id":55}}}}`,                       // 同一个渠道再改一次：只报一次
			`{"action":"channel.key_view","created_at":1003,"other":{"op":{"params":{"id":60,"name":"e"}}}}`,          // 只是看密钥：渠道没变
			`{"action":"channel.create","created_at":1002,"other":{"op":{"params":{"name":"f","type":1,"count":1}}}}`, // 没有渠道 id
			`{"action":"channel.tag_edit","created_at":1001,"other":{"op":{"params":{"tag":"x"}}}}`,
			`{"action":"channel.upstream_apply_all","created_at":1000,"other":{"op":{"params":{"count":12}}}}`,
		))
	}))
	defer srv.Close()

	sum, err := NewClient(srv.URL, "nap_test").ChannelAuditEvents(context.Background(), 100, 200)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if want := "/api/audit?category=operation&success=true&start_timestamp=100&end_timestamp=200&p=1&page_size=100"; gotPath != want {
		t.Fatalf("asked %s, want %s", gotPath, want)
	}
	if !slices.Equal(sum.ChannelIDs, []int{55, 56, 57, 58, 59}) || !sum.BulkChange || sum.Newest != 1009 {
		t.Fatalf("summary = %+v, want channels 55–59 once each, a bulk change, newest 1009", sum)
	}
	// 操作者随行携带：55 由 ops-alice 改（token 指纹 fp1），56 由 svc-connector
	// 改；无 username 的行（旧形状）留空，归属降级由调用方处理。
	if len(sum.Events) != 5 {
		t.Fatalf("events = %d 条, want 5（每个渠道一条）", len(sum.Events))
	}
	if sum.Events[0].ChannelID != 55 || sum.Events[0].Username != "ops-alice" || sum.Events[0].TokenRef != "fp1" || sum.Events[0].At != 1009 {
		t.Fatalf("event[0] = %+v, want channel 55 by ops-alice (fp1) at 1009", sum.Events[0])
	}
	if sum.Events[1].Username != "svc-connector" {
		t.Fatalf("event[1].username = %q, want svc-connector", sum.Events[1].Username)
	}
	if sum.Events[2].Username != "" {
		t.Fatalf("无操作者列的行应留空, 得 %q", sum.Events[2].Username)
	}
}

func TestChannelAuditEventsReadsOlderAndFlattenedShapes(t *testing.T) {
	// 参数直接摊在 other 里、action 只写在 other.op.action 里、other 是一段 JSON
	// 文本（2026-09 之前这些条目是 logs 表的行，other 列就是字符串）——都认；
	// 一条的 other 坏了只丢这一条，不把整页判成出错。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, auditPage(
			`{"action":"channel.status_update","created_at":1009,"other":{"id":55,"status":2}}`,
			`{"created_at":1008,"other":{"op":{"action":"channel.delete","params":{"id":56}}}}`,
			`{"created_at":1007,"other":"{\"op\":{\"action\":\"channel.update\",\"params\":{\"id\":57}}}"}`,
			`{"action":"channel.delete_batch","created_at":1006,"other":null}`,
			`{"action":"channel.status_update","created_at":1005}`,
			`{"action":"channel.update","created_at":1004,"other":"not json"}`,
		))
	}))
	defer srv.Close()

	sum, err := NewClient(srv.URL, "nap_test").ChannelAuditEvents(context.Background(), 100, 200)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if !slices.Equal(sum.ChannelIDs, []int{55, 56, 57}) || !sum.BulkChange || sum.Newest != 1009 {
		t.Fatalf("summary = %+v, want channels 55–57, a bulk change, newest 1009", sum)
	}
}

func TestChannelAuditEventsRefusals(t *testing.T) {
	// 2026-09 之前的站点没有 /api/audit：404 / 403 / 405 是「不支持」，不是故障——
	// 空着答的（错误文本里带状态码）和带 new-api 错误体的（Rejected）都一样。
	for _, tc := range []struct {
		status int
		body   string
	}{
		{http.StatusNotFound, ""},
		{http.StatusMethodNotAllowed, ""},
		{http.StatusForbidden, `{"success":false,"message":"no permission"}`},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.body)
		}))
		_, err := NewClient(srv.URL, "nap_test").ChannelAuditEvents(context.Background(), 100, 200)
		srv.Close()
		if !errors.Is(err, ErrAuditUnsupported) {
			t.Fatalf("HTTP %d: err = %v, want %v", tc.status, err, ErrAuditUnsupported)
		}
	}

	// 别的失败原样报出：不吞成「没有人工操作」。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"success":true,"data":{"items":"not a page of entries"}}`)
	}))
	defer srv.Close()
	if _, err := NewClient(srv.URL, "nap_test").ChannelAuditEvents(context.Background(), 100, 200); err == nil || !strings.Contains(err.Error(), "unexpected data") {
		t.Fatalf("err = %v, want the malformed page reported", err)
	}
}

// FindChannelByName 是推送异常（超时/5xx/断连）后的读回确认：命中即成功、
// 未命中即确认失败；站点给渠道名加前缀时按包含匹配（与 CreateChannel 的
// id-less 找回同口径）。
func TestFindChannelByName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.RequestURI(), "/api/channel/search") {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"success":true,"data":{"items":[{"id":7,"name":"xiaoqi-16-audit-20260101-1200-x9"},{"id":8,"name":"unrelated"}]}}`)
	}))
	defer srv.Close()

	id, found, err := NewClient(srv.URL, "nap_test").FindChannelByName(context.Background(), "audit-20260101-1200-x9")
	if err != nil || !found || id != 7 {
		t.Fatalf("FindChannelByName = (%d,%v,%v), want (7,true,nil)", id, found, err)
	}
	id, found, err = NewClient(srv.URL, "nap_test").FindChannelByName(context.Background(), "audit-20260101-1200-missing")
	if err != nil || found || id != 0 {
		t.Fatalf("miss = (%d,%v,%v), want (0,false,nil)", id, found, err)
	}
}

// IsConfirmedRejection：4xx = 站点明确拒绝（结果确定），5xx/超时 = 未知
// （读回确认才有意义）。
func TestIsConfirmedRejection(t *testing.T) {
	if !IsConfirmedRejection(&Rejected{Status: 400, Message: "bad"}) {
		t.Fatalf("400 应为明确拒绝")
	}
	if IsConfirmedRejection(&Rejected{Status: 502, Message: "bad gateway"}) {
		t.Fatalf("5xx 是未知结果，不是明确拒绝")
	}
	if IsConfirmedRejection(context.DeadlineExceeded) {
		t.Fatalf("超时是未知结果，不是明确拒绝")
	}
}

// WhoAmI 解析本系统凭据在站点上的服务身份（失联归因的锚）：取 username
// 并去掉首尾空白；站点拒绝/形状不对时返回错误，调用方降级来源不明。
func TestWhoAmI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != "/api/user/self" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"success":true,"data":{"username":"  svc-connector ","id":3}}`)
	}))
	defer srv.Close()

	who, err := NewClient(srv.URL, "nap_test").WhoAmI(context.Background())
	if err != nil || who != "svc-connector" {
		t.Fatalf("WhoAmI = (%q,%v), want (svc-connector,nil)", who, err)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer bad.Close()
	if _, err := NewClient(bad.URL, "nap_test").WhoAmI(context.Background()); err == nil {
		t.Fatalf("拒绝响应应返回错误")
	}
}

// IdentityHint：登录模式免一次请求直接给登录名（站点审计将记的正是它）；
// PAT 模式无 Hint——身份需要 WhoAmI 现读。
func TestIdentityHint(t *testing.T) {
	if got := NewClient("http://x", "ops-alice:pw").IdentityHint(); got != "ops-alice" {
		t.Fatalf("登录模式 Hint = %q, want ops-alice", got)
	}
	if got := NewClient("http://x", "nap_test").IdentityHint(); got != "" {
		t.Fatalf("PAT 模式 Hint = %q, want 空", got)
	}
}
