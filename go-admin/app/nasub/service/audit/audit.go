// Package audit writes the module's domain events. The framework's
// sys_operate_log keeps the API view; this table keeps what the business and
// the suppliers need — every write, the data reads of a logged-in user, the
// worker's system actions, and every refusal the guards produce.
//
// A record never holds a password, key, PAT or DSN, and any text that came
// from new-api is masked before it gets here (newapi.MaskKeys). Writing is
// detached from the request (WithoutCancel, 5s): losing a response to a slow
// audit row would be worse than losing the row, which only says what already
// happened.
package audit

import (
	"context"
	"encoding/json"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// Detail is the fixed shape of the JSON column: the request's facts plus what
// the caller adds. Keys with a nil value are dropped.
type Detail map[string]any

// Record is one domain event. ActorName is "system" for the worker.
type Record struct {
	ActorID   int
	ActorName string
	Action    string
	Target    string // type or route pattern, "" for none
	TargetID  string
	Success   bool
	Detail    Detail
}

// Column widths of nasub_audit_log, in characters (MySQL 的 VARCHAR 按字符计，
// 不是字节)。超长一律截断而不是让插入失败：一次上号命中十几个模板时，
// 逗号拼接的渠道 id 曾撑破 target_id，整行审计就这样丢了——调用方都按
// best effort 忽略错误，没有人会发现。
const (
	maxActorName = 128
	maxAction    = 64
	maxTarget    = 32
	maxTargetID  = 64
)

// Write stores r, best effort: an error is returned to the caller's log, not
// to whoever made the event happen.
func Write(parent context.Context, orm *gorm.DB, r Record) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer cancel()
	detail, err := json.Marshal(r.Detail)
	if err != nil {
		detail = []byte("{}")
	}
	if err := orm.WithContext(ctx).Create(&models.AuditLog{
		ActorId: r.ActorID, ActorName: clip(r.ActorName, maxActorName), Action: clip(r.Action, maxAction),
		TargetType: clip(r.Target, maxTarget), TargetId: clip(r.TargetID, maxTargetID), Success: r.Success,
		Detail: detail,
	}).Error; err != nil {
		// 丢行的唯一信号：调用方都按 best effort 忽略返回值，计数不增就没人
		// 会知道审计在漏（metrics.go）。
		auditWriteFailures.Inc()
		return err
	}
	return nil
}

// clip cuts a text to at most max characters; shorter text comes back as is.
func clip(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}
