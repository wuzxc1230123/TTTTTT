package version

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	nasubmodels "go-admin/app/nasub/models"
	common "go-admin/common/models"
)

// 种子的守卫：名单本身要过 service 侧的同一条规则（名字合法、不重复、
// 不超上限、类型都在号段内），跑两遍不改管理员的配置。名单内容变了
// （页面增删不会动这份迁移，只有改这份文件才会）时这些断言仍然成立。
func TestTypeModelsSeedData(t *testing.T) {
	if len(typeModelsSeed) != len(nasubmodels.AllowedChannelTypes) {
		t.Fatalf("seed covers %d types, want %d", len(typeModelsSeed), len(nasubmodels.AllowedChannelTypes))
	}
	for _, channelType := range nasubmodels.AllowedChannelTypes {
		names, ok := typeModelsSeed[channelType]
		if !ok {
			t.Fatalf("type %d missing from seed", channelType)
		}
		if len(names) == 0 {
			t.Fatalf("type %d: empty seed list", channelType)
		}
		if len(names) > 200 { // 与 service.maxTypeModels 同一条上限
			t.Fatalf("type %d: %d models exceeds the 200 cap", channelType, len(names))
		}
		seen := map[string]bool{}
		for _, name := range names {
			if name == "" || strings.TrimSpace(name) != name {
				t.Fatalf("type %d: blank/untrimmed name %q", channelType, name)
			}
			if strings.ContainsAny(name, ", \t\n") {
				t.Fatalf("type %d: name %q contains comma or whitespace", channelType, name)
			}
			if n := utf8.RuneCountInString(name); n > 128 {
				t.Fatalf("type %d: name %q is %d runes, max 128", channelType, name, n)
			}
			if seen[name] {
				t.Fatalf("type %d: duplicate name %q", channelType, name)
			}
			seen[name] = true
		}
	}
}

// 迁移行为：空表种上 8 行；重跑（部分失败恢复）不重复、不改管理员改过的值。
func TestTypeModelsSeedMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&nasubmodels.TypeModels{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	if err := _1797400000000NasubTypeModelsSeed(db, "1797400000000"); err != nil {
		t.Fatalf("run: %v", err)
	}
	var rows []nasubmodels.TypeModels
	if err := db.Order("channel_type").Find(&rows).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(rows) != len(nasubmodels.AllowedChannelTypes) {
		t.Fatalf("seeded %d rows, want %d", len(rows), len(nasubmodels.AllowedChannelTypes))
	}
	for _, row := range rows {
		want := strings.Join(typeModelsSeed[row.ChannelType], ",")
		if row.Models != want {
			t.Fatalf("type %d: stored %q, want %q", row.ChannelType, row.Models, want)
		}
	}

	// 管理员先把 Anthropic 改成自定义清单，再模拟部分失败恢复（版本行丢
	// 失、其余行已种）：重跑不得覆盖，也不得重复插行
	custom := "claude-custom-1,claude-custom-2"
	if err := db.Model(&nasubmodels.TypeModels{}).Where("channel_type = ?", 14).
		Update("models", custom).Error; err != nil {
		t.Fatalf("customize: %v", err)
	}
	if err := db.Exec("DELETE FROM sys_migration WHERE version = '1797400000000'").Error; err != nil {
		t.Fatalf("drop version row: %v", err)
	}
	if err := _1797400000000NasubTypeModelsSeed(db, "1797400000000"); err != nil {
		t.Fatalf("re-run: %v", err)
	}
	var kept nasubmodels.TypeModels
	if err := db.Where("channel_type = ?", 14).First(&kept).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if kept.Models != custom {
		t.Fatalf("re-run overwrote admin config: %q", kept.Models)
	}
	var count int64
	if err := db.Model(&nasubmodels.TypeModels{}).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != int64(len(nasubmodels.AllowedChannelTypes)) {
		t.Fatalf("re-run inserted extra rows: %d", count)
	}
	var mig int64
	if err := db.Model(&common.Migration{}).Where("version = ?", "1797400000000").Count(&mig).Error; err != nil {
		t.Fatalf("migration rows: %v", err)
	}
	if mig != 1 {
		t.Fatalf("migration rows: %d (re-run must not double-record)", mig)
	}
}
