package service

import (
	"context"
	"encoding/json"
	"testing"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// 换址残留：旧站渠道删除失败时——回执带回残留数量（API 层据此提示），
// 每个建成渠道行落一条 site_retire_residual 台账（远端事实换址后无法复
// 核，不进自动销警，人工核对旧站后显式处理）。
func TestSiteUpdateRetireResidualFilesAnomaly(t *testing.T) {
	fOld := newFakeChannelSite(t)
	fNew := newFakeChannelSite(t)
	db := keysDB(t)
	if err := db.AutoMigrate(&models.KeyAnomaly{}); err != nil {
		t.Fatalf("migrate anomaly: %v", err)
	}
	siteId := uploadOne(t, db, fOld, "req-residual")
	markCreated(t, db)

	// 旧站拔掉删除能力：改址清场时两个渠道 id（本例一行一渠道）删不掉
	fOld.mu.Lock()
	fOld.deleteFail = true
	fOld.mu.Unlock()

	residual, err := siteSvc(db).Update(context.Background(), siteId, dto.SiteControl{
		Name: "改址站", BaseUrl: fNew.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a")
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if residual != 1 {
		t.Fatalf("residual = %d, want 1（删失败的数量回传回执）", residual)
	}
	if fOld.deletes == 0 {
		t.Fatal("old site was never asked to delete（清场必须先打旧站）")
	}

	var rows []models.KeyAnomaly
	if err := db.Where("kind = ?", models.KeyAnomalySiteRetireResidual).Find(&rows).Error; err != nil {
		t.Fatalf("load anomalies: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("site_retire_residual rows = %d, want 1（每个建成渠道行一条）", len(rows))
	}
	if rows[0].ResolvedAt != 0 {
		t.Fatalf("residual anomaly resolved_at = %d, want 0（远端事实无法复核，不自动销警）", rows[0].ResolvedAt)
	}
	var detail map[string]any
	if err := json.Unmarshal([]byte(rows[0].Detail), &detail); err != nil {
		t.Fatalf("detail json: %v", err)
	}
	if _, ok := detail["remote_channel_id"]; !ok {
		t.Fatalf("detail = %v, want remote_channel_id（旧站渠道 id 可追溯）", detail)
	}
	if _, ok := detail["old_base_url"]; !ok {
		t.Fatalf("detail = %v, want old_base_url（人工核对旧站的入口）", detail)
	}

	// 重复换址失败：同指纹并一行涨次数，不刷台账
	fOld.mu.Lock()
	fOld.deleteFail = true
	fOld.mu.Unlock()
	// 站点行已被上次改址重置（渠道行拨回 pending），再造一个建成行再换一次
	var subs []models.SupplyKeyChannel
	db.Where("site_id = ?", siteId).Order("id ASC").Find(&subs)
	ch := 555
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[0].Id).
		Updates(map[string]interface{}{"state": models.SupplyKeyChannelCreated, "newapi_channel_id": &ch}).Error; err != nil {
		t.Fatalf("recreate channel id: %v", err)
	}
	fNew.mu.Lock()
	fNew.deleteFail = true
	fNew.mu.Unlock()
	if _, err := siteSvc(db).Update(context.Background(), siteId, dto.SiteControl{
		Name: "再改站", BaseUrl: fOld.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a"); err != nil {
		t.Fatalf("second update: %v", err)
	}
	var total int64
	db.Model(&models.KeyAnomaly{}).Where("kind = ?", models.KeyAnomalySiteRetireResidual).Count(&total)
	if total != 1 {
		t.Fatalf("rows after second failure = %d, want 1（同指纹并一行）", total)
	}
	db.Where("kind = ?", models.KeyAnomalySiteRetireResidual).Find(&rows)
	if rows[0].Occurrences < 2 {
		t.Fatalf("occurrences = %d, want >= 2（复现涨次数）", rows[0].Occurrences)
	}
}
