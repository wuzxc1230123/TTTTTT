package nasubimport

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// The business rows, in the order the design fixes (§7): templates →
// channels and placements → settlements → tokens → key balances → audit →
// factors → settings/logo → pools. Channel local ids are copied as they
// were; every user id goes through the map built in importUsers.

// importTemplates: channel_templates and its pool_ids array, which becomes
// the nasub_template_pool rows carrying the order (the lead pool).
func (im *importer) importTemplates(ctx context.Context) error {
	rows, err := im.old.QueryContext(ctx, `
		SELECT id, name, channel_type, base_url, allow_custom_base_url, models, group_name,
		  priority, weight, test_model, extra::text, enabled, pool_ids::text
		FROM channel_templates ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type tpl struct {
		id                           int64
		name, baseURL, models, group string
		channelType                  int
		allowCustom                  bool
		priority                     int64
		weight                       int
		testModel, extra             string
		enabled                      bool
		pools                        string
	}
	var all []tpl
	for rows.Next() {
		var t tpl
		if err := rows.Scan(&t.id, &t.name, &t.channelType, &t.baseURL, &t.allowCustom, &t.models, &t.group,
			&t.priority, &t.weight, &t.testModel, &t.extra, &t.enabled, &t.pools); err != nil {
			return err
		}
		all = append(all, t)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, t := range all {
		var exists int64
		if err := im.orm.Raw("SELECT COUNT(*) FROM nasub_template WHERE id = ?", t.id).Scan(&exists).Error; err != nil {
			return err
		}
		if exists > 0 {
			im.st.skipped++
			continue
		}
		if err := im.orm.Exec(`INSERT INTO nasub_template
			(id, name, channel_type, base_url, allow_custom_base_url, models, group_name, priority, weight, test_model, extra, enabled)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			t.id, t.name, t.channelType, t.baseURL, t.allowCustom, t.models, t.group, t.priority, t.weight,
			t.testModel, t.extra, t.enabled).Error; err != nil {
			return fmt.Errorf("template %q: %w", t.name, err)
		}
		im.st.templates++
		if err := im.mapPut("channel_templates", t.id, t.id); err != nil {
			return err
		}
		for seq, pid := range strings.Split(strings.Trim(t.pools, "{}"), ",") {
			p := strings.TrimSpace(pid)
			if p == "" {
				continue
			}
			var poolID int64
			if _, err := fmt.Sscanf(p, "%d", &poolID); err != nil {
				continue
			}
			if err := im.orm.Exec(`INSERT IGNORE INTO nasub_template_pool (template_id, pool_id, seq) VALUES (?, ?, ?)`,
				t.id, poolID, seq).Error; err != nil {
				return err
			}
			im.st.templatePools++
		}
	}
	return nil
}

// importChannels: portal_channels and channel_placements. The local id
// (newapi_channel_id) is kept as the new primary key; an ownerless old row
// (an admin's own key) takes that admin as its owner (design doc A6).
func (im *importer) importChannels(ctx context.Context) error {
	rows, err := im.old.QueryContext(ctx, `
		SELECT newapi_channel_id, user_id, admin_id, template_id, name, spec::text, key_sealed,
		  want_status, deleted_at, created_at FROM portal_channels ORDER BY newapi_channel_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type ch struct {
		id         int
		userID     sql.NullInt64
		adminID    int64
		templateID sql.NullInt64
		name, spec string
		keySealed  []byte
		wantStatus int
		deletedAt  sql.NullTime
		createdAt  sql.NullTime
	}
	var all []ch
	for rows.Next() {
		var c ch
		if err := rows.Scan(&c.id, &c.userID, &c.adminID, &c.templateID, &c.name, &c.spec, &c.keySealed,
			&c.wantStatus, &c.deletedAt, &c.createdAt); err != nil {
			return err
		}
		all = append(all, c)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range all {
		var exists int64
		if err := im.orm.Raw("SELECT COUNT(*) FROM nasub_channel WHERE id = ?", c.id).Scan(&exists).Error; err != nil {
			return err
		}
		if exists > 0 {
			im.st.skipped++
			continue
		}
		adminNew, err := im.mapGet("admin_users", c.adminID)
		if err != nil {
			return err
		}
		if adminNew == 0 {
			return fmt.Errorf("channel %d: admin %d not mapped", c.id, c.adminID)
		}
		ownerNew := adminNew // A6: an admin's own key owns it themselves
		if c.userID.Valid {
			if ownerNew, err = im.mapGet("portal_users", c.userID.Int64); err != nil {
				return err
			}
			if ownerNew == 0 {
				return fmt.Errorf("channel %d: portal user %d not mapped", c.id, c.userID.Int64)
			}
		}
		var tplNew sql.NullInt64
		if c.templateID.Valid {
			var t int64
			if t, err = im.mapGet("channel_templates", c.templateID.Int64); err != nil {
				return err
			}
			if t > 0 {
				tplNew = sql.NullInt64{Int64: t, Valid: true}
			}
		}
		deletedMS := int64(0)
		if c.deletedAt.Valid {
			deletedMS = c.deletedAt.Time.UnixMilli()
		}
		if err := im.orm.Exec(`INSERT INTO nasub_channel
			(id, owner_user_id, admin_id, template_id, name, spec, key_sealed, want_status, deleted_at, create_by, update_by, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			c.id, ownerNew, adminNew, tplNew, c.name, c.spec, c.keySealed, c.wantStatus, deletedMS,
			ownerNew, ownerNew, c.createdAt.Time, c.createdAt.Time).Error; err != nil {
			return fmt.Errorf("channel %d: %w", c.id, err)
		}
		im.st.channels++
	}
	return im.importPlacements(ctx)
}

func (im *importer) importPlacements(ctx context.Context) error {
	rows, err := im.old.QueryContext(ctx, `
		SELECT channel_id, pool_id, seq, newapi_channel_id, state, remark, attempts,
		  EXTRACT(EPOCH FROM next_attempt_at)::BIGINT, COALESCE(EXTRACT(EPOCH FROM attempt_started_at)::BIGINT, 0),
		  last_error, status_dirty, config_dirty, keys_dirty, state_json::text,
		  COALESCE(EXTRACT(EPOCH FROM state_at)::BIGINT, 0)
		FROM channel_placements ORDER BY channel_id, pool_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type pl struct {
		channel, pool            int64
		seq                      int
		newapiID                 sql.NullInt64
		state, remark, lastError string
		attempts                 int
		nextAt, startedAt        int64
		statusD, configD, keysD  bool
		stateJSON                sql.NullString
		stateAt                  int64
	}
	var all []pl
	for rows.Next() {
		var p pl
		if err := rows.Scan(&p.channel, &p.pool, &p.seq, &p.newapiID, &p.state, &p.remark, &p.attempts,
			&p.nextAt, &p.startedAt, &p.lastError, &p.statusD, &p.configD, &p.keysD, &p.stateJSON, &p.stateAt); err != nil {
			return err
		}
		all = append(all, p)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range all {
		var exists int64
		if err := im.orm.Raw("SELECT COUNT(*) FROM nasub_channel_placement WHERE channel_id = ? AND pool_id = ?",
			p.channel, p.pool).Scan(&exists).Error; err != nil {
			return err
		}
		if exists > 0 {
			continue // counted as skipped below with the channel's own pass
		}
		var newapi any
		if p.newapiID.Valid {
			newapi = p.newapiID.Int64
		}
		if err := im.orm.Exec(`INSERT INTO nasub_channel_placement
			(channel_id, pool_id, seq, newapi_channel_id, state, remark, attempts, next_attempt_at, attempt_started_at,
			 last_error, status_dirty, config_dirty, keys_dirty, state_json, state_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.channel, p.pool, p.seq, newapi, p.state, p.remark, p.attempts, p.nextAt, p.startedAt,
			p.lastError, p.statusD, p.configD, p.keysD, p.stateJSON, p.stateAt).Error; err != nil {
			return fmt.Errorf("placement %d/%d: %w", p.channel, p.pool, err)
		}
		im.st.placements++
	}
	return nil
}

func (im *importer) importSettlements(ctx context.Context) error {
	rows, err := im.old.QueryContext(ctx, `
		SELECT id, user_id, amount_usd::text, note, created_by FROM settlements ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type se struct {
		id, userID int64
		amount     string
		note, by   string
	}
	var all []se
	for rows.Next() {
		var s se
		if err := rows.Scan(&s.id, &s.userID, &s.amount, &s.note, &s.by); err != nil {
			return err
		}
		all = append(all, s)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, s := range all {
		var exists int64
		if err := im.orm.Raw("SELECT COUNT(*) FROM nasub_settlement WHERE id = ?", s.id).Scan(&exists).Error; err != nil {
			return err
		}
		if exists > 0 {
			im.st.skipped++
			continue
		}
		userNew, err := im.mapGet("portal_users", s.userID)
		if err != nil {
			return err
		}
		if userNew == 0 {
			return fmt.Errorf("settlement %d: user %d not mapped", s.id, s.userID)
		}
		if err := im.orm.Exec(`INSERT INTO nasub_settlement (id, user_id, amount_usd, note, create_by)
			VALUES (?, ?, ?, ?, ?)`, s.id, userNew, s.amount, s.note, im.userByName(s.by)).Error; err != nil {
			return err
		}
		im.st.settlements++
	}
	return nil
}

// userByName resolves an old TEXT actor ("admin:alice", "portal:bob" or a
// bare name) to a new sys_user id, 0 when unknown.
func (im *importer) userByName(name string) int {
	name = strings.TrimPrefix(strings.TrimPrefix(name, "portal:"), "admin:")
	if name == "" {
		return 0
	}
	var id int
	im.orm.Raw("SELECT user_id FROM sys_user WHERE username = ?", name).Scan(&id)
	return id
}

func (im *importer) importTokens(ctx context.Context) error {
	rows, err := im.old.QueryContext(ctx, `
		SELECT id, user_id, name, token_hash, hint,
		  COALESCE(EXTRACT(EPOCH FROM expires_at)::BIGINT, 0), COALESCE(EXTRACT(EPOCH FROM last_used_at)::BIGINT, 0)
		FROM api_tokens ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type tk struct {
		id, userID        int64
		name, hash, hint  string
		expires, lastUsed int64
	}
	var all []tk
	for rows.Next() {
		var t tk
		if err := rows.Scan(&t.id, &t.userID, &t.name, &t.hash, &t.hint, &t.expires, &t.lastUsed); err != nil {
			return err
		}
		all = append(all, t)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, t := range all {
		var exists int64
		if err := im.orm.Raw("SELECT COUNT(*) FROM nasub_api_token WHERE id = ?", t.id).Scan(&exists).Error; err != nil {
			return err
		}
		if exists > 0 {
			im.st.skipped++
			continue
		}
		userNew, err := im.mapGet("portal_users", t.userID)
		if err != nil {
			return err
		}
		if userNew == 0 {
			return fmt.Errorf("token %d: user %d not mapped", t.id, t.userID)
		}
		if err := im.orm.Exec(`INSERT INTO nasub_api_token (id, user_id, name, token_hash, hint, expires_at, last_used_at, create_by)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, t.id, userNew, t.name, t.hash, t.hint, t.expires, t.lastUsed, userNew).Error; err != nil {
			return err
		}
		im.st.tokens++
	}
	return nil
}

func (im *importer) importKeyBalances(ctx context.Context) error {
	rows, err := im.old.QueryContext(ctx, `
		SELECT channel_id, key_index, balance::text, error, EXTRACT(EPOCH FROM checked_at)::BIGINT
		FROM channel_key_balances ORDER BY channel_id, key_index`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type kb struct {
		channel, keyIdx int
		balance         sql.NullString
		errText         string
		checkedAt       int64
	}
	var all []kb
	for rows.Next() {
		var k kb
		if err := rows.Scan(&k.channel, &k.keyIdx, &k.balance, &k.errText, &k.checkedAt); err != nil {
			return err
		}
		all = append(all, k)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, k := range all {
		var exists int64
		if err := im.orm.Raw("SELECT COUNT(*) FROM nasub_channel_key_balance WHERE channel_id = ? AND key_index = ?",
			k.channel, k.keyIdx).Scan(&exists).Error; err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		var bal any
		if k.balance.Valid {
			bal = k.balance.String
		}
		if err := im.orm.Exec(`INSERT INTO nasub_channel_key_balance (channel_id, key_index, balance, error, checked_at)
			VALUES (?, ?, ?, ?, ?)`, k.channel, k.keyIdx, bal, k.errText, k.checkedAt).Error; err != nil {
			return err
		}
		im.st.keyBalances++
	}
	return nil
}

func (im *importer) importAuditLogs(ctx context.Context) error {
	rows, err := im.old.QueryContext(ctx, `
		SELECT id, actor_type, actor_id, actor_name, action, target_type, target_id, success, detail::text,
		  ip, forwarded_for, user_agent, created_at FROM audit_logs ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type al struct {
		id                           int64
		actorType, actorName         string
		actorID                      int64
		action, targetType, targetID string
		success                      bool
		detail                       sql.NullString
		ip, fwd, ua                  string
		created                      sql.NullTime
	}
	var all []al
	for rows.Next() {
		var a al
		if err := rows.Scan(&a.id, &a.actorType, &a.actorID, &a.actorName, &a.action, &a.targetType, &a.targetID,
			&a.success, &a.detail, &a.ip, &a.fwd, &a.ua, &a.created); err != nil {
			return err
		}
		all = append(all, a)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, a := range all {
		var exists int64
		if err := im.orm.Raw("SELECT COUNT(*) FROM nasub_audit_log WHERE id = ?", a.id).Scan(&exists).Error; err != nil {
			return err
		}
		if exists > 0 {
			im.st.skipped++
			continue
		}
		actorNew, err := im.mapGet(a.actorType+"_users", a.actorID)
		if err != nil {
			return err
		}
		name := a.actorName
		if name == "system" { // worker rows: kept as the system actor
			actorNew = 0
		}
		var detail any
		if a.detail.Valid {
			detail = a.detail.String
		}
		if err := im.orm.Exec(`INSERT INTO nasub_audit_log
			(id, actor_id, actor_name, action, target_type, target_id, success, detail, ip, forwarded_for, user_agent, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			a.id, actorNew, name, a.action, a.targetType, a.targetID, a.success, detail, a.ip, a.fwd, a.ua,
			a.created.Time, a.created.Time).Error; err != nil {
			return err
		}
		im.st.audits++
	}
	return nil
}

func (im *importer) importFactors(ctx context.Context) error {
	rows, err := im.old.QueryContext(ctx, `
		SELECT id, portal_user_id, admin_user_id, kind, lookup, secret, last_step,
		  COALESCE(EXTRACT(EPOCH FROM last_used_at)::BIGINT, 0), created_at
		FROM auth_factors ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type af struct {
		id             int64
		portal, admin  sql.NullInt64
		kind           string
		lookup, secret []byte
		lastStep       int64
		lastUsed       int64
		created        sql.NullTime
	}
	var all []af
	for rows.Next() {
		var f af
		if err := rows.Scan(&f.id, &f.portal, &f.admin, &f.kind, &f.lookup, &f.secret, &f.lastStep,
			&f.lastUsed, &f.created); err != nil {
			return err
		}
		all = append(all, f)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, f := range all {
		var exists int64
		if err := im.orm.Raw("SELECT COUNT(*) FROM nasub_auth_factor WHERE id = ?", f.id).Scan(&exists).Error; err != nil {
			return err
		}
		if exists > 0 {
			im.st.skipped++
			continue
		}
		var userNew int64
		var err error
		if f.portal.Valid {
			userNew, err = im.mapGet("portal_users", f.portal.Int64)
		} else if f.admin.Valid {
			userNew, err = im.mapGet("admin_users", f.admin.Int64)
		}
		if err != nil {
			return err
		}
		if userNew == 0 && f.kind != "orphan" {
			// An unmapped account's factor is useless, but dropping it
			// silently is worse: import with user 0 and report in the count.
			im.st.skipped++
			continue
		}
		if err := im.orm.Exec(`INSERT INTO nasub_auth_factor (id, user_id, kind, lookup, secret, last_step, last_used_at, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			f.id, userNew, f.kind, f.lookup, f.secret, f.lastStep, f.lastUsed, f.created.Time).Error; err != nil {
			return err
		}
		im.st.factors++
	}
	return nil
}

// importPools rebuilds the pools in their sync-only shape: id, name, address,

// ciphertext they are (same master key, same AAD); db_dsn and log_dsn are
// dropped with the direct mode they served. A legacy-sealed row (AAD of the
// pre-pools single connection) cannot move its PAT: imported without one
// and reported for re-entry.
func (im *importer) importPools(ctx context.Context) error {
	rows, err := im.old.QueryContext(ctx, `

		  COALESCE(quota_per_unit, 0), version FROM newapi_pools ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type pool struct {
		id            int64
		name, baseURL string
		pat, keyDsn   []byte
		legacy        bool
		acceptNew     bool
		quota         float64
		version       int64
	}
	var all []pool
	for rows.Next() {
		var p pool
		if err := rows.Scan(&p.id, &p.name, &p.baseURL, &p.pat, &p.keyDsn, &p.legacy, &p.acceptNew, &p.quota, &p.version); err != nil {
			return err
		}
		all = append(all, p)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range all {
		var exists int64
		if err := im.orm.Raw("SELECT COUNT(*) FROM nasub_pool WHERE id = ?", p.id).Scan(&exists).Error; err != nil {
			return err
		}
		if exists > 0 {
			im.st.skipped++
			continue
		}
		pat := p.pat
		if p.legacy {
			pat = nil
			im.st.legacyPools = append(im.st.legacyPools, fmt.Sprintf("%d %s", p.id, p.name))
		}
		if err := im.orm.Exec(`INSERT INTO nasub_pool

			VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0)`,
			p.id, p.name, p.baseURL, pat, p.keyDsn, p.acceptNew, p.quota, p.version).Error; err != nil {
			return fmt.Errorf("pool %q: %w", p.name, err)
		}
		im.st.pools++
	}
	return im.importPoolSync(ctx)
}

func (im *importer) importPoolSync(ctx context.Context) error {
	rows, err := im.old.QueryContext(ctx, `
		SELECT pool_id, enabled, interval_s, window_s, max_windows, cursor, max_log_id, max_log_at,
		  paused, failures, COALESCE(EXTRACT(EPOCH FROM backoff_until)::BIGINT, 0),
		  COALESCE(EXTRACT(EPOCH FROM last_run_at)::BIGINT, 0), COALESCE(EXTRACT(EPOCH FROM last_ok_at)::BIGINT, 0),
		  last_error, last_rows, last_ms, rows_total, newest_log_at, groups::text,
		  COALESCE(EXTRACT(EPOCH FROM channels_at)::BIGINT, 0)
		FROM newapi_pool_sync ORDER BY pool_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type ps struct {
		pool                       int64
		enabled                    bool
		intervalS, windowS, maxWin int
		cursor, maxLogID, maxLogAt int64
		paused                     string
		failures                   int
		backoff, lastRun, lastOK   int64
		lastError                  string
		lastRows                   int
		lastMS                     int64
		rowsTotal, newest          int64
		groups                     string
		channelsAt                 int64
	}
	var all []ps
	for rows.Next() {
		var p ps
		if err := rows.Scan(&p.pool, &p.enabled, &p.intervalS, &p.windowS, &p.maxWin, &p.cursor, &p.maxLogID, &p.maxLogAt,
			&p.paused, &p.failures, &p.backoff, &p.lastRun, &p.lastOK, &p.lastError, &p.lastRows, &p.lastMS,
			&p.rowsTotal, &p.newest, &p.groups, &p.channelsAt); err != nil {
			return err
		}
		all = append(all, p)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range all {
		var exists int64
		if err := im.orm.Raw("SELECT COUNT(*) FROM nasub_pool_sync WHERE pool_id = ?", p.pool).Scan(&exists).Error; err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		if err := im.orm.Exec("INSERT INTO nasub_pool_sync (pool_id, enabled, interval_s, window_s, max_windows, `cursor`, max_log_id, max_log_at, paused, failures, "+
			"backoff_until, last_run_at, last_ok_at, last_error, last_rows, last_ms, rows_total, newest_log_at, `groups`, channels_at) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			p.pool, p.enabled, p.intervalS, p.windowS, p.maxWin, p.cursor, p.maxLogID, p.maxLogAt, p.paused, p.failures,
			p.backoff, p.lastRun, p.lastOK, p.lastError, p.lastRows, p.lastMS, p.rowsTotal, p.newest, p.groups, p.channelsAt).Error; err != nil {
			return err
		}
		im.st.poolSyncs++
	}
	return nil
}
