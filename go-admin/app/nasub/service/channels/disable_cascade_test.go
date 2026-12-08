package channels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/secret"
	commonmodels "go-admin/common/models"
)

// 停用分组/模板的影响面预览与确认后级联停用（决策点 D1 的 C 方案）：
//   - 预览只数「仍在跑」的渠道——远端启用、且站点上还挂着这条渠道；已被
//     停掉的、创建失败/被站点删光的、别的分组的、软删的都不算；
//   - 分组的范围是「模板绑定集合里含它的全部模板」——精确包含，30 不算 3；
//   - 级联停用走 CAP 意图先行：want 与投放脏标志一次落库，worker 收敛站点；
//     不在跑的渠道一根手指都不碰；审计留下操作人、对象与数量；
//   - 没有在跑的渠道时什么都不做，也不留「停了 0 条」的审计。

func seedCascade(t *testing.T) *gorm.DB {
	t.Helper()
	db := syncSupplyDB(t)
	if err := db.AutoMigrate(&models.ChannelGroup{}, &models.Template{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for _, g := range []models.ChannelGroup{
		{Model: commonmodels.Model{Id: 3}, Name: "g3", ChannelType: 1, Enabled: true},
		{Model: commonmodels.Model{Id: 9}, Name: "g9-no-templates", ChannelType: 1, Enabled: true},
	} {
		if err := db.Create(&g).Error; err != nil {
			t.Fatalf("seed group %d: %v", g.Id, err)
		}
	}
	for id, groups := range map[int]string{11: "3", 12: "3, 5", 13: "5", 14: "30"} {
		if err := db.Create(&models.Template{Model: commonmodels.Model{Id: id}, Name: fmt.Sprintf("t%d", id),
			ChannelType: 1, GroupIds: groups, Enabled: true}).Error; err != nil {
			t.Fatalf("seed template %d: %v", id, err)
		}
	}
	seedSyncSupply(t, db, 100, 1)
	one := 1
	ch := func(id, tpl, owner, want int, cached *int) {
		t.Helper()
		sid := 100
		if err := db.Create(&models.Channel{Id: id, SupplyId: &sid, TemplateId: &tpl, OwnerUserId: owner,
			WantStatus: want, CachedStatus: cached}).Error; err != nil {
			t.Fatalf("seed channel %d: %v", id, err)
		}
	}
	ch(1, 11, 7, 1, &one) // 在跑：远端启用，站点上有行
	ch(2, 12, 8, 1, nil)  // 在跑：从未探测，按意图；投放还没读过
	ch(3, 11, 7, 1, &one) // 站点已删（读过、缓存行落空）：不在跑
	ch(4, 11, 7, 2, nil)  // 已停用
	ch(5, 13, 7, 1, &one) // 别的分组（模板只绑 5）
	ch(7, 14, 7, 1, &one) // 模板绑的是 30，不是 3
	ch(8, 11, 9, 1, &one) // 软删渠道
	if err := db.Exec("UPDATE nasub_channel SET deleted_at = 1 WHERE id = 8").Error; err != nil {
		t.Fatalf("soft delete channel 8: %v", err)
	}
	for _, p := range []models.ChannelPlacement{
		{ChannelId: 1, PoolId: 7, State: "created", StateAt: 1000, StateJson: json.RawMessage(`{"id":1,"status":1}`)},
		{ChannelId: 2, PoolId: 8, State: "created"},
		{ChannelId: 3, PoolId: 7, State: "created", StateAt: 1000},
		{ChannelId: 5, PoolId: 7, State: "created", StateAt: 1000, StateJson: json.RawMessage(`{"id":5,"status":1}`)},
		{ChannelId: 7, PoolId: 7, State: "created", StateAt: 1000, StateJson: json.RawMessage(`{"id":7,"status":1}`)},
	} {
		if err := db.Create(&p).Error; err != nil {
			t.Fatalf("seed placement %d: %v", p.ChannelId, err)
		}
	}
	return db
}

func TestDisableImpactCountsOnlyTheChannelsStillRunning(t *testing.T) {
	db := seedCascade(t)
	ctx := context.Background()

	got, err := DisableImpactOf(ctx, db, DisableScope{GroupID: 3})
	if err != nil {
		t.Fatalf("group impact: %v", err)
	}
	// 渠道 1、2 在跑（模板 11 与 12 绑了分组 3）；3 站点已删、4 已停用、5 是
	// 别的分组、7 的模板绑的是 30、8 软删——都不算
	if want := (DisableImpact{Channels: 2, Pools: 2, Supplies: 1, Owners: 2}); got != want {
		t.Fatalf("group impact = %+v; want %+v", got, want)
	}
	got, err = DisableImpactOf(ctx, db, DisableScope{TemplateID: 11})
	if err != nil {
		t.Fatalf("template impact: %v", err)
	}
	if want := (DisableImpact{Channels: 1, Pools: 1, Supplies: 1, Owners: 1}); got != want {
		t.Fatalf("template impact = %+v; want %+v", got, want)
	}
	// 分组在、没有模板绑它：没有可牵动的东西，不是 404
	if got, err = DisableImpactOf(ctx, db, DisableScope{GroupID: 9}); err != nil || got != (DisableImpact{}) {
		t.Fatalf("an unbound group = %+v, %v; want all zero", got, err)
	}
	for _, scope := range []DisableScope{{GroupID: 999}, {TemplateID: 999}} {
		if _, err = DisableImpactOf(ctx, db, scope); !isStatus(err, 404) {
			t.Fatalf("scope %+v gone = %v; want 404", scope, err)
		}
	}
	for _, tc := range []struct {
		kind string
		id   int
	}{{"pool", 3}, {"group", 0}, {"", 3}, {"template", -1}} {
		if _, err := DisableScopeOf(tc.kind, tc.id); !errors.Is(err, ErrBadDisableScope) {
			t.Fatalf("DisableScopeOf(%q, %d) = %v; want ErrBadDisableScope", tc.kind, tc.id, err)
		}
	}
	if _, err := DisableImpactOf(ctx, nil, DisableScope{GroupID: 3}); err == nil {
		t.Fatal("no database = no error")
	}
}

func TestDisableCascadeStopsWhatRunsAndTouchesNothingElse(t *testing.T) {
	db := seedCascade(t)
	ctx := context.Background()

	before := time.Now().Unix()
	done, err := DisableCascade(ctx, db, DisableScope{GroupID: 3}, 7, "admin")
	if err != nil {
		t.Fatalf("cascade: %v", err)
	}
	if want := (DisableDone{Channels: 2, Pools: 2, Supplies: 1}); done != want {
		t.Fatalf("done = %+v; want %+v", done, want)
	}
	wants := map[int]int{}
	var chans []models.Channel
	if err := db.Where("deleted_at = 0").Find(&chans).Error; err != nil {
		t.Fatalf("read channels: %v", err)
	}
	for _, c := range chans {
		wants[c.Id] = c.WantStatus
	}
	// 在跑的 1、2 落成停用意图；站点已删的 3、已停的 4、别的分组的 5、7 原样
	if got, want := fmt.Sprint(wants), "map[1:2 2:2 3:1 4:2 5:1 7:1]"; got != want {
		t.Fatalf("want_status by channel = %s; want %s", got, want)
	}
	var dirty []models.ChannelPlacement
	if err := db.Where("status_dirty = 1").Find(&dirty).Error; err != nil {
		t.Fatalf("read dirty: %v", err)
	}
	if len(dirty) != 2 {
		t.Fatalf("dirty placements = %+v; want exactly channels 1 and 2", dirty)
	}
	for _, p := range dirty {
		if p.NextAttemptAt < before || p.NextAttemptAt > time.Now().Unix() {
			t.Fatalf("placement %d is due at %d, want now (the worker picks it up at once)", p.ChannelId, p.NextAttemptAt)
		}
	}
	// 批次主表：快照还是「启用」，实况没翻，批次不翻（等 worker 把站点停掉）
	if got := supplyStatus(t, db, 100); got != 1 {
		t.Fatalf("batch status = %d; want still 1 until the sites are stopped", got)
	}
	var entry models.AuditLog
	if err := db.Where("action = ?", "channel.disable_cascade").First(&entry).Error; err != nil {
		t.Fatalf("audit: %v", err)
	}
	if entry.ActorId != 7 || entry.ActorName != "admin" || entry.TargetType != "channel_group" || entry.TargetId != "3" {
		t.Fatalf("audit row = %+v", entry)
	}
	var detail struct {
		Channels, Pools, Supplies int
	}
	if err := json.Unmarshal([]byte(entry.Detail), &detail); err != nil ||
		detail.Channels != 2 || detail.Pools != 2 || detail.Supplies != 1 {
		t.Fatalf("audit detail = %s (%v); want channels 2 pools 2 supplies 1", entry.Detail, err)
	}

	// worker 把站点停掉、快照落下之后再来一次：没有在跑的渠道，什么都不做，
	// 审计不翻倍。
	if err := db.Model(&models.Channel{}).Where("id IN ?", []int{1, 2}).Update("cached_status", 2).Error; err != nil {
		t.Fatalf("stage the delivery: %v", err)
	}
	done, err = DisableCascade(ctx, db, DisableScope{GroupID: 3}, 7, "admin")
	if err != nil || done != (DisableDone{}) {
		t.Fatalf("cascade again = %+v, %v; want nothing to do", done, err)
	}
	var n int64
	db.Model(&models.AuditLog{}).Where("action = ?", "channel.disable_cascade").Count(&n)
	if n != 1 {
		t.Fatalf("audit rows = %d, want the single real cascade", n)
	}
}

// 登录凭据接入的站点会拒绝自助停用：预览把这部分单列出来（级联到那里会被
// 顶回来），停用本身照常落全部在跑渠道的意图。
func TestDisableImpactNamesTheSitesThatWouldRefuse(t *testing.T) {
	db := seedCascade(t)
	old := loginModePools
	loginModePools = func(context.Context, *gorm.DB, *secret.Box) map[int64]bool { return map[int64]bool{7: true} }
	t.Cleanup(func() { loginModePools = old })

	got, err := DisableImpactOf(context.Background(), db, DisableScope{GroupID: 3})
	if err != nil {
		t.Fatalf("impact: %v", err)
	}
	// 站点 7 上的在跑渠道只有 1（2 在站点 8）
	if got.Channels != 2 || got.Managed != 1 {
		t.Fatalf("impact = %+v; want 2 running, 1 of them on a site that refuses", got)
	}
}

// 一次提交里的渠道再多也分批装进 IN 列表：每一条都落下意图。
func TestCommitWantStatusesCarriesMoreChannelsThanOneStatementCanHold(t *testing.T) {
	db := syncSupplyDB(t)
	const n = intentChunk*2 + 7
	ids := make([]int, 0, n)
	for i := 1; i <= n; i++ {
		if err := db.Create(&models.Channel{Id: i, OwnerUserId: 1, WantStatus: 1}).Error; err != nil {
			t.Fatalf("seed channel %d: %v", i, err)
		}
		ids = append(ids, i)
	}
	if err := CommitWantStatuses(context.Background(), db, ids, 2); err != nil {
		t.Fatalf("commit: %v", err)
	}
	var left int64
	db.Model(&models.Channel{}).Where("want_status <> 2").Count(&left)
	if left != 0 {
		t.Fatalf("%d channels kept their old intent", left)
	}
	if err := CommitWantStatuses(context.Background(), db, nil, 2); err != nil {
		t.Fatalf("nothing to commit: %v", err)
	}
}
