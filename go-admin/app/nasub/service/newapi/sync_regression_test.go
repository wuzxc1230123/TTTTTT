package newapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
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
