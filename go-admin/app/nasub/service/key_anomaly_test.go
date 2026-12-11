package service

import (
	"context"
	"testing"
	"time"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
	commonmodels "go-admin/common/models"
)

// 渠道预警台账测试：指纹去重（复现只涨次数）、销警后复现重开、快照列定格、
// 各检测点触发（recordAnomalyObservations/markRemoteDeleted/recordStateReadFailure）、
// 恢复扫描（超时候选落台账 + 开放行销警 + 攒批等待不判）、读侧筛选与分页。
// 台账是旁路观测：主链路函数在台账缺失时也必须照常工作（末段用不建台账表
// 的库验证）。
func TestKeyAnomalyLedger(t *testing.T) {
	db := keysDB(t)
	if err := db.AutoMigrate(&models.KeyAnomaly{}); err != nil {
		t.Fatalf("migrate anomaly: %v", err)
	}
	if err := db.Create(&models.Site{Id: 1, Name: "s1", BaseUrl: "http://s1", QuotaPerUnit: 500000}).Error; err != nil {
		t.Fatalf("seed site: %v", err)
	}
	if err := db.Create(&models.SupplyKey{Id: 11, SubmitId: "sub-1", Label: "批次A", OwnerUserId: 7}).Error; err != nil {
		t.Fatalf("seed key: %v", err)
	}
	if err := db.Create(&adminmodels.SysUser{UserId: 7, Username: "gys", NickName: "n"}).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	push := keyPushSvc(db)
	ctx := context.Background()
	now := time.Now().Unix()
	var cnt int64

	// ---- 指纹去重：同条件两轮 = 一行，次数涨、首见不动 ----
	r1 := models.SupplyKeyChannel{Model: commonmodels.Model{Id: 101}, SupplyKeyId: 11, SiteId: 1,
		RuleId: 1, ChannelType: "anthropic", ChannelName: "push-n",
		State: models.SupplyKeyChannelCreated, WantStatus: models.SupplyKeyStatusOn,
		CachedStatus: models.SiteChannelStatusAuto, NewapiChannelId: ptrInt(900)}
	if err := db.Create(&r1).Error; err != nil {
		t.Fatalf("seed 101: %v", err)
	}
	snap := anomalySnapshot{Row: r1}
	isNew, err := fileKeyAnomaly(ctx, db, models.KeyAnomalyAutoDisabled, snap, anomalyRowDetail(r1))
	if err != nil || !isNew {
		t.Fatalf("首次落台账: new=%v err=%v", isNew, err)
	}
	isNew, err = fileKeyAnomaly(ctx, db, models.KeyAnomalyAutoDisabled, snap, anomalyRowDetail(r1))
	if err != nil || isNew {
		t.Fatalf("复现去重: new=%v err=%v", isNew, err)
	}
	var led models.KeyAnomaly
	if err := db.First(&led, "kind = ?", models.KeyAnomalyAutoDisabled).Error; err != nil {
		t.Fatalf("load ledger: %v", err)
	}
	if led.Occurrences != 2 || led.FirstSeenAt != led.LastSeenAt {
		t.Fatalf("复现应只涨次数（occ=%d first==last %v）", led.Occurrences, led.FirstSeenAt == led.LastSeenAt)
	}
	if led.SiteName != "s1" || led.Label != "批次A" || led.OwnerName != "gys" || led.ChannelType != "anthropic" {
		t.Fatalf("快照列没定格: %+v", led)
	}

	// ---- 销警后复现 = 重开（次数续涨、快照列不动） ----
	if err := resolveKeyAnomaliesForRow(ctx, db, 101, models.KeyAnomalyAutoDisabled); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	var resolved models.KeyAnomaly
	if err := db.First(&resolved, "kind = ?", models.KeyAnomalyAutoDisabled).Error; err != nil || resolved.ResolvedAt == 0 {
		t.Fatalf("销警应置 resolved_at: %+v err=%v", resolved, err)
	}
	if _, err := fileKeyAnomaly(ctx, db, models.KeyAnomalyAutoDisabled, snap, anomalyRowDetail(r1)); err != nil {
		t.Fatalf("re-file: %v", err)
	}
	var reopened models.KeyAnomaly
	if err := db.First(&reopened, "kind = ?", models.KeyAnomalyAutoDisabled).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reopened.ResolvedAt != 0 || reopened.Occurrences != 3 {
		t.Fatalf("复现应重开（resolved=%d occ=%d）", reopened.ResolvedAt, reopened.Occurrences)
	}

	// ---- recordAnomalyObservations：恢复即销；still_enabled 落档 ----
	fixed := r1
	fixed.CachedStatus = models.SiteChannelStatusEnabled // 站点拨回启用，条件不再成立
	push.recordAnomalyObservations(ctx, fixed)
	var after models.KeyAnomaly
	if err := db.First(&after, "kind = ?", models.KeyAnomalyAutoDisabled).Error; err != nil || after.ResolvedAt == 0 {
		t.Fatalf("恢复应销警: %+v err=%v", after, err)
	}
	r2 := models.SupplyKeyChannel{Model: commonmodels.Model{Id: 102}, SupplyKeyId: 11, SiteId: 1,
		RuleId: 1, ChannelName: "push-n", State: models.SupplyKeyChannelCreated,
		WantStatus: models.SupplyKeyStatusOff, CachedStatus: models.SiteChannelStatusEnabled}
	if err := db.Create(&r2).Error; err != nil {
		t.Fatalf("seed 102: %v", err)
	}
	push.recordAnomalyObservations(ctx, r2)
	db.Model(&models.KeyAnomaly{}).Where("kind = ?", models.KeyAnomalyStillEnabled).Count(&cnt)
	if cnt != 1 {
		t.Fatalf("still_enabled 应落一行，得 %d", cnt)
	}

	// ---- markRemoteDeleted：带外删除落档；撤下收口销全部 ----
	if err := push.markRemoteDeleted(ctx, r1, now); err != nil {
		t.Fatalf("markRemoteDeleted: %v", err)
	}
	db.Model(&models.KeyAnomaly{}).Where("kind = ?", models.KeyAnomalyRemoteDeleted).Count(&cnt)
	if cnt != 1 {
		t.Fatalf("remote_deleted 应落一行，得 %d", cnt)
	}
	del := r2
	del.WantDelete = true
	if err := push.markRemoteDeleted(ctx, del, now); err != nil {
		t.Fatalf("markRemoteDeleted(want_delete): %v", err)
	}
	db.Model(&models.KeyAnomaly{}).Where("row_id = ? AND resolved_at = 0", 102).Count(&cnt)
	if cnt != 0 {
		t.Fatalf("撤下收口应销全部开放预警，余 %d", cnt)
	}

	// ---- site_read_error：回读失败超阈值落一行（站点级 row_id=0） ----
	failRows := []models.SupplyKeyChannel{r1, r2}
	for i := range failRows {
		failRows[i].StateReadErrorSince = now - int64(AnomalyReadErrorAfter/time.Second) - 60
	}
	push.recordStateReadFailure(ctx, failRows, now)
	var siteRow models.KeyAnomaly
	if err := db.First(&siteRow, "kind = ?", models.KeyAnomalySiteReadError).Error; err != nil {
		t.Fatalf("site_read_error 应落一行: %v", err)
	}
	if siteRow.RowId != 0 || siteRow.SiteId != 1 {
		t.Fatalf("站点级台账应 row_id=0 且挂站点: %+v", siteRow)
	}

	// ---- 恢复扫描：超时候选落档、攒批等待不判、条件消失销警 ----
	failed := models.SupplyKeyChannel{Model: commonmodels.Model{Id: 201}, SupplyKeyId: 11, SiteId: 1,
		RuleId: 1, ChannelName: "push-n", State: models.SupplyKeyChannelFailed, Attempts: 8,
		WantStatus: models.SupplyKeyStatusOn, LastError: "站点拒绝"}
	stuck := models.SupplyKeyChannel{Model: commonmodels.Model{Id: 202}, SupplyKeyId: 11, SiteId: 1,
		RuleId: 1, ChannelName: "push-n", State: models.SupplyKeyChannelPending, Attempts: 2,
		NextAttemptAt: now - int64(AnomalyStuckPushAfter/time.Second) - 60, WantStatus: models.SupplyKeyStatusOn}
	batchWait := models.SupplyKeyChannel{Model: commonmodels.Model{Id: 203}, SupplyKeyId: 11, SiteId: 1,
		RuleId: 1, ChannelName: "push-n", State: models.SupplyKeyChannelPending, Attempts: 0,
		NextAttemptAt: now, WantStatus: models.SupplyKeyStatusOn}
	stale := models.SupplyKeyChannel{Model: commonmodels.Model{Id: 204}, SupplyKeyId: 11, SiteId: 1,
		RuleId: 1, ChannelName: "push-n", State: models.SupplyKeyChannelCreated, StatusDirty: true,
		UpdateNextAt: now - int64(AnomalyStuckDeliveryAfter/time.Second) - 60, WantStatus: models.SupplyKeyStatusOn}
	for _, r := range []models.SupplyKeyChannel{failed, stuck, batchWait, stale} {
		if err := db.Create(&r).Error; err != nil {
			t.Fatalf("seed %d: %v", r.Id, err)
		}
	}
	push.SweepAnomalies(ctx)
	for _, tc := range []struct {
		kind string
		id   int
		want bool
	}{{models.KeyAnomalyPushStuck, 201, true}, {models.KeyAnomalyPushStuck, 202, true},
		{models.KeyAnomalyPushStuck, 203, false}, {models.KeyAnomalyDeliveryStuck, 204, true}} {
		rows := []models.KeyAnomaly{}
		db.Where("kind = ?", tc.kind).Find(&rows)
		hit := false
		for _, r := range rows {
			if r.RowId == tc.id {
				hit = true
			}
		}
		if hit != tc.want {
			t.Fatalf("kind=%s row=%d 入选=%v, want %v（全部: %+v）", tc.kind, tc.id, hit, tc.want, rows)
		}
	}
	// 条件消失：204 脏标清掉 → 下一轮销警
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", 204).
		Updates(map[string]interface{}{"status_dirty": false, "update_next_at": 0}).Error; err != nil {
		t.Fatalf("clear dirty: %v", err)
	}
	push.SweepAnomalies(ctx)
	var dRow models.KeyAnomaly
	if err := db.First(&dRow, "kind = ?", models.KeyAnomalyDeliveryStuck).Error; err != nil || dRow.ResolvedAt == 0 {
		t.Fatalf("条件消失应销警: %+v err=%v", dRow, err)
	}

	// ---- 读侧：缺省只看活跃，status=all 切换，类别展开与未知空集，归属人模糊 ----
	var list []dto.AdminKeyAnomalyItem
	var total int64
	svc := keysSvc(db)
	req := dto.AdminKeyAnomalyGetReq{}
	if err := svc.AdminAnomalies(ctx, req, &list, &total); err != nil {
		t.Fatalf("AdminAnomalies: %v", err)
	}
	for _, item := range list {
		if item.Resolved {
			t.Fatalf("缺省应只回活跃行: %+v", item)
		}
		if item.Category == "" {
			t.Fatalf("类别应随行派生: %+v", item)
		}
	}
	req = dto.AdminKeyAnomalyGetReq{Status: "all"}
	if err := svc.AdminAnomalies(ctx, req, &list, &total); err != nil {
		t.Fatalf("AdminAnomalies(all): %v", err)
	}
	if total < 4 {
		t.Fatalf("all 应含已平息历史，得 %d", total)
	}
	req = dto.AdminKeyAnomalyGetReq{Category: models.KeyAnomalyCatLifecycle}
	if err := svc.AdminAnomalies(ctx, req, &list, &total); err != nil {
		t.Fatalf("AdminAnomalies(category): %v", err)
	}
	for _, item := range list {
		if item.Category != models.KeyAnomalyCatLifecycle {
			t.Fatalf("类别过滤泄漏: %+v", item)
		}
	}
	req = dto.AdminKeyAnomalyGetReq{Category: "unknown"}
	if err := svc.AdminAnomalies(ctx, req, &list, &total); err != nil {
		t.Fatalf("AdminAnomalies(unknown category): %v", err)
	}
	if total != 0 {
		t.Fatalf("未知类别应空集，得 %d", total)
	}
	req = dto.AdminKeyAnomalyGetReq{Owner: "gys"}
	if err := svc.AdminAnomalies(ctx, req, &list, &total); err != nil || total == 0 {
		t.Fatalf("归属人快照模糊: total=%d err=%v", total, err)
	}
}

// TestKeyAnomalyBypassWithoutTable 验证台账是旁路：表不存在的库上检测点
// 照常工作（写失败只记日志，主链路不受影响）。
func TestKeyAnomalyBypassWithoutTable(t *testing.T) {
	db := keysDB(t) // keysDB 不 AutoMigrate KeyAnomaly——台账表就是缺的
	if err := db.Create(&models.Site{Id: 1, Name: "s1", BaseUrl: "http://s1", QuotaPerUnit: 500000}).Error; err != nil {
		t.Fatalf("seed site: %v", err)
	}
	noLedger := models.SupplyKeyChannel{Model: commonmodels.Model{Id: 301}, SupplyKeyId: 1, SiteId: 1,
		RuleId: 1, ChannelName: "push-n", State: models.SupplyKeyChannelCreated,
		WantStatus: models.SupplyKeyStatusOn, CachedStatus: models.SiteChannelStatusEnabled}
	if err := db.Create(&noLedger).Error; err != nil {
		t.Fatalf("seed 301: %v", err)
	}
	push := keyPushSvc(db)
	ctx := context.Background()
	push.recordAnomalyObservations(ctx, noLedger) // 不炸主链路即过（台账写失败只记日志）
	push.SweepAnomalies(ctx)                      // 同上：扫描/复评在缺表库上只记日志
}

// ptrInt 小助手。
func ptrInt(v int) *int { return &v }
