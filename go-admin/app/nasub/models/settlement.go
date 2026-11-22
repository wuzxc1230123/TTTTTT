package models

import (
	"time"

	"go-admin/common/models"
)

// Settlement is one payment recorded against a supplier: append-only, no
// update or delete path exists. AmountUsd is THAT payment's amount (增量口径)
// and the settled total reads as the rows' SUM. PaidAt is the payment's own
// period timestamp (补记历史期间时用)；nil means paid as recorded, so period
// filters read COALESCE(paid_at, created_at). A reversal row carries a
// negative amount and ReversesId of the row it undoes (partially or whole);
// settled still reads as the plain SUM, so a reversal simply nets out.
type Settlement struct {
	models.Model
	UserId           int        // sys_user.id; must have a PortalProfile
	AmountUsd        float64    `gorm:"type:decimal(18,6)"`
	Note             string     `gorm:"size:255"`
	PaidAt           *time.Time // 结算期间（nil = 录入即期间）
	ReversesId       int        `gorm:"index"` // >0: 本行冲销那一行（金额为负）；0: 普通结账
	models.ControlBy            // CreateBy is who recorded the payment
	models.ModelTime
}

func (*Settlement) TableName() string    { return "nasub_settlement" }
func (e *Settlement) GetId() interface{} { return e.Id }

// ApiToken is a supplier's program API credential ("ptl_" prefix in the
// clear). Only TokenHash (SHA-256) is stored; Hint is the few characters a
// page may show. LastUsedAt/ExpiresAt are Unix seconds; zero expiry never
// expires. A token's owner must have a PortalProfile, and a disabled owner's
// tokens fail at once.
type ApiToken struct {
	models.Model
	UserId     int    `gorm:"index"`
	Name       string `gorm:"size:128"`
	TokenHash  string `gorm:"size:64;uniqueIndex"`
	Hint       string `gorm:"size:16"`
	ExpiresAt  int64
	LastUsedAt int64
	models.ControlBy
	models.ModelTime
}

func (*ApiToken) TableName() string    { return "nasub_api_token" }
func (e *ApiToken) GetId() interface{} { return e.Id }


