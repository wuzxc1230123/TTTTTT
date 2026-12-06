package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

func openSysApiTable(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysApi{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// The three rows are reproduced from config/db.sql as shipped; the static
// handler is the auto-registered kind the migration must leave alone.
func seedSysApiTitles(t *testing.T, db *gorm.DB) {
	t.Helper()
	rows := []adminmodels.SysApi{
		{Id: 153, Handle: "SysRole.Update2Status-fm", Path: "/api/v1/role-status", Action: "PUT"},
		{Id: 154, Handle: "SysUser.ResetPwd-fm", Path: "/api/v1/user/pwd/reset", Action: "PUT"},
		{Id: 155, Handle: "SysUser.UpdateStatus-fm", Path: "/api/v1/user/status", Action: "PUT"},
		{Id: 158, Handle: "createStaticHandler", Path: "/static/*filepath", Action: "HEAD"},
		{Id: 900, Handle: "renamed", Title: "停用账号", Type: "SYS", Path: "/api/v1/user/status", Action: "PUT"},
		{Id: 901, Handle: "other-action", Path: "/api/v1/user/status", Action: "GET"},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func TestSysApiUserTitlesFillTheBlanksTheSeedShips(t *testing.T) {
	db := openSysApiTable(t)
	seedSysApiTitles(t, db)
	const version = "1804400000000"
	if err := _1804400000000SysApiUserTitles(db, version); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// The runner never calls an applied version again (sys_migration.version
	// is unique); replaying the body says whether it would be safe if it did.
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	if err := _1804400000000SysApiUserTitles(db, version); err != nil {
		t.Fatalf("replay: %v", err)
	}
	want := map[int][2]string{
		153: {"角色状态变更", "BUS"},
		154: {"用户密码重置", "BUS"},
		155: {"用户状态变更", "BUS"},
		// not a business endpoint: untouched
		158: {"", ""},
		// a title the user wrote themselves: untouched
		900: {"停用账号", "SYS"},
		// same path, another action: untouched
		901: {"", ""},
	}
	var rows []adminmodels.SysApi
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatalf("read back: %v", err)
	}
	if len(rows) != len(want) {
		t.Fatalf("%d rows, want %d", len(rows), len(want))
	}
	for _, r := range rows {
		if r.Title != want[r.Id][0] || r.Type != want[r.Id][1] {
			t.Errorf("api %d = %q/%q, want %q/%q", r.Id, r.Title, r.Type, want[r.Id][0], want[r.Id][1])
		}
	}
	var applied int64
	if err := db.Model(&common.Migration{}).Where("version = ?", version).Count(&applied).Error; err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	if applied != 1 {
		t.Fatalf("migration recorded %d times, want exactly one row", applied)
	}
}
