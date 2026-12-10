package service

import (
	"context"
	"sync"
	"testing"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/syncinfra"
)

// fakeKicker 是 PushKicker 的记录桩：计数按 (站点,规则) 累加（模拟 Redis
// INCRBY 的返回值），reset/kick 全记调用次数——Create 的分流触发逻辑全靠
// 它断言。
type fakeKicker struct {
	mu     sync.Mutex
	counts map[[2]int]int64
	resets map[[2]int]int
	kicks  []syncinfra.KeyPushPayload
}

func newFakeKicker() *fakeKicker {
	return &fakeKicker{counts: map[[2]int]int64{}, resets: map[[2]int]int{}}
}

func (f *fakeKicker) IncrPushBatch(_ context.Context, siteId, ruleId int, delta int64) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.counts[[2]int{siteId, ruleId}] += delta
	return f.counts[[2]int{siteId, ruleId}], nil
}

func (f *fakeKicker) ResetPushBatch(_ context.Context, siteId, ruleId int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.counts[[2]int{siteId, ruleId}] = 0
	f.resets[[2]int{siteId, ruleId}]++
	return nil
}

func (f *fakeKicker) EnqueueKeyPush(_ context.Context, p syncinfra.KeyPushPayload) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kicks = append(f.kicks, p)
	return nil
}

func (f *fakeKicker) kicksOf(siteId, ruleId int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.kicks {
		if p.SiteId == siteId && p.RuleId == ruleId {
			n++
		}
	}
	return n
}

func (f *fakeKicker) resetsOf(siteId, ruleId int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.resets[[2]int{siteId, ruleId}]
}

func (f *fakeKicker) countOf(siteId, ruleId int) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.counts[[2]int{siteId, ruleId}]
}

// ruleIdOf 查站点的规则行 id（一对站点×分类唯一）。
func ruleIdOf(t *testing.T, db *gorm.DB, siteId int) int {
	t.Helper()
	var rule models.SitePushRule
	if err := db.Where("site_id = ? AND channel_type = ?", siteId, "anthropic").
		Take(&rule).Error; err != nil {
		t.Fatalf("load rule: %v", err)
	}
	return rule.Id
}

// 分流计数按规则独立：命中即按「把」计数（与提交次数无关），到各自阈值
// 的那次 kick + 清零，不足阈值的攒着等（不 kick）。规则 A split=1（每把
// 到即冲），规则 B split=2（两把冲一次）——一把密钥同时命中两规则时各
// 计各的。
func TestCreateSplitsKickPerRule(t *testing.T) {
	fa := newFakeChannelSite(t)
	fb := newFakeChannelSite(t)
	db := keysDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	siteA := enabledSiteWithRule(t, db, fa.URL, "vip", 1, nil)
	siteB := enabledSiteWithRule(t, db, fb.URL, "vip", 2, nil)
	ruleA := ruleIdOf(t, db, siteA)
	ruleB := ruleIdOf(t, db, siteB)
	fake := newFakeKicker()
	svc := keysSvc(db)
	svc.kicker = fake

	// 一笔 3 把：A 计 3（≥1，kick 一次清零）；B 计 3（≥2，kick 一次清零）
	if _, err := svc.Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"},
		Mode: models.SupplyKeyModeBatch, Key: "sk-a\nsk-b\nsk-c", RequestID: "req-kick1",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if got := fake.kicksOf(siteA, ruleA); got != 1 {
		t.Fatalf("rule A(split=1) kicks = %d, want 1", got)
	}
	if got := fake.kicksOf(siteB, ruleB); got != 1 {
		t.Fatalf("rule B(split=2) kicks = %d, want 1（3 ≥ 2 到点即冲）", got)
	}
	if got := fake.resetsOf(siteB, ruleB); got != 1 {
		t.Fatalf("rule B resets = %d, want 1", got)
	}
	if got := fake.countOf(siteB, ruleB); got != 0 {
		t.Fatalf("rule B counter = %d, want 0（冲后清零）", got)
	}

	// 再一笔 1 把：A 再 kick；B 计 1 < 2，攒着等（不 kick）
	if _, err := svc.Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"},
		Mode: models.SupplyKeyModeSingle, Key: "sk-d", RequestID: "req-kick2",
	}); err != nil {
		t.Fatalf("second upload: %v", err)
	}
	if got := fake.kicksOf(siteA, ruleA); got != 2 {
		t.Fatalf("rule A kicks = %d, want 2（每把到即冲）", got)
	}
	if got := fake.kicksOf(siteB, ruleB); got != 1 {
		t.Fatalf("rule B kicks = %d, want 1（第 4 把攒着等，不 kick）", got)
	}
	if got := fake.countOf(siteB, ruleB); got != 1 {
		t.Fatalf("rule B counter = %d, want 1（攒着）", got)
	}
}

// 计数/投递全失败（Redis 故障）不报错不拦提交——sweep 兜底，只慢不丢。
func TestCreateKickErrorsAreNonFatal(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)
	svc := keysSvc(db)
	svc.kicker = errKicker{}

	res, err := svc.Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"},
		Mode: models.SupplyKeyModeSingle, Key: "sk-a", RequestID: "req-kick-err",
	})
	if err != nil {
		t.Fatalf("upload failed on kicker errors: %v", err)
	}
	if res.KeyCount != 1 || res.Tasks != 1 {
		t.Fatalf("receipt = keys %d tasks %d, want 1/1", res.KeyCount, res.Tasks)
	}
}

// errKicker 全部调用报错（模拟 Redis 宕机）。
type errKicker struct{}

func (errKicker) IncrPushBatch(context.Context, int, int, int64) (int64, error) {
	return 0, errKickerDown
}
func (errKicker) ResetPushBatch(context.Context, int, int) error { return errKickerDown }
func (errKicker) EnqueueKeyPush(context.Context, syncinfra.KeyPushPayload) error {
	return errKickerDown
}

type kickerError struct{}

func (kickerError) Error() string { return "redis down" }

var errKickerDown error = kickerError{}
