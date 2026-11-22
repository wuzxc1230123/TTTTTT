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
	IP        string
	UA        string
}

// Write stores r, best effort: an error is returned to the caller's log, not
// to whoever made the event happen.
func Write(parent context.Context, orm *gorm.DB, r Record) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer cancel()
	detail, err := json.Marshal(r.Detail)
	if err != nil {
		detail = []byte("{}")
	}
	return orm.WithContext(ctx).Create(&models.AuditLog{
		ActorId: r.ActorID, ActorName: r.ActorName, Action: r.Action,
		TargetType: r.Target, TargetId: r.TargetID, Success: r.Success,
		Detail: detail, Ip: r.IP, UserAgent: r.UA,
	}).Error
}
