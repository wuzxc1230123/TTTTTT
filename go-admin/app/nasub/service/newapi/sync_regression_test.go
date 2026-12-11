package newapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSyncRegressionConfiguredProxyIsUsed(t *testing.T) {
	originHits, proxyHits := 0, 0
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originHits++
		fmt.Fprint(w, `{"success":true,"data":{"quota_per_unit":500000}}`)
	}))
	defer origin.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits++
		fmt.Fprint(w, `{"success":true,"data":{"quota_per_unit":500000}}`)
	}))
	defer proxy.Close()
	client := NewTokenClient(origin.URL, "audit-token")
	if err := client.SetProxy(proxy.URL); err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.SiteStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	if proxyHits != 1 || originHits != 0 {
		t.Fatalf("proxy hits=%d, direct origin hits=%d", proxyHits, originHits)
	}
}

func TestSyncRegressionIncompleteExportFails(t *testing.T) {
	for _, body := range []string{
		"{\"id\":1,\"created_at\":100,\"type\":2,\"channel\":1}\n",
		"<html>login required</html>\n",
		"bad-json\n{\"success\":true,\"data\":{\"count\":0}}\n",
		"{\"success\":true,\"data\":{}}\n",
	} {
		t.Run(fmt.Sprintf("body-%d", len(body)), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
			defer server.Close()
			client := NewTokenClient(server.URL, "audit-token")
			stat, err := client.StreamLogs(context.Background(), 1, 200, func(LogRow) error { return nil })
			if err == nil {
				t.Fatalf("incomplete export accepted: lines=%d, reported=%d, body=%q", stat.Lines, stat.Reported, body)
			}
		})
	}
}

func TestSyncRegressionCompleteEmptyExport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"success":true,"data":{"count":0}}`) }))
	defer server.Close()
	stat, err := NewTokenClient(server.URL, "token").StreamLogs(context.Background(), 1, 2, func(LogRow) error { t.Error("unexpected log row"); return nil })
	if err != nil || stat.Lines != 0 || stat.Reported != 0 {
		t.Fatalf("empty complete export: %+v %v", stat, err)
	}
}

func TestSyncRegressionProxyCanBeCleared(t *testing.T) {
	proxyHits := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { proxyHits++; fmt.Fprint(w, `{"success":true,"data":{}}`) }))
	defer proxy.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"success":true,"data":{"quota_per_unit":123}}`)
	}))
	defer origin.Close()
	client := NewTokenClient(origin.URL, "token")
	if err := client.SetProxy(proxy.URL); err != nil {
		t.Fatal(err)
	}
	if err := client.SetProxy(""); err != nil {
		t.Fatal(err)
	}
	unit, _, err := client.SiteStatus(context.Background())
	if err != nil || unit != 123 || proxyHits != 0 {
		t.Fatalf("proxy was not cleared: unit=%v proxy=%d err=%v", unit, proxyHits, err)
	}
	if err := client.SetProxy("ftp://127.0.0.1:1"); err == nil {
		t.Fatal("unsupported proxy scheme accepted")
	}
}

// 流式导出的内存护栏（全量审计 2026-12-11 P1）：单行超 exportLineMax 报错
// 不再无限累积（一行无换行的 GB 级数据曾能把整个进程 OOM）；整流累计超
// exportStreamMax 同样报错（60s 超时之外的内存边界）。限额是包级 var，
// 测试调小演练后复原。
func TestStreamLogsRejectsOversizedRow(t *testing.T) {
	big := strings.Repeat("x", 5<<20) // 5MB 单行 > 4MB 上限
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintf(w, "{\"id\":1,\"created_at\":100,\"type\":2,\"channel\":1,\"content\":\"%s\"}\n", big)
		fmt.Fprint(w, "{\"success\":true,\"data\":{\"count\":1}}\n")
	}))
	defer server.Close()
	_, err := NewTokenClient(server.URL, "token").StreamLogs(context.Background(), 1, 200, func(LogRow) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "oversized") {
		t.Fatalf("oversized row accepted: err = %v, want oversized-row error", err)
	}
}

func TestStreamLogsRejectsOversizedStream(t *testing.T) {
	origLine, origStream := exportLineMax, exportStreamMax
	exportLineMax, exportStreamMax = 1<<20, 4<<10 // 行限 1MB（放行 1KB 行）、流限 4KB
	defer func() { exportLineMax, exportStreamMax = origLine, origStream }()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		for i := 0; i < 8; i++ { // 8 × 1KB = 8KB > 4KB 流限
			fmt.Fprint(w, "{\"id\":1,\"created_at\":100,\"type\":2,\"channel\":1,\"content\":\""+strings.Repeat("y", 1000)+"\"}\n")
		}
		fmt.Fprint(w, "{\"success\":true,\"data\":{\"count\":8}}\n")
	}))
	defer server.Close()
	_, err := NewTokenClient(server.URL, "token").StreamLogs(context.Background(), 1, 200, func(LogRow) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("oversized stream accepted: err = %v, want stream-budget error", err)
	}
}
