package worker

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// 站点的 HTTP 状态按类型识别，不按错误文本。客户端出口给非 2xx 应答包的是
// newapi.StatusError，worker 只认它（调用处再包一层也认得）。此前这里是
// strings.Contains(err.Error(), "HTTP 429" / "HTTP 404" / "HTTP 405")：错误
// 文本一改（方法、路径、前缀），限流就静默退化成普通失败——读槽不降温、补推
// 按普通退避连撞限流；老站点的 404 也认不出来，批量启停每一轮都撞一次。

// typedStatus 是一次调用处包了一层的非 2xx：worker 拿到的就是这层包装。
func typedStatus(status int, what string) error {
	return fmt.Errorf("channel 7: %w", &newapi.StatusError{Method: "GET", Path: "/api/channel/7", Status: status, Msg: what})
}

// 读槽：类型化的 429 降温；没有状态码的错误（传输失败）不是限流。
func TestATyped429CoolsTheReadSlot(t *testing.T) {
	budget := syncinfra.NewStrictBudget(10, time.Hour)
	noteUpstreamLimit(budget, 99, 0, typedStatus(429, "limited"))
	if !budget.IsCooling(99, 0) {
		t.Fatal("a typed 429 must cool the read slot it came in on")
	}
	if budget.IsCooling(99, 1) {
		t.Fatal("the cooldown leaked to another slot")
	}
	plain := syncinfra.NewStrictBudget(10, time.Hour)
	noteUpstreamLimit(plain, 99, 0, errors.New("dial tcp: i/o timeout"))
	if plain.IsCooling(99, 0) {
		t.Fatal("a transport failure must not be read as a rate limit")
	}
}

// 补推：类型化的 429 算「让等」——冷却后重试，不计入站点对这个渠道的判决；
// 带状态的 5xx 还是不带判决的暂时不可用。
func TestATyped429PutsTheJobOffAsALimit(t *testing.T) {
	pool := &connection.Pool{ID: 99, Name: "p99"}
	if je := callErr(pool, typedStatus(429, "limited")); !je.limited || je.rejected {
		t.Fatalf("a typed 429 = limited %v rejected %v, want the site asking for time", je.limited, je.rejected)
	}
	if je := callErr(pool, typedStatus(502, "bad gateway")); je.limited || je.rejected {
		t.Fatalf("a typed 502 = limited %v rejected %v, want an ordinary failure", je.limited, je.rejected)
	}
}

// legacyBatchAPI 是没有 /status/batch 的老站点：批量接口按给定错误失败，单条
// 接口照常。
type legacyBatchAPI struct {
	*multiPageAPI
	batchErr    error
	singleCalls []int
}

func (f *legacyBatchAPI) BatchSetStatus(context.Context, []int, int) (int, error) {
	return 0, f.batchErr
}

func (f *legacyBatchAPI) SetStatus(ctx context.Context, id, status int) (bool, error) {
	f.singleCalls = append(f.singleCalls, id)
	return true, nil
}

// legacyPusher 是批量启停的基座（与 batchPusher 同形）：批量状态替身另有
// 自己的失败开关，不挤进 verifyAPI。
func legacyPusher(t *testing.T, api *legacyBatchAPI) *Pusher {
	t.Helper()
	pool := &connection.Pool{ID: 86, Name: "p86", QuotaPerUnit: 500000, API: api}
	set := connection.Fixed(pool)
	p := &Pusher{DB: refreshDB(t), Pools: func() *connection.Pools { return set },
		Budget: syncinfra.NewStrictBudget(200, time.Hour), Egress: syncinfra.NewEgressPool(nil)}
	p.ensureMaps()
	return p
}

// 批量启停撞上类型化的 404：这个站点关掉批量模式，这一批改走单条路径逐个
// 收口——与从前按文本认出「HTTP 404」时同一条路。
func TestATyped404TurnsBatchStatusOffForThePool(t *testing.T) {
	api := &legacyBatchAPI{multiPageAPI: &multiPageAPI{}, batchErr: typedStatus(404, "404 page not found")}
	p := legacyPusher(t, api)
	seedStatusJob(t, p, 40501, 501, 1)
	seedStatusJob(t, p, 40502, 502, 1)

	if !p.drainStatusBatch(context.Background()) {
		t.Fatal("the batch was not taken")
	}
	if !p.driver.Flag(86, "batchstatus") {
		t.Fatal("the pool still has batch status on: the next batch hits the 404 again")
	}
	if len(api.singleCalls) != 2 || api.singleCalls[0] != 501 || api.singleCalls[1] != 502 {
		t.Fatalf("single calls = %v, want both jobs taken down the single-channel path", api.singleCalls)
	}
	for _, id := range []int{40501, 40502} {
		if got := statusOf(t, p, id); got.dirty || got.snap != 2 {
			t.Fatalf("channel %d = %+v, want closed with the snapshot at 2", id, got)
		}
	}
}

// 404 以外的失败不是「站点没有这个接口」：批量模式留着，这一批退避重试。
func TestABatchFailureThatIsNotA404KeepsBatchStatusOn(t *testing.T) {
	api := &legacyBatchAPI{multiPageAPI: &multiPageAPI{}, batchErr: typedStatus(502, "bad gateway")}
	p := legacyPusher(t, api)
	seedStatusJob(t, p, 40501, 501, 1)
	seedStatusJob(t, p, 40502, 502, 1)

	if !p.drainStatusBatch(context.Background()) {
		t.Fatal("the batch was not taken")
	}
	if p.driver.Flag(86, "batchstatus") {
		t.Fatal("a 502 turned batch status off: it says the site is down, not that it lacks the endpoint")
	}
	if len(api.singleCalls) != 0 {
		t.Fatalf("single calls = %v, want none — the batch is retried as a batch", api.singleCalls)
	}
	for _, id := range []int{40501, 40502} {
		if got := statusOf(t, p, id); !got.dirty || got.due <= time.Now().Unix() {
			t.Fatalf("channel %d = %+v, want still dirty and put off for a retry", id, got)
		}
	}
}
