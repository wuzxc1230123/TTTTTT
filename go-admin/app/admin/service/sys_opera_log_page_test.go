package service

import (
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/admin/models"
	"go-admin/app/admin/service/dto"
	"go-admin/common/global"
)

// 操作日志清单的过滤口径：操作者/地址 contains、状态 exact、时间窗左闭右
// 开，全部可叠加；排序固定操作时间倒序。都在一个真查询里才有意义，这里
// 用内存 sqlite 把每条筛选落到 SQL 上验证。
func TestSysOperaLogGetPageFilters(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&models.SysOperaLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	rows := []models.SysOperaLog{
		{OperName: "admin", OperUrl: "/api/v1/sys-user", Status: global.OperaStatusEnabled,
			OperTime: time.Unix(1700000100, 0)},
		{OperName: "gys", OperUrl: "/api/v1/nasub/supply", Status: global.OperaStatusEnabled,
			OperTime: time.Unix(1700000200, 0)},
		{OperName: "gys", OperUrl: "/api/v1/sys-role", Status: global.OperaStatusDisabled,
			OperTime: time.Unix(1700000300, 0)},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatalf("create row %d: %v", i, err)
		}
	}

	names := func(c *dto.SysOperaLogGetPageReq) []string {
		t.Helper()
		e := &SysOperaLog{}
		e.Orm = db
		var got []models.SysOperaLog
		var count int64
		if err := e.GetPage(c, &got, &count); err != nil {
			t.Fatalf("GetPage: %v", err)
		}
		if count != int64(len(got)) {
			t.Fatalf("count = %d, got %d rows", count, len(got))
		}
		out := make([]string, 0, len(got))
		for _, r := range got {
			out = append(out, r.OperName+" "+r.OperUrl)
		}
		return out
	}
	equal := func(got, want []string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("got %v, want %v", got, want)
			}
		}
	}

	// 无条件：全部三行，操作时间倒序。
	equal(names(&dto.SysOperaLogGetPageReq{}), []string{
		"gys /api/v1/sys-role", "gys /api/v1/nasub/supply", "admin /api/v1/sys-user"})

	// 操作者 contains。
	equal(names(&dto.SysOperaLogGetPageReq{OperName: "gy"}), []string{
		"gys /api/v1/sys-role", "gys /api/v1/nasub/supply"})

	// 地址 contains。
	equal(names(&dto.SysOperaLogGetPageReq{OperUrl: "sys-"}), []string{
		"gys /api/v1/sys-role", "admin /api/v1/sys-user"})

	// 状态 exact。
	equal(names(&dto.SysOperaLogGetPageReq{Status: global.OperaStatusDisabled}), []string{
		"gys /api/v1/sys-role"})

	// 时间窗：左闭右开，两端同时生效。
	equal(names(&dto.SysOperaLogGetPageReq{Start: 1700000100, End: 1700000201}), []string{
		"gys /api/v1/nasub/supply", "admin /api/v1/sys-user"})
	equal(names(&dto.SysOperaLogGetPageReq{Start: 1700000101, End: 1700000200}), nil)

	// 叠加：操作者 + 状态。
	equal(names(&dto.SysOperaLogGetPageReq{OperName: "gys", Status: global.OperaStatusEnabled}), []string{
		"gys /api/v1/nasub/supply"})
}
