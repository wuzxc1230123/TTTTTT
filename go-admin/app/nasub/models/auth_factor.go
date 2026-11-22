package models

import "time"

// AuthFactor is one second factor of a sys_user: a TOTP enrollment, a
// passkey credential or (kind backup, several rows) a one-time recovery
// code. Secret and Lookup are ciphertext under the master key's TOTP
// subkey; the design keeps A2/A6's shapes, both old user tables' factors
// map onto the one user id through the importer's map.
type AuthFactor struct {
	Id         int    `gorm:"primaryKey;autoIncrement"`
	UserId     int    `gorm:"size:11;index"` // sys_user.id
	Kind       string `gorm:"size:16"`       // totp, passkey, backup
	Lookup     []byte // credential id / SHA-256 of a recovery code
	Secret     []byte // TOTP secret / passkey JSON, sealed
	LastStep   int64  `gorm:"size:11"` // TOTP replay guard
	LastUsedAt int64  `gorm:"size:11"` // Unix seconds, 0 never
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

func (*AuthFactor) TableName() string { return "nasub_auth_factor" }
