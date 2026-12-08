package channels

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// 主表「同步错误」列的聚合（supplySyncErrors / SupplyRow.sync_errors）：
//   - 与同步链路同源——投放状态机非 done/gone、远端上架状态非 published、
//     快照状态 3（自动禁用）、仍在跑上一把密钥的投放（key_stale_at）四类，
//     四项全无问题的渠道不产出条目；
//   - error 文本对供应商剥掉（placementsView 的 Error 同防线）；提示是我们
//     自己的处置文案，供应商照收；
//   - 每批封顶 supplySyncErrorCap，sync_error_count 留未封顶总数；
//   - 软删渠道/投放不进聚合。
//
// supplySyncErrors 直接吃 orm，不需要 sdk.Runtime 注入。
var syncErrDBRun atomic.Int64

func TestSupplySyncErrors(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), syncErrDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&models.Supply{Id: 61, Label: "批次61", Type: 1, Status: 1}).Error; err != nil {
		t.Fatalf("seed supply: %v", err)
	}
	seedCh := func(id int, want, cached int) {
		t.Helper()
		ch := models.Channel{Id: id, OwnerUserId: 1, SupplyId: &([]int{61})[0], WantStatus: want}
		if cached > 0 {
			c := cached
			ch.CachedStatus = &c
		}
		if err := db.Create(&ch).Error; err != nil {
			t.Fatalf("seed channel %d: %v", id, err)
		}
		if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0 WHERE id = ?", id).Error; err != nil {
			t.Fatalf("fix deleted_at %d: %v", id, err)
		}
	}
	seedPl := func(chID int, pool int64, state, lastError, publication string, dirty bool) {
		t.Helper()
		p := models.ChannelPlacement{ChannelId: chID, PoolId: pool, State: state,
			StatusDirty: dirty, ConfigDirty: dirty, KeysDirty: dirty, LastError: lastError,
			CachedPublication: publication}
		if err := db.Create(&p).Error; err != nil {
			t.Fatalf("seed placement %d/%d: %v", chID, pool, err)
		}
	}

	seedCh(601, 1, 1) // 全收敛：不产出条目
	seedPl(601, 1, "created", "", "", false)
	seedCh(602, 1, 1) // 推送失败：push_state=failed + error 原文
	seedPl(602, 1, "failed", "HTTP 401: bad key", "", false)
	seedCh(603, 1, 1) // 部分站点未生效：脏标志 → push_state=partial
	seedPl(603, 1, "created", "", "", false)
	seedPl(603, 2, "created", "", "", true)
	seedCh(604, 1, 1) // 在途：push_state=pushing
	seedPl(604, 1, "pushing", "", "", false)
	seedCh(605, 1, 1) // 上架配置不完整：cached_publication 原样透传
	seedPl(605, 1, "created", "",
		`{"supplier_publication":{"state":"config_invalid","note_code":"multi_key_publication_unsupported"}}`, false)
	seedCh(606, 1, 1) // published（上架成功）：不产出条目
	seedPl(606, 1, "created", "", `{"supplier_publication":{"state":"published"}}`, false)
	seedCh(607, 1, 3) // 自动禁用 + state_json 里的远端原因
	seedPl(607, 1, "created", "", "", false)
	if err := db.Exec("UPDATE nasub_channel_placement SET state_json = ? WHERE channel_id = 607",
		`{"id":7,"other_info":"{\"status_reason\":\"HTTP 401: 无效令牌\"}"}`).Error; err != nil {
		t.Fatalf("seed state_json: %v", err)
	}
	seedCh(608, 1, 3) // 自动禁用、无 state_json：reason 留空不炸
	seedPl(608, 1, "created", "", "", false)
	seedCh(609, 1, 1) // 软删渠道：不进聚合
	seedPl(609, 1, "failed", "gone with the channel", "", false)
	if err := db.Exec("UPDATE nasub_channel SET deleted_at = 1 WHERE id = 609").Error; err != nil {
		t.Fatalf("soft delete 609: %v", err)
	}
	const staleAt = 1_800_000_000
	seedCh(610, 1, 1) // 换钥未送达：其余全收敛——单凭仍在跑旧钥的站点也产出条目
	seedPl(610, 1, "created", "", `{"supplier_publication":{"state":"published"}}`, false)
	seedCh(611, 1, 1) // 换钥未送达，但站点后来删了这条渠道：旧钥随之失效，不算敞口
	seedPl(611, 1, "created", "", "", false)
	seedCh(612, 1, 1) // 创建失败的投放带着换钥标记（不该有的组合）：只按创建失败算
	seedPl(612, 1, "failed", "HTTP 500: boom", "", false)
	seedCh(613, 1, 1) // 换钥未送达 + 改动待补推：旧钥提示盖过推送态那条
	seedPl(613, 1, "created", "", "", true)
	if err := db.Exec("UPDATE nasub_channel_placement SET key_stale_at = ? WHERE channel_id IN (610, 611, 612, 613)",
		staleAt).Error; err != nil {
		t.Fatalf("seed key_stale_at: %v", err)
	}
	if err := db.Exec("UPDATE nasub_channel_placement SET state_at = ? WHERE channel_id = 611", staleAt-3600).Error; err != nil {
		t.Fatalf("seed state_at 611: %v", err)
	}

	issues, counts, err := supplySyncErrors(context.Background(), db, []int{61}, false)
	if err != nil {
		t.Fatalf("supplySyncErrors: %v", err)
	}
	got := issues[61]
	if counts[61] != 9 || len(got) != 9 {
		t.Fatalf("应 9 条问题（602-605、607、608、610、612、613），得 count=%d len=%d: %+v", counts[61], len(got), got)
	}
	byID := map[int]SupplySyncError{}
	for _, is := range got {
		byID[is.ChannelID] = is
	}
	if _, ok := byID[601]; ok {
		t.Fatalf("601 全收敛不应产出条目")
	}
	if _, ok := byID[606]; ok {
		t.Fatalf("606 上架成功不应产出条目")
	}
	if _, ok := byID[609]; ok {
		t.Fatalf("609 软删渠道不应进聚合")
	}
	if is := byID[602]; is.PushState != "failed" || is.Error != "HTTP 401: bad key" {
		t.Fatalf("602 应 failed + error 原文: %+v", is)
	}
	// 创建失败（state=failed 投放）带重提交提示——我们自己的文案，非站点原话
	if is := byID[602]; is.Hint != ResubmitKeyHint || is.HintCode != hintResubmitKey {
		t.Fatalf("602 创建失败应带重提交提示: %+v", is)
	}
	if is := byID[603]; is.PushState != "partial" || is.Error != "" {
		t.Fatalf("603 应 partial 且无 error: %+v", is)
	}
	if is := byID[603]; is.Hint != "" || is.StaleKeys != 0 {
		t.Fatalf("603 只有待补推的改动、没有换钥痕迹，不应带提示: %+v", is)
	}
	// 换钥未送达：推送态已收敛也单列出来（补推清得掉 config_dirty，清不掉它）
	if is := byID[610]; is.PushState != "" || is.Error != "" || is.StaleKeys != 1 || is.StaleKeysSince != staleAt ||
		is.Hint != StaleKeyHint || is.HintCode != hintStaleKey {
		t.Fatalf("610 应只报换钥未送达（1 站点，自标下的时刻）: %+v", is)
	}
	if _, ok := byID[611]; ok {
		t.Fatalf("611 站点已删的投放不再承载旧密钥，不应产出条目: %+v", byID[611])
	}
	if is := byID[612]; is.Hint != ResubmitKeyHint || is.StaleKeys != 0 {
		t.Fatalf("612 创建失败只按创建失败算: %+v", is)
	}
	if is := byID[613]; is.PushState != "partial" || is.StaleKeys != 1 || is.HintCode != hintStaleKey {
		t.Fatalf("613 旧钥提示应盖过待补推: %+v", is)
	}
	if is := byID[604]; is.PushState != "pushing" {
		t.Fatalf("604 应 pushing: %+v", is)
	}
	if is := byID[605]; string(is.Publication) == "" {
		t.Fatalf("605 应透传 supplier_publication: %+v", is)
	} else {
		var pub struct {
			State string `json:"state"`
		}
		if json.Unmarshal(is.Publication, &pub) != nil || pub.State != "config_invalid" {
			t.Fatalf("605 的 publication 应为 config_invalid 原样: %s", string(is.Publication))
		}
	}
	if is := byID[607]; !is.AutoDisabled || is.Reason != "HTTP 401: 无效令牌" {
		t.Fatalf("607 应 auto_disabled + 远端 status_reason: %+v", is)
	}
	if is := byID[608]; !is.AutoDisabled || is.Reason != "" {
		t.Fatalf("608 应 auto_disabled 且 reason 留空: %+v", is)
	}

	// 供应商视角：投放报错原文剥掉，状态保留；创建失败的重提交提示与换钥
	// 未送达提示都保留——重新提交密钥恰恰是供应商要做的事
	sup, supCounts, err := supplySyncErrors(context.Background(), db, []int{61}, true)
	if err != nil {
		t.Fatalf("supplySyncErrors(supplier): %v", err)
	}
	for _, is := range sup[61] {
		if is.Error != "" {
			t.Fatalf("供应商不应收到投放报错原文（渠道 %d）: %+v", is.ChannelID, is)
		}
		if is.ChannelID == 602 && is.Hint != ResubmitKeyHint {
			t.Fatalf("供应商应收到 602 的重提交提示: %+v", is)
		}
		if is.ChannelID == 610 && (is.Hint != StaleKeyHint || is.StaleKeys != 1) {
			t.Fatalf("供应商应收到 610 的旧钥提示与站点数: %+v", is)
		}
	}
	if supCounts[61] != counts[61] || len(sup[61]) != len(got) {
		t.Fatalf("供应商条目数不应变: %+v", sup[61])
	}
}

// 封顶：25 条失败只回前 supplySyncErrorCap 条，计数留全量。
func TestSupplySyncErrorsCap(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), syncErrDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&models.Supply{Id: 62, Label: "批次62", Type: 1, Status: 1}).Error; err != nil {
		t.Fatalf("seed supply: %v", err)
	}
	for i := 1; i <= 25; i++ {
		id := 700 + i
		ch := models.Channel{Id: id, OwnerUserId: 1, SupplyId: &([]int{62})[0], WantStatus: 1}
		if err := db.Create(&ch).Error; err != nil {
			t.Fatalf("seed channel %d: %v", id, err)
		}
		if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0 WHERE id = ?", id).Error; err != nil {
			t.Fatalf("fix deleted_at %d: %v", id, err)
		}
		if err := db.Create(&models.ChannelPlacement{ChannelId: id, PoolId: 1, State: "failed",
			LastError: fmt.Sprintf("boom %d", i)}).Error; err != nil {
			t.Fatalf("seed placement %d: %v", id, err)
		}
	}
	if err := db.Exec("UPDATE nasub_channel_placement SET deleted_at = 0").Error; err != nil {
		t.Fatalf("fix placement deleted_at: %v", err)
	}

	issues, counts, err := supplySyncErrors(context.Background(), db, []int{62}, false)
	if err != nil {
		t.Fatalf("supplySyncErrors: %v", err)
	}
	if counts[62] != 25 {
		t.Fatalf("计数应留未封顶总数 25, 得 %d", counts[62])
	}
	if len(issues[62]) != supplySyncErrorCap {
		t.Fatalf("列表应封顶 %d 条, 得 %d", supplySyncErrorCap, len(issues[62]))
	}
}
