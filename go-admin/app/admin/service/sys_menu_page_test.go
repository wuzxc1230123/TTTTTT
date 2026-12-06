package service

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/admin/models"
	"go-admin/app/admin/service/dto"
	cModels "go-admin/common/models"
)

// GetPage builds the list as a forest out of the rows the query returned. A
// search keeps only the matching rows, so most of them have a parent that is
// not on the page; those have to lead a tree of their own instead of being
// dropped, or nothing but a top-level menu could ever be found.
func TestGetPageKeepsMatchedRowsWhoseParentDidNotMatch(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&models.SysMenu{}, &models.SysApi{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	root := models.SysMenu{MenuName: "system", Title: "系统管理", MenuType: cModels.Directory, Visible: "1"}
	page := models.SysMenu{MenuName: "user", Title: "用户管理", MenuType: cModels.Menu, Visible: "1"}
	hidden := models.SysMenu{MenuName: "role", Title: "角色管理", MenuType: cModels.Menu, Visible: "2"}
	button := models.SysMenu{MenuName: "user-add", Title: "用户新增", MenuType: cModels.Button, Visible: "1"}
	for _, m := range []*models.SysMenu{&root, &page, &hidden, &button} {
		if err := db.Create(m).Error; err != nil {
			t.Fatalf("create %s: %v", m.MenuName, err)
		}
	}
	page.ParentId, hidden.ParentId, button.ParentId = root.MenuId, root.MenuId, page.MenuId
	for _, m := range []*models.SysMenu{&page, &hidden, &button} {
		if err := db.Save(m).Error; err != nil {
			t.Fatalf("save %s: %v", m.MenuName, err)
		}
	}

	titles := func(c *dto.SysMenuGetPageReq) []string {
		t.Helper()
		e := &SysMenu{}
		e.Orm = db
		var got []models.SysMenu
		e.GetPage(c, &got)
		var out []string
		var walk func(ms []models.SysMenu)
		walk = func(ms []models.SysMenu) {
			for _, m := range ms {
				out = append(out, m.Title)
				walk(m.Children)
			}
		}
		walk(got)
		return out
	}
	equal := func(got, want []string) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}

	// Unfiltered: the stored tree, top to bottom.
	if got := titles(&dto.SysMenuGetPageReq{}); !equal(got, []string{"系统管理", "用户管理", "用户新增", "角色管理"}) {
		t.Fatalf("unfiltered titles = %v", got)
	}
	// By name: the matched menu and its matched child, led by the menu.
	if got := titles(&dto.SysMenuGetPageReq{Title: "用户"}); !equal(got, []string{"用户管理", "用户新增"}) {
		t.Fatalf("title=用户 titles = %v, want [用户管理 用户新增]", got)
	}
	// By visibility: the hidden menu stands on its own.
	if got := titles(&dto.SysMenuGetPageReq{Visible: 2}); !equal(got, []string{"角色管理"}) {
		t.Fatalf("visible=2 titles = %v, want [角色管理]", got)
	}
	// A button alone: found, and no longer swallowed by its unlisted parent.
	if got := titles(&dto.SysMenuGetPageReq{Title: "新增"}); !equal(got, []string{"用户新增"}) {
		t.Fatalf("title=新增 titles = %v, want [用户新增]", got)
	}
}
