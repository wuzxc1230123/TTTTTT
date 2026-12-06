package channels

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// 复刻台账收尾（FinishResyncJob）：孤儿明细落独立 TEXT 列（[{pool_id,id,name}]
// JSON），error 只放短摘要——error 是 512 字符的列，名单一多写入即溢出
// （MySQL 严格模式报错，此前调用点吞错，任务行卡 running）；写入失败记日志
// 不静默。孤儿多到极端也不溢出：error 恒为短摘要，明细完整在 orphans 列。
var resyncJobDBRun atomic.Int64

func TestFinishResyncJobPersistsOrphans(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), resyncJobDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.ResyncJob{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	job := models.ResyncJob{State: "running", StartedAt: 1}
	if err := db.Create(&job).Error; err != nil {
		t.Fatalf("seed job: %v", err)
	}

	// 300 条孤儿：error 若拼全名单早就溢出 512——现在恒为短摘要，明细完整。
	orphans := make([]map[string]any, 0, 300)
	for i := 0; i < 300; i++ {
		orphans = append(orphans, map[string]any{"pool_id": 7, "id": 1000 + i,
			"name": fmt.Sprintf("ch-%04d-some-long-generated-name", i)})
	}
	raw, err := json.Marshal(orphans)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	FinishResyncJob(context.Background(), db, int(job.Id), "done",
		"发现疑似本系统的站点孤儿 300 条（远端有、本地无归属），详见失联渠道页", string(raw), 300)

	var row models.ResyncJob
	if err := db.First(&row, "id = ?", job.Id).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if row.OrphanCount != 300 {
		t.Fatalf("orphan_count = %d, want 300", row.OrphanCount)
	}
	if len(row.Error) > 512 {
		t.Fatalf("error 列 %d 字符超出列宽——短摘要被名单撑爆了", len(row.Error))
	}
	if !strings.Contains(row.Error, "详见失联渠道页") {
		t.Fatalf("error 应指向孤儿列表所在页: %q", row.Error)
	}
	var back []map[string]any
	if err := json.Unmarshal([]byte(row.Orphans), &back); err != nil {
		t.Fatalf("orphans 列不是合法 JSON: %v (%s…)", err, truncateStr(row.Orphans, 80))
	}
	if len(back) != 300 {
		t.Fatalf("orphans 列 %d 条, want 300（明细不截断）", len(back))
	}
	if !strings.Contains(row.Orphans, `"pool_id":7`) {
		t.Fatalf("orphans 明细缺 pool_id: %s…", truncateStr(row.Orphans, 80))
	}
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
