package channels

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-team/go-admin-core/v2/sdk"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// 失联渠道的对账口径（LostChannels / remoteStatusExpr）：
//   - 批次 status ≠ 渠道 want → 失联（先改主表、子表未级联的窗口）；
//   - 远端实际（快照优先）≠ 渠道 want → 失联；**new-api 的 3 = 自动禁用，
//     语义是「关」**——want=2 + cached=3 不是失联（P1 修复的回归保护）；
//   - 投放脏标志（未送达）→ 失联；
//   - limit 封顶：超出部分 truncated 标记，不整页打满。
//
// LostChannels 读 runtime.Orm()：测试用 sdk.Runtime.SetDbByTenant 注入内存库。
var lostDBRun atomic.Int64

func TestLostChannels(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), lostDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sdk.Runtime.SetDbByTenant("*", db)
	defer func() { sdk.Runtime.SetDbByTenant("*", nil) }()

	if err := db.Create(&models.Supply{Id: 31, Label: "批次31", Type: 1, Status: 2}).Error; err != nil {
		t.Fatalf("seed supply: %v", err)
	}
	seed := func(id int, want, cached int) {
		t.Helper()
		w, c := want, cached
		ch := models.Channel{Id: id, OwnerUserId: 1, SupplyId: &([]int{31})[0], WantStatus: w, CachedStatus: &c}
		if cached < 0 { // -1 = 不带快照（从未探测）
			ch.CachedStatus = nil
		}
		if err := db.Create(&ch).Error; err != nil {
			t.Fatalf("seed channel %d: %v", id, err)
		}
		if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0 WHERE id = ?", id).Error; err != nil {
			t.Fatalf("fix deleted_at %d: %v", id, err)
		}
	}
	seed(501, 2, -1) // 意图停用、无快照 → 兜底到 want → 收敛，不失联
	seed(502, 1, 1)  // 批次=2、意图=1 → 失联（批次窗口）
	seed(503, 2, 3)  // 自动禁用(3) 语义=关 → 与意图停用对齐，不失联（P1 修复）
	seed(504, 2, 2)  // 状态全对齐，但投放脏标志 → 失联（未送达）
	if err := db.Create(&models.ChannelPlacement{ChannelId: 504, PoolId: 1, State: "created", StatusDirty: true}).Error; err != nil {
		t.Fatalf("seed placement: %v", err)
	}
	if err := db.Exec("UPDATE nasub_channel_placement SET deleted_at = 0").Error; err != nil {
		t.Fatalf("fix placement deleted_at: %v", err)
	}

	svc := Service{}
	lost, truncated, err := svc.LostChannels(context.Background(), Caller{AllData: true}, 200)
	if err != nil {
		t.Fatalf("LostChannels: %v", err)
	}
	if truncated {
		t.Fatalf("未超封顶不应 truncated")
	}
	got := map[int]LostChannel{}
	for _, r := range lost {
		got[r.ChannelID] = r
	}
	if len(lost) != 2 {
		t.Fatalf("应恰有 2 条失联（502 批次窗口 + 504 未送达）, 得 %d: %+v", len(lost), lost)
	}
	if _, ok := got[502]; !ok {
		t.Fatalf("批次≠意图的 502 应在失联列表")
	}
	if _, ok := got[504]; !ok {
		t.Fatalf("有脏标志的 504 应在失联列表")
	}
	if r := got[502]; r.RemoteStatus != 1 || r.SupplyStatus != 2 || r.WantStatus != 1 {
		t.Fatalf("502 三态口径不对: %+v", r)
	}
	if _, ok := got[501]; ok {
		t.Fatalf("501 已收敛不应失联")
	}
	if _, ok := got[503]; ok {
		t.Fatalf("503（want=2/cached=3 自动禁用）不应失联——P1 修复的回归保护")
	}

	// 封顶：limit=1 → 只回 1 条 + truncated
	lost, truncated, err = svc.LostChannels(context.Background(), Caller{AllData: true}, 1)
	if err != nil {
		t.Fatalf("LostChannels(limit=1): %v", err)
	}
	if len(lost) != 1 || !truncated {
		t.Fatalf("limit=1 应返回 1 条且 truncated, 得 %d 条 truncated=%v", len(lost), truncated)
	}
}

// ListSupplies.LostOnly：批次视图的失联过滤——与 LostChannels 同一把尺子，
// 只是收敛到批次（EXISTS）：有失联渠道的批次入选，全收敛的批次不出现。
func TestListSuppliesLostOnly(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), lostDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	// 已结现算读 nasub_settle_bill（读失败会留日志）：把表带上。
	if err := db.AutoMigrate(&models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}, &models.SettleBill{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sdk.Runtime.SetDbByTenant("*", db)
	defer func() { sdk.Runtime.SetDbByTenant("*", nil) }()

	// 批次31：带一条批次≠意图的失联渠道（502）；批次32：全收敛，不得入选
	if err := db.Create(&models.Supply{Id: 31, Label: "失联批次", Type: 1, Status: 2}).Error; err != nil {
		t.Fatalf("seed supply 31: %v", err)
	}
	if err := db.Create(&models.Supply{Id: 32, Label: "正常批次", Type: 1, Status: 2}).Error; err != nil {
		t.Fatalf("seed supply 32: %v", err)
	}
	seed := func(id, supplyID, want, cached int) {
		t.Helper()
		ch := models.Channel{Id: id, OwnerUserId: 1, SupplyId: &supplyID, WantStatus: want}
		if cached >= 0 {
			ch.CachedStatus = &cached
		}
		if err := db.Create(&ch).Error; err != nil {
			t.Fatalf("seed channel %d: %v", id, err)
		}
		if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0 WHERE id = ?", id).Error; err != nil {
			t.Fatalf("fix deleted_at %d: %v", id, err)
		}
	}
	seed(502, 31, 1, -1) // 批次31=2、意图=1 → 失联
	seed(503, 31, 1, 2)  // 远端漂移（快照=2、意图=1）→ 失联；回归：失联条件
	// 必须整体带括号——裸 OR 优先级低于 AND，这条漂移行的分支会逃出
	// EXISTS 的渠道关联，把任何全收敛批次（32）也判成失联。
	seed(505, 32, 2, -1) // 全对齐（无快照兜底到 want）→ 不失联

	svc := Service{}
	list, count, err := svc.ListSupplies(context.Background(), Caller{AllData: true}, SuppliesQuery{LostOnly: true})
	if err != nil {
		t.Fatalf("ListSupplies(LostOnly): %v", err)
	}
	if count != 1 || len(list) != 1 || list[0].ID != 31 {
		t.Fatalf("LostOnly 应只回批次31, 得 count=%d list=%+v", count, list)
	}
	// 不带过滤：两个批次都在
	_, count, err = svc.ListSupplies(context.Background(), Caller{AllData: true}, SuppliesQuery{})
	if err != nil {
		t.Fatalf("ListSupplies: %v", err)
	}
	if count != 2 {
		t.Fatalf("不带过滤应回 2 个批次, 得 %d", count)
	}
}

// 失联来源列：push_pending（我方推送未送达）/ external（站点带外改动，附
// 操作人）/ auto_disabled（原始快照 3）/ batch_diverged（主表 ≠ 渠道 want，
// 如单渠道启停的合法分叉）。
func TestLostChannelsSourceColumn(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), lostDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sdk.Runtime.SetDbByTenant("*", db)
	defer func() { sdk.Runtime.SetDbByTenant("*", nil) }()

	if err := db.Create(&models.Supply{Id: 41, Label: "批次41", Type: 1, Status: 1}).Error; err != nil {
		t.Fatalf("seed supply: %v", err)
	}
	seed := func(id, want, cached int) {
		t.Helper()
		w, c := want, cached
		ch := models.Channel{Id: id, OwnerUserId: 1, SupplyId: &([]int{41})[0], WantStatus: w, CachedStatus: &c}
		if c < 0 {
			ch.CachedStatus = nil
		}
		if err := db.Create(&ch).Error; err != nil {
			t.Fatalf("seed channel %d: %v", id, err)
		}
		if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0 WHERE id = ?", id).Error; err != nil {
			t.Fatalf("fix deleted_at %d: %v", id, err)
		}
	}
	seed(601, 1, 2) // 漂移 + 投放脏 → push_pending
	seed(602, 1, 2) // 漂移 + 干净投放 + 外部归因 → external
	seed(603, 1, 3) // 站点自动禁用(3) → auto_disabled
	seed(604, 2, 2) // 全对齐但批次=1 ≠ want=2 → batch_diverged
	pl := []models.ChannelPlacement{
		{ChannelId: 601, PoolId: 1, State: "created", StatusDirty: true},
		{ChannelId: 602, PoolId: 1, State: "created", ExternalNote: `{"actor":"ops-alice","action":"channel.status_update","at":1700000000}`},
	}
	for i := range pl {
		if err := db.Create(&pl[i]).Error; err != nil {
			t.Fatalf("seed placement: %v", err)
		}
	}
	if err := db.Exec("UPDATE nasub_channel_placement SET deleted_at = 0").Error; err != nil {
		t.Fatalf("fix placement deleted_at: %v", err)
	}

	svc := Service{}
	lost, _, err := svc.LostChannels(context.Background(), Caller{AllData: true}, 200)
	if err != nil {
		t.Fatalf("LostChannels: %v", err)
	}
	got := map[int]LostChannel{}
	for _, r := range lost {
		got[r.ChannelID] = r
	}
	for id, want := range map[int]string{
		601: "push_pending",
		602: "external",
		603: "auto_disabled",
		604: "batch_diverged",
	} {
		r, ok := got[id]
		if !ok {
			t.Fatalf("渠道 %d 应在失联列表里", id)
		}
		if r.LostSource != want {
			t.Fatalf("渠道 %d 来源 = %q, want %q", id, r.LostSource, want)
		}
	}
	if got[602].ExternalBy != "ops-alice" || got[602].ExternalWhat != "channel.status_update" || got[602].ExternalAt != 1700000000 {
		t.Fatalf("external 行应带操作人/动作/时间, 得 %+v", got[602])
	}
}

// 失联裁决动作：采纳站点现状（want=快照实值、旗与归因清空）/ 重申意图
// （want 不动、投放重新置脏）；无快照时采纳拒绝。
func TestAdoptRemoteAndReassertStatus(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), lostDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}, &models.AuditLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sdk.Runtime.SetDbByTenant("*", db)
	defer func() { sdk.Runtime.SetDbByTenant("*", nil) }()

	if err := db.Create(&models.Supply{Id: 42, Label: "批次42", Type: 1, Status: 1}).Error; err != nil {
		t.Fatalf("seed supply: %v", err)
	}
	cached := 2
	if err := db.Create(&models.Channel{Id: 611, OwnerUserId: 1, SupplyId: &([]int{42})[0], WantStatus: 1, CachedStatus: &cached}).Error; err != nil {
		t.Fatalf("seed channel 611: %v", err)
	}
	if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0 WHERE id = 611").Error; err != nil {
		t.Fatalf("fix deleted_at: %v", err)
	}
	if err := db.Create(&models.ChannelPlacement{ChannelId: 611, PoolId: 1, State: "created", StatusDirty: true,
		ExternalNote: `{"actor":"ops-alice","action":"channel.status_update","at":100}`}).Error; err != nil {
		t.Fatalf("seed placement: %v", err)
	}
	if err := db.Exec("UPDATE nasub_channel_placement SET deleted_at = 0").Error; err != nil {
		t.Fatalf("fix placement deleted_at: %v", err)
	}
	svc := Service{}

	if err := svc.AdoptRemote(context.Background(), Caller{AllData: true}, 611, 1, "tester"); err != nil {
		t.Fatalf("AdoptRemote: %v", err)
	}
	var ch models.Channel
	if err := db.First(&ch, "id = ?", 611).Error; err != nil {
		t.Fatalf("reload channel: %v", err)
	}
	if ch.WantStatus != 2 {
		t.Fatalf("采纳后 want 应为快照实值 2, 得 %d", ch.WantStatus)
	}
	var pl models.ChannelPlacement
	if err := db.Where("channel_id = ?", 611).First(&pl).Error; err != nil {
		t.Fatalf("reload placement: %v", err)
	}
	if pl.StatusDirty || pl.ExternalNote != "" {
		t.Fatalf("采纳后旗与归因应清空, 得 dirty=%v note=%q", pl.StatusDirty, pl.ExternalNote)
	}

	if err := svc.ReassertStatus(context.Background(), Caller{AllData: true}, 611, 1, "tester"); err != nil {
		t.Fatalf("ReassertStatus: %v", err)
	}
	if err := db.Where("channel_id = ?", 611).First(&pl).Error; err != nil {
		t.Fatalf("reload placement: %v", err)
	}
	if !pl.StatusDirty {
		t.Fatalf("重申后投放应重新置脏")
	}

	// 无快照：没有事实可采纳
	if err := db.Create(&models.Channel{Id: 612, OwnerUserId: 1, SupplyId: &([]int{42})[0], WantStatus: 1}).Error; err != nil {
		t.Fatalf("seed channel 612: %v", err)
	}
	if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0 WHERE id = 612").Error; err != nil {
		t.Fatalf("fix deleted_at 612: %v", err)
	}
	err = svc.AdoptRemote(context.Background(), Caller{AllData: true}, 612, 1, "tester")
	if err == nil || !contains(err.Error(), "无法采纳") {
		t.Fatalf("无快照的采纳应拒绝, 得 %v", err)
	}

	// 快照 3（站点自动禁用）可采纳，归一化成 want=2——自动禁用就是站点在说
	// 「关」，不归一化的话这类渠道永远无法被采纳，只能 reassert（把站点刚判
	// 死的渠道重新推开，回头又被禁）。
	cached3 := 3
	if err := db.Create(&models.Channel{Id: 613, OwnerUserId: 1, SupplyId: &([]int{42})[0], WantStatus: 1, CachedStatus: &cached3}).Error; err != nil {
		t.Fatalf("seed channel 613: %v", err)
	}
	if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0 WHERE id = 613").Error; err != nil {
		t.Fatalf("fix deleted_at 613: %v", err)
	}
	if err := svc.AdoptRemote(context.Background(), Caller{AllData: true}, 613, 1, "tester"); err != nil {
		t.Fatalf("自动禁用(3)的采纳应成功归一化为停用, 得 %v", err)
	}
	var ch613 models.Channel
	if err := db.First(&ch613, "id = ?", 613).Error; err != nil {
		t.Fatalf("reload channel 613: %v", err)
	}
	if ch613.WantStatus != 2 {
		t.Fatalf("快照 3 采纳后 want 应归一化为 2, 得 %d", ch613.WantStatus)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}

// 归因 JSON 损坏只降级不报错：来源退为 unknown，页面不炸。
func TestParseExternalNoteMalformed(t *testing.T) {
	if a, w, at := parseExternalNote("not json"); a != "" || w != "" || at != 0 {
		t.Fatalf("坏 JSON 应读空, 得 (%q,%q,%d)", a, w, at)
	}
	if a, _, at := parseExternalNote(`{"actor":"a","action":"x","at":7}`); a != "a" || at != 7 {
		t.Fatalf("正常 JSON 读错, 得 (%q,%d)", a, at)
	}
}

// 来源列的优先级与兜底：推送未送达 > 站点带外改动 > 自动禁用 > 批次分歧
// > 来源不明；gone（无投放行）不算推送问题。
func TestLostSourceOfPriorityAndUnknown(t *testing.T) {
	dirty := models.ChannelPlacement{State: "created", StatusDirty: true, ExternalNote: `{"actor":"a","action":"x","at":1}`}
	if s, _, _, _ := lostSourceOf([]models.ChannelPlacement{dirty}, ptrInt(2), 1, 1); s != "push_pending" {
		t.Fatalf("脏旗优先于外部归因, 得 %q", s)
	}
	ext := models.ChannelPlacement{State: "created", ExternalNote: `{"actor":"a","action":"x","at":1}`}
	if s, by, w, at := lostSourceOf([]models.ChannelPlacement{ext}, ptrInt(2), 1, 1); s != "external" || by != "a" || w != "x" || at != 1 {
		t.Fatalf("干净旗+归因 = external, 得 (%q,%q,%q,%d)", s, by, w, at)
	}
	if s, _, _, _ := lostSourceOf(nil, ptrInt(3), 1, 1); s != "auto_disabled" {
		t.Fatalf("原始快照 3 = auto_disabled, 得 %q", s)
	}
	if s, _, _, _ := lostSourceOf(nil, ptrInt(2), 1, 2); s != "batch_diverged" {
		t.Fatalf("主表≠want = batch_diverged, 得 %q", s)
	}
	if s, _, _, _ := lostSourceOf(nil, ptrInt(2), 2, 2); s != "unknown" {
		t.Fatalf("无可判据 = unknown, 得 %q", s)
	}
}

func ptrInt(v int) *int { return &v }
