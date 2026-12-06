package worker

import (
	"context"
	"fmt"
	"testing"
	"time"

	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// breakerAPI 的点读一律被熔断拒绝：调用根本没出去。calls 数真正拨出去的
// 次数——每拨一次，一枚读令牌已经扣掉了。
type breakerAPI struct {
	*multiPageAPI
	calls int
}

func (f *breakerAPI) Channel(ctx context.Context, id int) (newapi.Channel, error) {
	f.calls++
	return newapi.Channel{}, &newapi.BreakerOpenError{Resource: "/api/channel/"}
}

// 熔断打开时调用没出去，读令牌却已经扣了。越过失败继续读的循环（点读、积
// 压）会在一瞬间把整个预算撞在熔断上，熔断试探恢复时反而没额度读。熔断
// 拒绝给这个读槽降一小会儿温：只赔一枚令牌，调用方随之停手。
func TestAnOpenBreakerCoolsTheReadSlot(t *testing.T) {
	ctx := context.Background()
	api := &breakerAPI{multiPageAPI: &multiPageAPI{}}
	pool := &connection.Pool{ID: 88, Name: "p88", QuotaPerUnit: 500000, API: api}
	p := &Pusher{
		Pools:  func() *connection.Pools { return connection.Fixed(pool) },
		Budget: syncinfra.NewStrictBudget(100, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
	p.ensureMaps()
	ids := make([]int, 100)
	for i := range ids {
		ids[i] = 600 + i
	}

	unread, err := p.readStates(ctx, pool, ids, map[int]*newapi.Channel{})
	if len(unread) != len(ids) || err == nil {
		t.Fatalf("unread %d, err %v, want every id left for a later round and the refusal reported", len(unread), err)
	}
	if api.calls != 1 {
		t.Fatalf("the loop took a token and hit the open breaker %d times, want once — every one of them was a read the site never saw", api.calls)
	}
	if !p.Budget.IsCooling(88, 0) {
		t.Fatal("the slot an open breaker refused on is not cooling: the next loop takes tokens to hit it again")
	}
}

// 冷却只落在被拒绝的那个槽上；别的出口照常读。
func TestBreakerCooldownStaysOnItsSlot(t *testing.T) {
	ctx := context.Background()
	budget := syncinfra.NewStrictBudget(10, time.Hour)
	noteUpstreamLimit(budget, 89, 1, fmt.Errorf("channel 7: %w", &newapi.BreakerOpenError{Resource: "/api/channel/"}))
	if !budget.IsCooling(89, 1) {
		t.Fatal("the slot the breaker refused on must cool")
	}
	if budget.IsCooling(89, 0) {
		t.Fatal("the cooldown leaked to another slot")
	}
	if !budget.Allow(ctx, 89, 0, 1) {
		t.Fatal("another slot must still read")
	}
}
