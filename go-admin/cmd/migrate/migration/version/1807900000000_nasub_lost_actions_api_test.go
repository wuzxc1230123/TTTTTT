package version

import (
	"testing"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 迁移后：两条裁决动作各有一行 sys_api，能被角色管理看到；不发任何策略
// ——已有角色的权限一条不涨；重放幂等。
func TestLostActionsMigrationRegistersWithoutGranting(t *testing.T) {
	db := openBroadcastTables(t)
	if err := db.Exec("INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) VALUES ('p', ?, ?, ?, '', '', '')",
		"lost_ops", "/api/v1/nasub/channels/lost-sync", "GET").Error; err != nil {
		t.Fatalf("seed policy: %v", err)
	}

	const version = "1807900000000"
	if err := _1807900000000NasubLostActionsApi(db, version); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var done int64
	db.Model(&common.Migration{}).Where("version = ?", version).Count(&done)
	if done != 1 {
		t.Fatalf("migration left %d completion rows, want exactly 1", done)
	}
	for id, want := range map[int]string{nasubLostActionApiBase: nasubAdoptRemotePath, nasubLostActionApiBase + 1: nasubReassertPath} {
		var api adminmodels.SysApi
		if err := db.First(&api, "id = ?", id).Error; err != nil || api.Path != want || api.Action != "POST" || api.Title == "" {
			t.Fatalf("api %d = %+v, %v; want POST %q with a title", id, api, err, want)
		}
	}
	var policies int64
	if err := db.Table("casbin_rule").Count(&policies).Error; err != nil {
		t.Fatalf("count policies: %v", err)
	}
	if policies != 1 {
		t.Fatalf("the migration wrote %d policies, want only the one the test seeded", policies)
	}

	// 幂等：抹掉版本记录重放，行数不翻倍。
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	if err := _1807900000000NasubLostActionsApi(db, version); err != nil {
		t.Fatalf("re-run: %v", err)
	}
	var apis int64
	db.Model(&adminmodels.SysApi{}).Where("id IN ?", []int{nasubLostActionApiBase, nasubLostActionApiBase + 1}).Count(&apis)
	if apis != 2 {
		t.Fatalf("api rows after the re-run = %d, want 2", apis)
	}
	db.Model(&common.Migration{}).Where("version = ?", version).Count(&done)
	if done != 1 {
		t.Fatalf("completion rows after the re-run = %d, want 1", done)
	}
}
