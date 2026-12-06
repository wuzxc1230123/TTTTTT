package newapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// auditEntry 是一条不带渠道 id 的操作（本系统批量推送的回声）。
func auditEcho(at int) string {
	return fmt.Sprintf(`{"action":"channel.create","created_at":%d,"username":"svc-connector","other":{"op":{"params":{"name":"f","type":1,"count":1}}}}`, at)
}

// auditHandEdit 是一条人工改动某个渠道的操作。
func auditHandEdit(id, at int) string {
	return fmt.Sprintf(`{"action":"channel.update","created_at":%d,"username":"ops-alice","other":{"op":{"action":"channel.update","params":{"id":%d,"name":"b"}}}}`, at, id)
}

// 窗口里的条目多于一页：逐页问下去，站点报了 total 就按它回答「还有没有」
// ——只读第一页的话，落在一大批回声后面的人工改动永远读不到。
func TestChannelAuditEventsPageWalksTheWindow(t *testing.T) {
	echoes := func(from int) string {
		parts := make([]string, 100)
		for i := range parts {
			parts[i] = auditEcho(from + i)
		}
		return strings.Join(parts, ",")
	}
	const total = 250
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Query().Get("p"))
		page, _ := strconv.Atoi(r.URL.Query().Get("p"))
		switch page {
		case 1:
			fmt.Fprintf(w, `{"success":true,"data":{"items":[%s],"total":%d,"page":1,"page_size":100}}`, echoes(1100), total)
		case 2:
			fmt.Fprintf(w, `{"success":true,"data":{"items":[%s,%s],"total":%d,"page":2,"page_size":100}}`, echoes(1001), auditHandEdit(77, 1000), total)
		default:
			fmt.Fprintf(w, `{"success":true,"data":{"items":[%s],"total":%d,"page":%d,"page_size":100}}`, echoes(900), total, page)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "nap_test")

	sum, more, err := c.ChannelAuditEventsPage(context.Background(), 100, 200, 1)
	if err != nil || !more || len(sum.ChannelIDs) != 0 {
		t.Fatalf("page 1 = (%+v, more %v, %v), want the echoes only and more pages behind them", sum, more, err)
	}
	sum, more, err = c.ChannelAuditEventsPage(context.Background(), 100, 200, 2)
	if err != nil || !more || len(sum.ChannelIDs) != 1 || sum.ChannelIDs[0] != 77 {
		t.Fatalf("page 2 = (%+v, more %v, %v), want the hand edit of channel 77 that lands behind the echoes", sum, more, err)
	}
	if len(sum.Events) != 1 || sum.Events[0].Username != "ops-alice" {
		t.Fatalf("events = %+v, want channel 77 by ops-alice", sum.Events)
	}
	sum, more, err = c.ChannelAuditEventsPage(context.Background(), 100, 200, 3)
	if err != nil || more {
		t.Fatalf("page 3 = (more %v, %v), want the window's last page (250 entries in all)", more, err)
	}
	if !strings.Contains(strings.Join(asked, " "), "1 2 3") {
		t.Fatalf("asked pages %v, want 1, 2, 3", asked)
	}
}

// 不报 total 的构建：满页当作还有下一页，短页为止。
func TestChannelAuditEventsPageWithoutATotal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("p"))
		n := 100
		if page > 1 {
			n = 40
		}
		parts := make([]string, n)
		for i := range parts {
			parts[i] = auditEcho(1100 + i)
		}
		fmt.Fprintf(w, `{"success":true,"data":{"items":[%s],"page":%d,"page_size":100}}`, strings.Join(parts, ","), page)
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "nap_test")

	if _, more, err := c.ChannelAuditEventsPage(context.Background(), 100, 200, 1); err != nil || !more {
		t.Fatalf("a full page = (more %v, %v), want more pages behind it", more, err)
	}
	if _, more, err := c.ChannelAuditEventsPage(context.Background(), 100, 200, 2); err != nil || more {
		t.Fatalf("a short page = (more %v, %v), want the window's end", more, err)
	}
}

// 单页入口照旧只答第一页（不带「还有没有」）。
func TestChannelAuditEventsStillReadsTheFirstPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("p"); got != "1" {
			t.Errorf("asked page %q, want 1", got)
		}
		fmt.Fprint(w, auditPage(auditHandEdit(77, 1000)))
	}))
	defer srv.Close()
	sum, err := NewClient(srv.URL, "nap_test").ChannelAuditEvents(context.Background(), 100, 200)
	if err != nil || len(sum.ChannelIDs) != 1 || sum.ChannelIDs[0] != 77 {
		t.Fatalf("summary = %+v, %v, want channel 77", sum, err)
	}
}
