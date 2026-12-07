package worker

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// bulkRefusingAPI 是 /api/channel/search 的替身：每次调用都按给定的错误
// 拒绝，并数被问了几次。
type bulkRefusingAPI struct {
	*fastPoolAPI
	err   error
	tries int
}

func (f *bulkRefusingAPI) BulkChannelsByStatus(ctx context.Context, status, typeFilter, page, pageSize int) ([]newapi.ListedChannel, int, error) {
	f.tries++
	return nil, 0, f.err
}

// 大站点的全量对账先走 /search 批量口。批量口的一次失败过去直接把池子
// 标成「不支持」——超时、5xx、限速、熔断都算，而旗标没有任何地方清，
// 一次网络抖动之后快路径就没了，直到 worker 重启。这里钉住：只有站点
// 明确拒绝这个接口才降级；其余失败照常退回列表分页，下一轮再试批量口。
func TestBulkFlagOnlyOnDefinitiveRefusal(t *testing.T) {
	search := func(status int, msg string) error {
		return &newapi.Rejected{Method: http.MethodGet, Path: "/api/channel/search", Message: msg, Status: status}
	}
	cases := []struct {
		name string
		err  error
		// down：站点明确拒绝这个接口，池子降级、此后不再问。
		down bool
		// cooling：这次失败给读预算槽降了温（429、熔断），这一轮对账等降温后再续。
		cooling bool
	}{
		{"transport error", errors.New("new-api GET /api/channel/search: context deadline exceeded"), false, false},
		{"rate limited", &newapi.RateLimitedError{Method: "GET", Path: "/api/channel/search"}, false, true},
		// 熔断打开与限速同一处置：读槽降温，这一轮的对账挂起等它恢复。
		{"breaker open", &newapi.BreakerOpenError{Resource: "/api/channel/search"}, false, true},
		{"server error", search(http.StatusBadGateway, "bad gateway"), false, false},
		{"expired token", search(http.StatusUnauthorized, "无效的 Token"), false, false},
		{"business refusal", search(0, "无权进行此操作，仅管理员可用"), false, false},
		{"route missing", search(http.StatusNotFound, ""), true, false},
		{"forbidden", search(http.StatusForbidden, "无权进行此操作，仅管理员可用"), true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			items := make([]newapi.ListedChannel, 150)
			for i := range items {
				items[i] = newapi.ListedChannel{Channel: newapi.Channel{ID: 1 + i, Status: 1, UsedQuota: int64(i + 1)}}
			}
			base := &multiPageAPI{enabledTotal: 150, enabledPages: map[int][]newapi.ListedChannel{1: items[:100], 2: items[100:]}}
			api := &bulkRefusingAPI{fastPoolAPI: &fastPoolAPI{multiPageAPI: base, bulkTotal: 150}, err: c.err}
			pool := &connection.Pool{ID: 96, Name: "p96", QuotaPerUnit: 500000, API: api}
			p := &Pusher{
				DB:     refreshDB(t),
				Pools:  func() *connection.Pools { return connection.Fixed(pool) },
				Budget: syncinfra.NewStrictBudget(50, time.Hour),
				Egress: syncinfra.NewEgressPool(nil),
			}
			seedPlacement(t, p.DB, 9101, 96, "created", idPtr(150))

			if _, err := p.refreshPool(context.Background(), pool, time.Minute); err != nil {
				t.Fatal(err)
			}
			if got := p.driver.Flag(96, "bulk"); got != c.down {
				t.Fatalf("bulk flag = %v, want %v", got, c.down)
			}
			var ch models.Channel
			if err := p.DB.First(&ch, "id = ?", 9101).Error; err != nil {
				t.Fatal(err)
			}
			if c.cooling {
				// 限速和熔断是对整条读路的：降级与否都无从读，对账挂起等降温。
				if p.cur(96).pass == nil {
					t.Fatal("a rate-limited site must leave the pass pending, not report it as reconciled")
				}
			} else {
				// 无论降不降级，这一轮都靠列表页读完整站：150 号的用量已经落库。
				if p.cur(96).pass != nil {
					t.Fatal("the pass should have completed through the paged fallback")
				}
				if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 150 {
					t.Fatalf("channel 9101 quota = %v, want 150 read through the paged fallback", ch.CachedUsedQuota)
				}
			}

			// 再对账一轮：没降级的池子重新试批量口；降级的不再问；降温未过
			// 的整条读路都还没恢复——探测自己就被预算挡下，批量口问不到。
			p.cur(96).lastFull = time.Now().Add(-2 * time.Hour)
			_, err := p.refreshPool(context.Background(), pool, time.Minute)
			if c.cooling {
				if err == nil || !strings.Contains(err.Error(), "rate-limited") {
					t.Fatalf("second round err = %v, want the pool's probe held back by the cooldown", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			wantTries := 2
			if c.down || c.cooling {
				wantTries = 1
			}
			if api.tries != wantTries {
				t.Fatalf("bulk tried %d times over two rounds, want %d", api.tries, wantTries)
			}
		})
	}
}
