package worker

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hibiken/asynq"

	"go-admin/app/nasub/service/syncinfra"
)

// kickRecorder 记录 handler 的分发目标（坏载荷断言零分发的探针）。
type kickRecorder struct {
	calls []syncinfra.KeyPushPayload
}

func (r *kickRecorder) ProcessGroup(_ context.Context, siteId, ruleId int) {
	r.calls = append(r.calls, syncinfra.KeyPushPayload{SiteId: siteId, RuleId: ruleId})
}

// 坏载荷直接丢弃：返回 nil（不进 asynq 重试/归档），分发目标一次都不被打
// ——kick 只是加速器，坏消息不值得处理，sweep 会兜底。
func TestKeyPushTaskHandlerDropsBadPayload(t *testing.T) {
	rec := &kickRecorder{}
	h := keyPushTaskHandler(rec)
	err := h(context.Background(), asynq.NewTask(syncinfra.TaskKeyPush, []byte("{not json")))
	if err != nil {
		t.Fatalf("bad payload handler err = %v, want nil（丢弃不重试）", err)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("bad payload dispatched %d times, want 0", len(rec.calls))
	}
	// 空载荷同样丢弃
	if err := h(context.Background(), asynq.NewTask(syncinfra.TaskKeyPush, nil)); err != nil {
		t.Fatalf("empty payload handler err = %v, want nil", err)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("empty payload dispatched %d times, want 0", len(rec.calls))
	}
}

// 好载荷分发到对应 (站点, 规则) 分组，且恒返回 nil（handler 不借 asynq
// 的重试——重试节奏归 DB 退避列）。
func TestKeyPushTaskHandlerDispatchesToProcessGroup(t *testing.T) {
	rec := &kickRecorder{}
	h := keyPushTaskHandler(rec)
	payload, err := json.Marshal(syncinfra.KeyPushPayload{SiteId: 3, RuleId: 7})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if err := h(context.Background(), asynq.NewTask(syncinfra.TaskKeyPush, payload)); err != nil {
		t.Fatalf("handler err = %v, want nil", err)
	}
	if len(rec.calls) != 1 || rec.calls[0].SiteId != 3 || rec.calls[0].RuleId != 7 {
		t.Fatalf("dispatched = %+v, want [{3 7}]", rec.calls)
	}
	// 重复投递（asynq at-least-once）照样逐次分发：认领幂等，没欠账的组空转一拍
	if err := h(context.Background(), asynq.NewTask(syncinfra.TaskKeyPush, payload)); err != nil {
		t.Fatalf("redelivery handler err = %v, want nil", err)
	}
	if len(rec.calls) != 2 {
		t.Fatalf("calls after redelivery = %d, want 2", len(rec.calls))
	}
}
