package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	common "go-admin/common/models"
)

// 换钥未送达标记（key_stale_at）是补列迁移：迁移前的投放表没有这一列，
// 存量行补出来必须读 0（无从追溯，不冒充「有旧钥」）。补出来的行原本是
// NULL——Go 结构体扫描读成零值，SQL 的 `col = 0` 却判假——所以迁移要把存量
// NULL 归零；1807600 补的 abandoned 同病同治（它的两处判据正依赖
// `p.abandoned = 0`）。
func TestNasubPlacementKeyStaleIsBornZeroOnExistingRows(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&common.Migration{}); err != nil {
		t.Fatalf("sys_migration: %v", err)
	}
	// 1807600 之前的投放表形状：没有 abandoned，也没有 key_stale_at。
	type earlyPlacement struct {
		ChannelId   int   `gorm:"primaryKey"`
		PoolId      int64 `gorm:"primaryKey"`
		State       string
		StatusDirty bool
		ConfigDirty bool
	}
	if err := db.Table("nasub_channel_placement").AutoMigrate(&earlyPlacement{}); err != nil {
		t.Fatalf("legacy table: %v", err)
	}
	rows := []earlyPlacement{
		{ChannelId: 7, PoolId: 901, State: "created", StatusDirty: true},
		{ChannelId: 8, PoolId: 902, State: "created"},
	}
	if err := db.Table("nasub_channel_placement").Create(&rows).Error; err != nil {
		t.Fatalf("legacy rows: %v", err)
	}
	// 1807600 补 abandoned 的方式：当前模型的 AutoMigrate，不带缺省值。
	type v1807600Placement struct {
		earlyPlacement
		Abandoned bool
	}
	if err := db.Table("nasub_channel_placement").AutoMigrate(&v1807600Placement{}); err != nil {
		t.Fatalf("add abandoned the way 1807600 did: %v", err)
	}

	// 先证病：只补列不归零，存量行的 `abandoned = 0` 判假。
	var matched int64
	if err := db.Raw("SELECT COUNT(*) FROM nasub_channel_placement WHERE abandoned = 0").Scan(&matched).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if matched != 0 {
		t.Fatalf("a bare ADD COLUMN left %d rows reading `abandoned = 0`; the premise of this migration is wrong", matched)
	}

	const version = "1807700000000"
	if err := _1807700000000NasubPlacementKeyStale(db, version); err != nil {
		t.Fatalf("run: %v", err)
	}
	for _, col := range []string{"key_stale_at", "abandoned"} {
		var got int64
		if err := db.Table("nasub_channel_placement").Select(col).Where("channel_id = ?", 7).Scan(&got).Error; err != nil {
			t.Fatalf("read the added column %s: %v", col, err)
		}
		if got != 0 {
			t.Fatalf("a row from before the migration reads %s = %d, want 0", col, got)
		}
	}
	// 再证药：两处判据的形状——承载判据的 `dirty AND abandoned = 0`、批次在途
	// 判据的 `status_dirty = 1 AND abandoned = 0`——存量行重新落回集合里。
	for cond, want := range map[string]int64{
		"abandoned = 0":                      2,
		"status_dirty = 1 AND abandoned = 0": 1,
		"config_dirty = 1 AND abandoned = 0": 0,
		"key_stale_at > 0 AND abandoned = 0": 0,
	} {
		if err := db.Raw("SELECT COUNT(*) FROM nasub_channel_placement WHERE " + cond).Scan(&matched).Error; err != nil {
			t.Fatalf("count %q: %v", cond, err)
		}
		if matched != want {
			t.Fatalf("after the migration %q matches %d rows, want %d", cond, matched, want)
		}
	}
	if !db.Migrator().HasColumn("nasub_channel_placement", "key_stale_at") {
		t.Fatal("the column was not added")
	}
	var n int64
	if err := db.Model(&common.Migration{}).Where("version = ?", version).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Fatalf("migration %s left %d completion rows, want exactly 1", version, n)
	}
}
