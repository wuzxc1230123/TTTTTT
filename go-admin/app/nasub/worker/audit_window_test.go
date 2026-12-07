package worker

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// 审计窗口逐页读。此前只问第一页：本系统一次批量推送在十秒里就能写满一
// 页审计，落在这批回声后面的人工改动读不到，而这一窗照样标成读过——改动
// 只能等常规轮。现在每一页一个读令牌，读到窗口没有下一页为止；读不完的
// （超出页数上限）按批量变更处理；预算不够则这一窗不推进，下一拍重读。

// pagedAuditAPI 是分页的审计接口替身：pages 按页答，more 说这一页后面还有
// 没有，asked 记被问过的页。
type pagedAuditAPI struct {
	*fastPoolAPI
	pages map[int]newapi.ChannelAuditSummary
	more  map[int]bool
	asked []int
}

func (f *pagedAuditAPI) ChannelAuditEventsPage(ctx context.Context, start, end int64, page int) (newapi.ChannelAuditSummary, bool, error) {
	f.asked = append(f.asked, page)
	return f.pages[page], f.more[page], nil
}

func auditPusher(t *testing.T, tokens int, api *pagedAuditAPI) (*Pusher, *connection.Pool) {
	t.Helper()
	pool := &connection.Pool{ID: 85, Name: "p85", QuotaPerUnit: 500000, API: api, ServiceIdentity: "svc-connector"}
	p := &Pusher{
		DB:     refreshDB(t),
		Pools:  func() *connection.Pools { return connection.Fixed(pool) },
		Budget: syncinfra.NewStrictBudget(tokens, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
	p.ensureMaps()
	return p, pool
}

func TestAuditWindowReadsEveryPage(t *testing.T) {
	api := &pagedAuditAPI{
		fastPoolAPI: &fastPoolAPI{multiPageAPI: &multiPageAPI{rows: channelRows(505, 506)}},
		pages: map[int]newapi.ChannelAuditSummary{
			1: {ChannelIDs: []int{505}, Events: []newapi.ChannelAuditEvent{{ChannelID: 505, Action: "channel.update", Username: "svc-connector", At: 1009}}},
			2: {ChannelIDs: []int{506}, Events: []newapi.ChannelAuditEvent{{ChannelID: 506, Action: "channel.status_update", Username: "ops-alice", At: 1008}}},
		},
		more: map[int]bool{1: true, 2: false},
	}
	p, pool := auditPusher(t, 50, api)
	seedPlacement(t, p.DB, 40505, 85, "created", idPtr(505))
	seedPlacement(t, p.DB, 40506, 85, "created", idPtr(506))

	p.auditPool(context.Background(), pool, api)

	if !slices.Equal(api.asked, []int{1, 2}) {
		t.Fatalf("asked pages %v, want 1 then 2 — the hand edit sits on the second page", api.asked)
	}
	if api.idCalls != 2 {
		t.Fatalf("point-read %d channels, want both — the one on page 2 included", api.idCalls)
	}
	noteOf := func(channelID int) string {
		t.Helper()
		var pl models.ChannelPlacement
		if err := p.DB.Where("channel_id = ?", channelID).First(&pl).Error; err != nil {
			t.Fatalf("reload placement %d: %v", channelID, err)
		}
		return pl.ExternalNote
	}
	if note := noteOf(40506); !strings.Contains(note, "ops-alice") {
		t.Fatalf("the hand edit of 506 carries no attribution: %q", note)
	}
	if note := noteOf(40505); strings.Contains(note, "ops-alice") {
		t.Fatalf("our own echo on 505 must not be attributed to a hand edit: %q", note)
	}
	if p.cur(85).auditAt == 0 {
		t.Fatal("the window read whole must advance the audit cursor")
	}
	if got := p.Egress.TotalRemaining(context.Background(), p.Budget, 85); got != 50-2-2 {
		t.Fatalf("%d tokens left, want %d — one per page and one per point read", got, 50-2-2)
	}
}

func TestAuditWindowBeyondItsPageCapIsABulkChange(t *testing.T) {
	api := &pagedAuditAPI{fastPoolAPI: &fastPoolAPI{multiPageAPI: &multiPageAPI{}},
		pages: map[int]newapi.ChannelAuditSummary{1: {}, 2: {}, 3: {}, 4: {}, 5: {}, 6: {}},
		more:  map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true, 6: true}}
	p, pool := auditPusher(t, 50, api)

	p.auditPool(context.Background(), pool, api)

	if len(api.asked) != auditReadPages {
		t.Fatalf("asked %d pages, want the cap of %d — page after page of our own echoes is not worth the budget", len(api.asked), auditReadPages)
	}
	if p.cur(85).pass == nil {
		t.Fatal("a window with pages left unread must wake a pass: what they hold was not seen")
	}
}

func TestAuditWindowWithoutTheBudgetStaysUnread(t *testing.T) {
	api := &pagedAuditAPI{fastPoolAPI: &fastPoolAPI{multiPageAPI: &multiPageAPI{}},
		pages: map[int]newapi.ChannelAuditSummary{1: {}, 2: {}, 3: {}},
		more:  map[int]bool{1: true, 2: true, 3: true}}
	p, pool := auditPusher(t, 2, api) // 两枚令牌：读到第三页就没有了

	p.auditPool(context.Background(), pool, api)

	if !slices.Equal(api.asked, []int{1, 2}) {
		t.Fatalf("asked pages %v, want 1 and 2 — the pages the budget paid for", api.asked)
	}
	if p.cur(85).auditAt != 0 {
		t.Fatal("a window that could not be read whole must not be marked read — it is read again next tick")
	}
	if p.cur(85).pass != nil {
		t.Fatal("a window left unread for want of budget is not a bulk change: the next tick reads it")
	}
}
