// Package requestlog keeps the pools' request logs in the app database for
// the「供货管理 · 请求日志」page, which reads them 人 → 主表（上传批次）→ 明细.
//
// The worker copies the logs off each pool's /api/log/export stream (Syncer),
// keeps an hour rollup for the main table (RollupRound), and drops everything
// past the retention (Maintain). The copy is for querying only: settlement
// stays on the channel snapshot and the bills, and nothing here feeds a money
// figure.
//
// sync.go states the window protocol. The short version: a pool's cursor is
// stored in the same transaction as the rows that earned it, the start of
// every window is re-read, and the detail key drops the second copy — so a
// crash re-reads a little and never skips.
package requestlog

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"go-admin/app/nasub/service/connection"
	ext "go-admin/config"
)

// The retention the page is designed around. KeepDays may be configured
// lower, never higher: the partition maintenance and the query range caps
// both assume nothing older than this exists. The numbers live in config so
// the settings validation and the storage agree without one importing the other's module.
const (
	DefaultKeepDays = ext.DefaultRequestLogKeepDays
	MaxKeepDays     = ext.MaxRequestLogKeepDays
)

// The query range cap, in seconds: one number for the page — a query spans
// at most the retention, by model or not. (A query that filters by model
// reads the detail rows, the rollup having no model grain, so one that asks
// for the whole retention is the slow kind; the cap only keeps it from being
// wider than what is stored anyway.)
const maxRange = MaxKeepDays * 24 * 3600

// badRequest is the caller's own mistake (a time range the page refuses): the
// API layer answers 400 with the text, as it does for the other nasub reads
// (connection.Error is what clientErr recognises).
func badRequest(format string, args ...any) error {
	return &connection.Error{Status: 400, Msg: fmt.Sprintf(format, args...)}
}

// detailTable is the one of the three tables whose name raw SQL has to spell
// (the partition statements).
const detailTable = "nasub_request_log"

// Scope is what the caller may see, in the shape channels.Caller.Scope()
// answers: one owner set (a supplier, a master agent's family), one owner, an
// admin's own chain, or nothing at all (all data). Callers set exactly one
// form. The log tables key on the owner alone — they carry no admin_id — so
// the own-chain form is resolved to the owners it covers.
type Scope struct {
	UserIDs []int64
	UserID  int64
	AdminID int64
}

// owners answers the owner_user_id set the scope allows, nil for all data.
func (s Scope) owners(ctx context.Context, orm *gorm.DB) ([]int64, error) {
	switch {
	case len(s.UserIDs) > 0:
		return s.UserIDs, nil
	case s.UserID > 0:
		return []int64{s.UserID}, nil
	case s.AdminID > 0:
		// An admin's own chain is the owners of the channels they created,
		// deleted channels included: a deleted channel's history stays on its
		// batch, and the chain that created it may still read it.
		var ids []int64
		err := orm.WithContext(ctx).Table("nasub_channel").
			Where("admin_id = ?", s.AdminID).Distinct().Pluck("owner_user_id", &ids).Error
		return ids, err
	}
	return nil, nil
}

// allowed is owners with the empty case made explicit: none is true for a
// restricted scope that covers nobody (an admin whose own chain has no
// channel yet). Callers must answer "nothing" to it — a nil owner set read
// as "no filter" would hand that caller every row in the table.
func (s Scope) allowed(ctx context.Context, orm *gorm.DB) (ids []int64, none bool, err error) {
	if s.restricted() == false {
		return nil, false, nil
	}
	ids, err = s.owners(ctx, orm)
	return ids, err == nil && len(ids) == 0, err
}

// checkRange refuses a time range the page cannot serve: an empty or inverted
// one, or one wider than limit seconds.
func checkRange(start, end, limit int64) error {
	if start <= 0 || end <= 0 || end <= start {
		return badRequest("时间范围无效")
	}
	if end-start > limit {
		return badRequest("时间范围最多 %d 天", limit/(24*3600))
	}
	return nil
}
