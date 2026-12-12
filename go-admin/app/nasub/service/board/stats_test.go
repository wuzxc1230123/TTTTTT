package board

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// statsDB 给看板统计装库：密钥主表、站点行（折算单位）与消费日志表。
func statsDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:board-stats-%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Site{}, &models.SupplyKey{}, &models.KeyRequestLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// seedKey 插一把密钥（SubmitId 唯一即可，其余列统计不关心）。
func seedKey(t *testing.T, db *gorm.DB, submitID string, status int) *models.SupplyKey {
	t.Helper()
	row := &models.SupplyKey{SubmitId: submitID, LineNo: 0, Status: status, Label: submitID}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("seed key %s: %v", submitID, err)
	}
	return row
}

// seedLog 插一条消费日志：站点请求时间精确到小时桶（时间列入主键，同一
// 站点同秒多行以 LogId 区分）。
func seedLog(t *testing.T, db *gorm.DB, siteID, logID, at int64, model string, tokens, quota int64) {
	t.Helper()
	row := &models.KeyRequestLog{
		SiteId: siteID, LogId: logID, CreatedAt: at,
		ModelName: model, PromptTokens: tokens, CompletionTokens: 0, Quota: quota,
	}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("seed log %d: %v", logID, err)
	}
}

func TestStatsKeyCounts(t *testing.T) {
	db := statsDB(t)
	seedKey(t, db, "on-1", models.SupplyKeyStatusOn)
	seedKey(t, db, "on-2", models.SupplyKeyStatusOn)
	seedKey(t, db, "on-3", models.SupplyKeyStatusOn)
	seedKey(t, db, "off-1", models.SupplyKeyStatusOff)
	gone := seedKey(t, db, "gone", models.SupplyKeyStatusOn)
	if err := db.Delete(gone).Error; err != nil {
		t.Fatalf("soft delete: %v", err)
	}

	stats, err := Build(context.Background(), db)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// 软删行不计；启用/停用各归各位。
	if stats.Keys.Total != 4 || stats.Keys.Enabled != 3 || stats.Keys.Disabled != 1 {
		t.Fatalf("key counts = %+v, want total 4 enabled 3 disabled 1", stats.Keys)
	}
}

func TestStatsUsageWindows(t *testing.T) {
	db := statsDB(t)
	// 站点 1 折算单位 500000（150 配额 = $0.0003）；站点 99 无站点行——
	// 配额无从折算，Token 照计、美元为 0。
	if err := db.Create(&models.Site{Name: "s1", QuotaPerUnit: 500000}).Error; err != nil {
		t.Fatalf("seed site: %v", err)
	}

	now := time.Now()
	hour := func(offsets int) int64 { return now.Add(time.Duration(offsets) * time.Hour).Truncate(time.Hour).Unix() }

	seedLog(t, db, 1, 1, hour(0), "gpt-4o", 100, 150)     // 卡片窗内
	seedLog(t, db, 1, 2, hour(-25), "gpt-4o", 200, 300)   // 窗外，只进累计
	seedLog(t, db, 1, 3, hour(-40), "gpt-4o", 300, 0)     // 窗外，只进累计
	seedLog(t, db, 99, 5, hour(0), "claude", 50, 999)     // 无站点行：Token 计、美元不折

	stats, err := Build(context.Background(), db)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	u := stats.Usage

	// 卡片只看近 24h：1 + 5 两行。
	if u.Requests != 2 || u.Tokens != 150 {
		t.Fatalf("24h sums = (%d req, %d tok), want (2, 150)", u.Requests, u.Tokens)
	}
	// 美元只由站点 1 的 150 配额折出；站点 99 无单位不虚构。
	if u.QuotaUsd != 0.0003 {
		t.Fatalf("24h usd = %v, want 0.0003", u.QuotaUsd)
	}
	// 累计 = 保留期内全部四行。
	if u.TokensTotal != 650 {
		t.Fatalf("total tokens = %d, want 650", u.TokensTotal)
	}
	if want := roundUsd(float64(150+300) / 500000); u.QuotaUsdTotal != want {
		t.Fatalf("total usd = %v, want %v", u.QuotaUsdTotal, want)
	}
}

func TestStatsEmptyTablesSendZeros(t *testing.T) {
	db := statsDB(t)
	stats, err := Build(context.Background(), db)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// 空库：卡片全零。
	if stats.Keys.Total != 0 || stats.Usage.TokensTotal != 0 || stats.Usage.Requests != 0 {
		t.Fatalf("empty stats = %+v, want zeros", stats)
	}
}

func TestStatsMultipleSitesConvertAtOwnUnit(t *testing.T) {
	db := statsDB(t)
	// 两个站点各按自己的单位折算；第三行来自无站点行的日志。
	if err := db.Create(&models.Site{Name: "a", QuotaPerUnit: 500000}).Error; err != nil {
		t.Fatalf("seed site a: %v", err)
	}
	if err := db.Create(&models.Site{Name: "b", BaseUrl: "https://b.example.com", QuotaPerUnit: 1000000}).Error; err != nil {
		t.Fatalf("seed site b: %v", err)
	}
	at := time.Now().Truncate(time.Hour).Unix()
	seedLog(t, db, 1, 1, at, "m", 10, 500000)  // $1.00
	seedLog(t, db, 2, 2, at, "m", 10, 1000000) // $1.00
	seedLog(t, db, 9, 3, at, "m", 10, 777)     // 无单位：$0

	stats, err := Build(context.Background(), db)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if stats.Usage.TokensTotal != 30 {
		t.Fatalf("total tokens = %d, want 30", stats.Usage.TokensTotal)
	}
	if want := roundUsd(2.0); stats.Usage.QuotaUsdTotal != want {
		t.Fatalf("total usd = %v, want %v", stats.Usage.QuotaUsdTotal, want)
	}
	if want := roundUsd(2.0); stats.Usage.QuotaUsd != want {
		t.Fatalf("24h usd = %v, want %v", stats.Usage.QuotaUsd, want)
	}
}
