package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// 提交级渠道测试（异步两段式）：start 立即回骨架、同提交在途复用任务号、
// 挑冻结名单最多的建成行测一次（空 model=站点自选）、轮询到 done 出成败；
// portal/admin 各自的可见域与任务号归属互不越界。
func TestKeySubmitTestAsync(t *testing.T) {
	f := newFakeChannelSite(t)
	db := lifecycleDB(t)
	seedFamily(t, db)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)

	s := keySvcOf(db)
	ctx := context.Background()

	// 提交 A：两把钥 → 两行建成渠道；id 大的冻结名单更多——应挑中它
	if _, err := s.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b", RequestID: "req-a",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)
	var subs []models.SupplyKeyChannel
	if err := db.Order("id ASC").Find(&subs).Error; err != nil {
		t.Fatalf("load subs: %v", err)
	}
	if len(subs) < 2 {
		t.Fatalf("want 2 channel rows, got %d", len(subs))
	}
	db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[0].Id).Update("models", `["claude-opus-4-5"]`)
	db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[1].Id).Update("models", `["claude-opus-4-5","claude-opus-4-5"]`)
	var keyRow models.SupplyKey
	if err := db.First(&keyRow, "id = ?", subs[0].SupplyKeyId).Error; err != nil {
		t.Fatalf("load key: %v", err)
	}
	submitA := keyRow.SubmitId

	// 提交 B：未建成（pending）——无建成行不可测
	if _, err := s.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle,
		Key: "sk-z", RequestID: "req-b",
	}); err != nil {
		t.Fatalf("upload b: %v", err)
	}
	var keyB models.SupplyKey
	if err := db.First(&keyB, "submit_id = ?", "req-b").Error; err != nil {
		t.Fatalf("load key b: %v", err)
	}
	submitB := keyB.SubmitId

	// start：立即回骨架（请求不等测试）；应答挂起 500ms 留出在途窗口
	f.mu.Lock()
	f.testDelay = 500 * time.Millisecond
	f.mu.Unlock()
	rep, err := s.AdminStartSubmitTest(ctx, submitA)
	if err != nil || rep.Done || rep.TestId == "" {
		t.Fatalf("start: rep=%+v err=%v", rep, err)
	}
	// 在途重复 start：复用同一任务号，不叠加真实调用
	if rep2, err := s.AdminStartSubmitTest(ctx, submitA); err != nil || rep2.TestId != rep.TestId {
		t.Fatalf("restart reused: rep2=%+v err=%v", rep2, err)
	}
	// 轮询到 done：全绿（fake 应答「测试通过」）
	var final *dto.SubmitTestReport
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if final, err = s.AdminSubmitTestStatus(ctx, submitA, rep.TestId); err != nil {
			t.Fatalf("poll: %v", err)
		}
		if final.Done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if final == nil || !final.Done || !final.Ok || final.Msg != "测试通过" {
		t.Fatalf("final = %+v", final)
	}
	// 弹窗展示件：目标=站点名（脱敏钥在盒在场时拼上），耗时=站点报回的 time
	if !strings.Contains(final.Target, "密钥站-") {
		t.Fatalf("target = %q, want site name", final.Target)
	}
	if final.Seconds != 1.2 {
		t.Fatalf("seconds = %v, want 1.2", final.Seconds)
	}
	// 空 model = 站点自选（不带 model 查询参数）；挑中名单最多的行（id 大者）
	f.mu.Lock()
	tm, tc := f.testModel, f.testChannelId
	f.mu.Unlock()
	if tm != "" {
		t.Fatalf("test model = %q, want empty", tm)
	}
	if tc != *subs[1].NewapiChannelId {
		t.Fatalf("picked channel %d, want %d", tc, *subs[1].NewapiChannelId)
	}

	// 站点判失败是结果不是错误：新一轮 start 出 done + ok=false 带站点理由
	f.mu.Lock()
	f.testFail = true
	f.mu.Unlock()
	rep3, err := s.AdminStartSubmitTest(ctx, submitA)
	if err != nil || rep3.TestId == rep.TestId {
		t.Fatalf("restart after done: rep3=%+v err=%v", rep3, err)
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if final, err = s.AdminSubmitTestStatus(ctx, submitA, rep3.TestId); err != nil {
			t.Fatalf("poll fail case: %v", err)
		}
		if final.Done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !final.Done || final.Ok || !strings.Contains(final.Msg, "无可用渠道") {
		t.Fatalf("fail case final = %+v", final)
	}
	f.mu.Lock()
	f.testFail = false
	f.mu.Unlock()

	// 无建成行的提交不可测
	if _, err := s.AdminStartSubmitTest(ctx, submitB); err == nil ||
		!strings.Contains(err.Error(), "没有已建成") {
		t.Fatalf("pending-only submit: err = %v", err)
	}

	// portal 家族口径：外家族（9）进不来（挑行即拒，在途任务也复用不到）；
	// 本家族（7）可发起
	f.mu.Lock()
	f.testDelay = 0
	f.mu.Unlock()
	if _, err := s.PortalStartSubmitTest(ctx, 9, submitA); err == nil ||
		!strings.Contains(err.Error(), "没有已建成") {
		t.Fatalf("portal start by stranger: err = %v", err)
	}
	if _, err := s.PortalStartSubmitTest(ctx, 7, submitA); err != nil {
		t.Fatalf("portal start by owner: %v", err)
	}

	// 任务号归属：跨提交、跨 scope 都不可窥探
	if _, err := s.AdminSubmitTestStatus(ctx, submitB, rep.TestId); err == nil {
		t.Fatal("cross-submit testId should be rejected")
	}
	if _, err := s.PortalSubmitTestStatus(ctx, submitA, rep.TestId); err == nil {
		t.Fatal("cross-scope testId should be rejected")
	}
	if _, err := s.AdminSubmitTestStatus(ctx, submitA, "no-such-id"); err == nil {
		t.Fatal("bogus testId should be rejected")
	}
}
