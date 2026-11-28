package models

import (
	"go-admin/common/models"
)

// Pool is one new-api the system submits channels to. Sync-only (design doc
// D6): it has no database connection of any kind, so what remains of the
// source system's pool record is the management API's address and PAT, plus
// the optional key-probe DSN — a separate read-only role that may read the
// key column, for per-key tests on multi-key OpenRouter channels.
//
// Pat is sealed with the master key's NewAPI subkey, AAD-bound to
// "pool:<id>:pat"; it is never sent back to a page. LoginSession is the
// site's dashboard login session (access token + rotating refresh cookie),
// sealed the same way with AAD "pool:<id>:login_session" — persisting it
// keeps the connector on ONE login session across restarts, instead of
// minting a permanent one per restart against the site's concurrent-session
// cap. Version is the optimistic lock and the change detector: a save under
// a stale version is refused. QuotaPerUnit is cached from the pool's public
// /api/status, for converting used_quota into dollars.
type Pool struct {
	models.Model
	Name         string  `gorm:"size:40;uniqueIndex"`
	BaseUrl      string  `gorm:"size:255;uniqueIndex"`
	Pat          []byte  // AES-GCM, AAD pool:<id>:pat
	LoginSession []byte  // AES-GCM, AAD pool:<id>:login_session（站点登录会话，连接器自动续期）
	Dialect      string  `gorm:"size:20;default:newapi"` // 站点方言：newapi / subapi（设计文档 pool-dialect-design.md）
	AcceptNew    bool    // off: keep pushing to channels already placed, take no new ones
	QuotaPerUnit float64 `gorm:"type:decimal(18,6)"`
	Version      int     `` // optimistic lock
	UpdatedBy    int
	models.ControlBy
	models.ModelTime
}

func (*Pool) TableName() string    { return "nasub_pool" }
func (e *Pool) GetId() interface{} { return e.Id }
