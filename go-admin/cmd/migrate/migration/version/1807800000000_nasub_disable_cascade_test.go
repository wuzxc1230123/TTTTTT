package version

import (
	"testing"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 迁移后：两条接口就位；已经能启停分组或模板的角色同步拿到预览与级联停用
// ——已有的行不重复、同时握着两条启停的角色也只授一次、没有启停权限的角色
// 一条不涨；重放幂等。
func TestDisableCascadeMigrationSeedsEverything(t *testing.T) {
	db := openBroadcastTables(t)
	policy := func(role, path, method string) {
		t.Helper()
		if err := db.Exec("INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) VALUES ('p', ?, ?, ?, '', '', '')",
			role, path, method).Error; err != nil {
			t.Fatalf("seed policy: %v", err)
		}
	}
	const groupStatus, tplStatus = "/api/v1/nasub/channel-groups/:id/status", "/api/v1/nasub/templates/:id/status"
	policy("group_ops", groupStatus, "PUT")
	policy("tpl_ops", tplStatus, "PUT")
	policy("both_ops", groupStatus, "PUT")
	policy("both_ops", tplStatus, "PUT")
	policy("reader", "/api/v1/nasub/channel-groups", "GET")
	policy("group_ops", nasubDisableImpactPath, "GET") // 早就有预览：不重复授

	const version = "1807800000000"
	if err := _1807800000000NasubDisableCascade(db, version); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var done int64
	db.Model(&common.Migration{}).Where("version = ?", version).Count(&done)
	if done != 1 {
		t.Fatalf("migration left %d completion rows, want exactly 1", done)
	}
	for id, want := range map[int]string{nasubDisableApiBase: nasubDisableImpactPath, nasubDisableApiBase + 1: nasubDisableCascadePath} {
		var api adminmodels.SysApi
		if err := db.First(&api, "id = ?", id).Error; err != nil || api.Path != want || api.Title == "" {
			t.Fatalf("api %d = %+v, %v; want path %q", id, api, err, want)
		}
	}
	held := func(role, path, method string) int64 {
		t.Helper()
		var n int64
		if err := db.Table("casbin_rule").Where("v0 = ? AND v1 = ? AND v2 = ?", role, path, method).Count(&n).Error; err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}
	for _, role := range []string{"group_ops", "tpl_ops", "both_ops"} {
		if got := held(role, nasubDisableImpactPath, "GET"); got != 1 {
			t.Fatalf("%s holds the preview %d times, want once", role, got)
		}
		if got := held(role, nasubDisableCascadePath, "POST"); got != 1 {
			t.Fatalf("%s holds the cascade %d times, want once", role, got)
		}
	}
	for _, got := range []int64{held("reader", nasubDisableImpactPath, "GET"), held("reader", nasubDisableCascadePath, "POST")} {
		if got != 0 {
			t.Fatalf("a role that cannot toggle a group/template was granted the cascade %d times", got)
		}
	}

	// 幂等：抹掉版本记录重放，行数不翻倍。
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	if err := _1807800000000NasubDisableCascade(db, version); err != nil {
		t.Fatalf("re-run: %v", err)
	}
	if got := held("both_ops", nasubDisableCascadePath, "POST"); got != 1 {
		t.Fatalf("after the re-run both_ops holds the cascade %d times, want once", got)
	}
	var apis int64
	db.Model(&adminmodels.SysApi{}).Where("id >= ?", nasubDisableApiBase).Count(&apis)
	if apis != 2 {
		t.Fatalf("api rows after the re-run = %d, want 2", apis)
	}
	db.Model(&common.Migration{}).Where("version = ?", version).Count(&done)
	if done != 1 {
		t.Fatalf("completion rows after the re-run = %d, want 1", done)
	}
}
