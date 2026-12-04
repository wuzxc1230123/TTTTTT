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
	if err := db.AutoMigrate(&models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}); err != nil {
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
