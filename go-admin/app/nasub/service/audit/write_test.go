package audit

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

var writeDBRun atomic.Int64

// 超长的列按字符截断，行照落：一次上号命中十几个模板时逗号拼接的渠道 id
// 撑破 target_id（64），此前整行插入失败、调用方按 best effort 忽略——审计
// 就这样静默丢了。字符数按 rune 计（MySQL 的 VARCHAR 按字符，不是字节）。
func TestWriteClipsColumnsInsteadOfLosingTheRow(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), writeDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.AuditLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	ids := make([]string, 40)
	for i := range ids {
		ids[i] = fmt.Sprint(10001 + i)
	}
	long := strings.Repeat("供", 80) // 240 字节、80 个字符
	for _, r := range []Record{
		{ActorID: 1, Action: "channel.create", Target: "channel", TargetID: strings.Join(ids, ","), Success: true},
		{ActorID: 1, Action: strings.Repeat("a", 70), Target: strings.Repeat("t", 40), TargetID: long, Success: false},
		{ActorID: 1, ActorName: strings.Repeat("供", 200), Action: "x", TargetID: "short", Success: true},
		{ActorID: 1, Action: "fits", Target: "channel", TargetID: "10001,10002", Success: true},
	} {
		if err := Write(context.Background(), db, r); err != nil {
			t.Fatalf("write %+v: %v", r, err)
		}
	}
	var rows []models.AuditLog
	if err := db.Order("id").Find(&rows).Error; err != nil || len(rows) != 4 {
		t.Fatalf("rows = %d, %v; want all four kept", len(rows), err)
	}
	if got := utf8.RuneCountInString(rows[0].TargetId); got != maxTargetID {
		t.Errorf("40 ids clipped to %d characters, want %d", got, maxTargetID)
	}
	if !strings.HasPrefix(rows[0].TargetId, "10001,10002,10003") {
		t.Errorf("the clipped target lost its head: %q", rows[0].TargetId)
	}
	if got := utf8.RuneCountInString(rows[1].Action); got != maxAction {
		t.Errorf("action clipped to %d characters, want %d", got, maxAction)
	}
	if got := utf8.RuneCountInString(rows[1].TargetType); got != maxTarget {
		t.Errorf("target type clipped to %d characters, want %d", got, maxTarget)
	}
	if got := utf8.RuneCountInString(rows[1].TargetId); got != maxTargetID {
		t.Errorf("CJK target id clipped to %d characters, want %d (characters, not bytes)", got, maxTargetID)
	}
	if got := utf8.RuneCountInString(rows[2].ActorName); got != maxActorName {
		t.Errorf("actor name clipped to %d characters, want %d", got, maxActorName)
	}
	if rows[3].TargetId != "10001,10002" || rows[3].Action != "fits" {
		t.Errorf("a fitting record was altered: %q / %q", rows[3].TargetId, rows[3].Action)
	}
}
