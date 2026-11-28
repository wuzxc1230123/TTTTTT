package audit

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// Page 是审计表唯一的读侧：按人/动作/目标/结果/时间过滤，时间倒序分页。

// go test -count=N 会在同一进程里重跑同一测试，共享内存库按名字复用会让
// 第二遍撞上第一遍的数据——每次开库给一份全新的（序号递增）。
var pageDBRun atomic.Int64

func TestPageFiltersAndOrder(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), pageDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.AuditLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	seed := []models.AuditLog{
		{ActorId: 1, ActorName: "admin", Action: "channel.create", TargetType: "channel", TargetId: "9", Success: true, Detail: []byte(`{"count":2}`)},
		{ActorId: 2, ActorName: "supplier-a", Action: "channel.create", TargetType: "channel", TargetId: "10", Success: false},
		{ActorId: 1, ActorName: "admin", Action: "pool.test", TargetType: "pool", TargetId: "", Success: true},
	}
	// created_at 错开：倒序断言才有意义
	base := time.Now()
	for i := range seed {
		seed[i].CreatedAt = base.Add(-time.Duration(3-i) * time.Minute)
		if err := db.Create(&seed[i]).Error; err != nil {
			t.Fatalf("seed row %d: %v", i, err)
		}
	}

	all, n, err := Page(db, PageQuery{})
	if err != nil || int(n) != 3 || len(all) != 3 {
		t.Fatalf("Page() = %d rows, count %d, err %v; want 3/3/nil", len(all), n, err)
	}
	if all[0].Action != "pool.test" {
		t.Errorf("newest row = %s, want pool.test (时间倒序)", all[0].Action)
	}
	if all[2].Detail == nil {
		t.Error("detail column lost in scan")
	}

	byName, n, err := Page(db, PageQuery{ActorName: "supp"})
	if err != nil || int(n) != 1 || len(byName) != 1 || byName[0].ActorName != "supplier-a" {
		t.Fatalf("actor filter = %v/%d/%v, want supplier-a/1/nil", byName, n, err)
	}
	byFail, n, err := Page(db, PageQuery{Success: "0"})
	if err != nil || int(n) != 1 || byFail[0].Success {
		t.Fatalf("success=0 filter = %v/%d/%v, want the failed row", byFail, n, err)
	}
	byTarget, n, err := Page(db, PageQuery{Target: "pool"})
	if err != nil || int(n) != 1 || byTarget[0].TargetType != "pool" {
		t.Fatalf("target filter = %v/%d/%v", byTarget, n, err)
	}
	window, n, err := Page(db, PageQuery{Start: base.Add(-2 * time.Minute).Unix()})
	if err != nil || int(n) != 2 {
		t.Fatalf("start filter = %d rows/%d/%v, want the 2 newest", len(window), n, err)
	}

	paged, n, err := Page(db, PageQuery{PageIndex: 2, PageSize: 2})
	if err != nil || int(n) != 3 || len(paged) != 1 {
		t.Fatalf("page 2 of size 2 = %d rows, count %d, err %v; want 1/3/nil", len(paged), n, err)
	}
}
