package models

import (
	"encoding/json"

	"go-admin/common/models"
)

// AuditLog is a domain event: every write, the data reads of a logged-in
// user, the system actions of the push worker (actor "system"), and every
// refusal the guard and the role checks produce. Detail carries the fixed
// fields (http_method, http_route, http_status, query, error) plus what the
// handler adds — never a password, key, PAT or DSN, and any text that came
// from new-api goes through newapi.MaskKeys first (design doc §4.8).
//
// ActorId is a sys_user.id: the old actor_type split went away when the two
// user tables merged. The IP index is a MySQL prefix index, built by the
// migration (a column tag cannot say it portably).
type AuditLog struct {
	models.Model
	ActorId      int    `gorm:"index"`
	ActorName    string `gorm:"size:128"`
	Action       string `gorm:"size:64;index"`
	TargetType   string `gorm:"size:32"`
	TargetId     string `gorm:"size:64"`
	Success      bool
	Detail       json.RawMessage `gorm:"type:json"`
	Ip           string          `gorm:"size:64"`
	ForwardedFor string          `gorm:"size:255"`
	UserAgent    string          `gorm:"size:255"`
	models.ControlBy
	models.ModelTime
}

func (*AuditLog) TableName() string    { return "nasub_audit_log" }
func (e *AuditLog) GetId() interface{} { return e.Id }
