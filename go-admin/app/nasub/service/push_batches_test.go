package service

import (
	"context"
	"testing"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// pushBatchNow 全部认领/冻结用例共用的固定时钟：断言 next_attempt_at 不看
// 墙钟，只看与 now 的相对关系。
const pushBatchNow = int64(1_000_000)

func pushBatchSvc(db *gorm.DB) *KeyPush {
	p := keyPushSvc(db)
	p.nowf = func() int64 { return pushBatchNow }
	return p
}

// seedChannelRow 造一条渠道子表行（认领/冻结测试的最小素材）：默认
// pending、到期、无批次名；调用方按需改字段。
func seedChannelRow(t *testing.T, db *gorm.DB, tweak func(*models.SupplyKeyChannel)) models.SupplyKeyChannel {
	t.Helper()
	row := models.SupplyKeyChannel{
		SupplyKeyId:   11,
		SiteId:        3,
		RuleId:        5,
		ChannelType:   "anthropic",
		GroupName:     "vip",
		Models:        `["claude-opus-4-5"]`,
		Split:         2,
		State:         models.SupplyKeyChannelPending,
		NextAttemptAt: 0, // 到期
	}
	if tweak != nil {
		tweak(&row)
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed channel row: %v", err)
	}
	return row
}

// claimPushRows 整批 CAS 认领：批次内所有成员一起 pending→pushing，认领
// 租约（NextAttemptAt=now+300s）与令牌一起落库——认领不完整的组绝不外呼。
func TestClaimPushRowsClaimsWholeBatch(t *testing.T) {
	db := keysDB(t)
	seedChannelRow(t, db, func(r *models.SupplyKeyChannel) { r.PushBatchName = "b1" })
	seedChannelRow(t, db, func(r *models.SupplyKeyChannel) { r.PushBatchName = "b1" })

	owned, token, err := pushBatchSvc(db).claimPushRows(context.Background(), 3, 5, pushBatchNow)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if len(owned) != 2 || token == "" {
		t.Fatalf("owned = %d rows token %q, want 2 rows + token", len(owned), token)
	}
	for _, row := range owned {
		if row.State != models.SupplyKeyChannelPushing {
			t.Fatalf("row %d state = %s, want pushing", row.Id, row.State)
		}
		if row.PushLeaseToken != token {
			t.Fatalf("row %d token %q != claim token", row.Id, row.PushLeaseToken)
		}
		if row.NextAttemptAt != pushBatchNow+models.SupplyKeyChannelLeaseSec {
			t.Fatalf("row %d lease %d, want now+%d", row.Id, row.NextAttemptAt, models.SupplyKeyChannelLeaseSec)
		}
	}
}

// 批内有成员被别人占着（pushing / 未到期的 pending）→ 整批不选：宁可不推
// 也不把半个批次外呼出去（半个批次会在站点上多建一条渠道）。
func TestClaimPushRowsSkipsBatchWithBlockedMember(t *testing.T) {
	db := keysDB(t)
	seedChannelRow(t, db, func(r *models.SupplyKeyChannel) { r.PushBatchName = "b1" })
	seedChannelRow(t, db, func(r *models.SupplyKeyChannel) {
		r.PushBatchName, r.State = "b1", models.SupplyKeyChannelPushing
		r.PushLeaseToken, r.NextAttemptAt = "someone-else", pushBatchNow+100
	})

	owned, _, err := pushBatchSvc(db).claimPushRows(context.Background(), 3, 5, pushBatchNow)
	if err != nil {
		t.Fatalf("claim blocked batch: %v", err)
	}
	if len(owned) != 0 {
		t.Fatalf("owned = %d rows, want 0（被占批次整批不选）", len(owned))
	}
	// 首行原样留在 pending：没被拖去 pushing
	var stay models.SupplyKeyChannel
	if err := db.Where("push_batch_name = ? AND state = ?", "b1", models.SupplyKeyChannelPending).
		Take(&stay).Error; err != nil {
		t.Fatalf("pending member vanished: %v", err)
	}
}

// 无批次名的零散行不连坐：同站点同规则下被占批次旁边有一条独立的到期
// pending 行 → 只认领它自己，批次照旧不动。
func TestClaimPushRowsTakesIndependentRowsAlongsideBlockedBatch(t *testing.T) {
	db := keysDB(t)
	lone := seedChannelRow(t, db, nil) // 无批次名
	seedChannelRow(t, db, func(r *models.SupplyKeyChannel) { r.PushBatchName = "b1" })
	seedChannelRow(t, db, func(r *models.SupplyKeyChannel) {
		r.PushBatchName, r.State = "b1", models.SupplyKeyChannelPushing
		r.PushLeaseToken, r.NextAttemptAt = "someone-else", pushBatchNow+100
	})

	owned, _, err := pushBatchSvc(db).claimPushRows(context.Background(), 3, 5, pushBatchNow)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if len(owned) != 1 || owned[0].Id != lone.Id {
		t.Fatalf("owned = %v, want only lone row %d", owned, lone.Id)
	}
}

// 认领后租约顺延：慢块在续约窗口内把 NextAttemptAt 推向未来——行租约
// （300s）必须覆盖得住一次慢外呼，否则 sweep 会把还在途的行收回重排。
func TestRenewPushClaimExtendsLease(t *testing.T) {
	db := keysDB(t)
	row := seedChannelRow(t, db, nil)
	p := pushBatchSvc(db)
	owned, token, err := p.claimPushRows(context.Background(), 3, 5, pushBatchNow)
	if err != nil || len(owned) != 1 {
		t.Fatalf("claim: owned %d err %v, want 1/nil", len(owned), err)
	}
	later := pushBatchNow + 30
	p.nowf = func() int64 { return later }
	if err := p.renewPushClaim(context.Background(), owned, token); err != nil {
		t.Fatalf("renew: %v", err)
	}
	var fresh models.SupplyKeyChannel
	if err := db.Where("id = ?", row.Id).Take(&fresh).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if fresh.NextAttemptAt != later+models.SupplyKeyChannelLeaseSec {
		t.Fatalf("lease after renew = %d, want now2+%d", fresh.NextAttemptAt, models.SupplyKeyChannelLeaseSec)
	}
}

// 续约的 Busy 判定：令牌不符（同秒双认领的另一家）或租约已过期 →
// errPushClaimBusy——调用方按「失去认领」收口，不再外呼。
func TestRenewPushClaimBusyOnWrongTokenOrExpired(t *testing.T) {
	db := keysDB(t)
	p := pushBatchSvc(db)
	seedChannelRow(t, db, nil)
	owned, token, err := p.claimPushRows(context.Background(), 3, 5, pushBatchNow)
	if err != nil || len(owned) != 1 {
		t.Fatalf("claim: owned %d err %v, want 1/nil", len(owned), err)
	}

	// 令牌不符
	if err := p.renewPushClaim(context.Background(), owned, "forged-token"); err == nil {
		t.Fatal("renew with forged token = nil, want busy")
	}
	// 租约过期（时钟拨过租约点）
	p.nowf = func() int64 { return pushBatchNow + models.SupplyKeyChannelLeaseSec + 1 }
	if err := p.renewPushClaim(context.Background(), owned, token); err == nil {
		t.Fatal("renew after lease expiry = nil, want busy")
	}
	// 行状态已不在 pushing（被 sweep 收回）同样续不上
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", owned[0].Id).
		Update("state", models.SupplyKeyChannelPending).Error; err != nil {
		t.Fatalf("revert state: %v", err)
	}
	p.nowf = func() int64 { return pushBatchNow }
	if err := p.renewPushClaim(context.Background(), owned, token); err == nil {
		t.Fatal("renew non-pushing row = nil, want busy")
	}
}

// freezePushBatch 外呼前冻结块配置：块首行的推送名/模型/tpm/rpm/分组/路由
// 整包落到块内每一行——之后到达的新上传改规则不追溯这一块（重试不可重组）。
func TestFreezePushBatchStampsHeadConfigOnEveryRow(t *testing.T) {
	db := keysDB(t)
	p := pushBatchSvc(db)
	seedChannelRow(t, db, nil)
	seedChannelRow(t, db, nil)
	owned, token, err := p.claimPushRows(context.Background(), 3, 5, pushBatchNow)
	if err != nil || len(owned) != 2 {
		t.Fatalf("claim: owned %d err %v, want 2/nil", len(owned), err)
	}
	// 生产里 pushChunk 先给块首行起推送名再冻结——这里同样直接改块首行
	owned[0].ChannelName = "tag-20261212-abcdef01"
	owned[0].Models = `["glm-4"]`
	owned[0].Tpm, owned[0].Rpm = 1000, 200
	owned[0].GroupName = "frozen-group"
	head := owned[0]
	if err := p.freezePushBatch(context.Background(), owned, token); err != nil {
		t.Fatalf("freeze: %v", err)
	}
	for _, row := range owned {
		var fresh models.SupplyKeyChannel
		if err := db.Where("id = ?", row.Id).Take(&fresh).Error; err != nil {
			t.Fatalf("reload %d: %v", row.Id, err)
		}
		if fresh.PushBatchName != head.ChannelName || fresh.ChannelName != head.ChannelName {
			t.Fatalf("row %d batch/name = %q/%q, want frozen %q", row.Id, fresh.PushBatchName, fresh.ChannelName, head.ChannelName)
		}
		if fresh.Models != head.Models || fresh.Tpm != head.Tpm || fresh.Rpm != head.Rpm || fresh.GroupName != head.GroupName {
			t.Fatalf("row %d config diverged from head: %+v", row.Id, fresh)
		}
	}
}

// freezePushBatch 的认领校验：令牌不符（认领已被别人接管）→ busy，
// 块配置一行都不许动——配置冻结必须发生在有效认领之下。
func TestFreezePushBatchRequiresValidClaim(t *testing.T) {
	db := keysDB(t)
	p := pushBatchSvc(db)
	seedChannelRow(t, db, nil)
	owned, _, err := p.claimPushRows(context.Background(), 3, 5, pushBatchNow)
	if err != nil || len(owned) != 1 {
		t.Fatalf("claim: owned %d err %v, want 1/nil", len(owned), err)
	}
	// 伪令牌：冻结被拒，行保持无批次名（待认领原状）
	if err := p.freezePushBatch(context.Background(), owned, "forged-token"); err == nil {
		t.Fatal("freeze with forged token = nil, want busy")
	}
	var fresh models.SupplyKeyChannel
	if err := db.Where("id = ?", owned[0].Id).Take(&fresh).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if fresh.PushBatchName != "" {
		t.Fatalf("frozen batch name %q leaked past invalid claim, want unchanged", fresh.PushBatchName)
	}
}

// 已冻结的块不再重冻（重试不可重组）：freezePushBatch 对带批次名的块直接
// 放行——重试时沿用当初冻结的批次名去站点按名找回，而不是重组新块。
func TestFreezePushBatchKeepsFrozenBatchOnRetry(t *testing.T) {
	db := keysDB(t)
	p := pushBatchSvc(db)
	frozen := seedChannelRow(t, db, nil)
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", frozen.Id).
		Updates(map[string]interface{}{"push_batch_name": "frozen-name", "channel_name": "frozen-name"}).Error; err != nil {
		t.Fatalf("freeze manually: %v", err)
	}
	owned, _, err := p.claimPushRows(context.Background(), 3, 5, pushBatchNow)
	if err != nil || len(owned) != 1 {
		t.Fatalf("claim: owned %d err %v, want 1/nil", len(owned), err)
	}
	// 换一个不同的块首配置：不落库（已冻结的批次配置不可被重试改写）
	owned[0].ChannelName = "rename-attempt"
	owned[0].GroupName = "another-group"
	if err := p.freezePushBatch(context.Background(), owned, ""); err != nil {
		t.Fatalf("freeze frozen batch: %v", err)
	}
	var fresh models.SupplyKeyChannel
	if err := db.Where("id = ?", frozen.Id).Take(&fresh).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if fresh.PushBatchName != "frozen-name" || fresh.ChannelName != "frozen-name" || fresh.GroupName != "vip" {
		t.Fatalf("frozen batch mutated: batch %q name %q group %q", fresh.PushBatchName, fresh.ChannelName, fresh.GroupName)
	}
}
