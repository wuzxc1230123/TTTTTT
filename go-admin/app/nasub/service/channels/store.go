// Package channels is the channel domain: the local record of every submitted
// channel, the placement state machine that pushes it to each pool of its
// template, and the merged read the pages show. Writes go through each pool's
// management API; the pools' own rows come back as the push worker's cached
// reads (sync-only: there is no database to read them from live).
//
// Migrated from new-api-sub internal/channels + internal/store/{channels,
// placements}.go onto gorm. Ownership follows design doc A6: OwnerUserId is
// always a sys_user id (the supplier, or the admin who self-onboarded), and
// AdminId is the derived "own chain" column.
package channels

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/secret"
)

// ErrNoPool means none of a template's pools takes new channels.
var ErrNoPool = errors.New("no pool takes new channels")

// ErrNotFound maps to a 404 that confirms nothing about scope.
var ErrNotFound = errors.New("not found")

// jobLease is how long a claimed job stays the claimer's: longer than any one
// new-api call, so a worker that lost its lock mid-call is not raced.
const jobLease = 5 * time.Minute

// Job is a placement the push worker claimed. A create (State pushing) carries
// the sealed key; dirty work (State created) does not. Lease (the row's
// next_attempt_at when it was claimed) identifies the claim: a placement
// marked dirty again meanwhile has another.
type Job struct {
	ChannelID   int
	PoolID      int64
	Seq         int
	State       string
	NewAPIID    int
	Remark      string
	Attempts    int
	StartedAt   int64 // Unix seconds the create was first ever claimed: a backoff or a retry keeps it
	StatusDirty bool
	ConfigDirty bool
	KeysDirty   bool
	Name        string
	Spec        json.RawMessage
	WantStatus  int
	KeySealed   []byte
	Lease       int64 // Unix seconds, matches the row's next_attempt_at
}

// ClaimJob takes the next due job outside the pools in skip: dirty work on
// created placements first, as it may stop a supplier being charged, then
// creates in pools that take new channels. ErrNotFound when there is none. A
// create left pushing by a worker that died is claimed again once its lease
// ends; the worker looks it up by remark before creating anything.
//
// The SELECT ... FOR UPDATE SKIP LOCKED runs inside the same transaction as
// the UPDATE that claims the row, so two workers cannot take the same job.
// A candidate whose channel record is gone (purged or soft-deleted — the
// placement rows outlive it) is garbage: its placements are removed in the
// same transaction and the next candidate is taken, so one stale row cannot
// poison the queue by failing the whole claim round forever.
func ClaimJob(ctx context.Context, orm *gorm.DB, skip []int64) (Job, error) {
	now := time.Now().Unix()
	leaseUntil := now + int64(jobLease.Seconds())
	var j Job
	found := false
	// The candidate loop lives inside the transaction: dropping an orphan must
	// commit with the claim round. The loop therefore never returns the
	// ErrNotFound sentinel from inside — a returned error rolls the whole
	// transaction back, and the orphan drop just committed would come straight
	// back, poisoning the queue it was meant to clean. Out of candidates the
	// loop returns nil, the (empty) round commits, and ErrNotFound travels as
	// the function's return value.
	err := orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for range 16 { // bounded: at most a handful of stale rows can sit ahead
			skipCond, args := "", []any{now}
			if len(skip) > 0 {
				skipCond = " AND q.pool_id NOT IN (?)"
				args = append(args, skip)
			}
			var picked []struct {
				ChannelId int
				PoolId    int64
			}
			if err := tx.Raw(`
				SELECT q.channel_id, q.pool_id FROM nasub_channel_placement q
				JOIN nasub_pool np ON np.id = q.pool_id
				WHERE q.next_attempt_at <= ? AND q.deleted_at = 0`+skipCond+`
				  AND ((q.state = 'created' AND (q.status_dirty OR q.config_dirty OR q.keys_dirty))
				    OR (q.state IN ('pending', 'pushing') AND np.accept_new = 1))
				ORDER BY q.state = 'created' DESC, q.next_attempt_at, q.channel_id, q.seq
				LIMIT 1 FOR UPDATE SKIP LOCKED`, args...).Scan(&picked).Error; err != nil {
				return err
			}
			if len(picked) == 0 {
				return nil
			}
			p := picked[0]
			var ch models.Channel
			if err := tx.First(&ch, "id = ?", p.ChannelId).Error; err != nil {
				if !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				// The channel row is gone (purged or soft-deleted — the
				// placement rows outlive it): nobody can ever push these.
				// Drop them and take the next candidate, in the same commit.
				if err := tx.Exec("DELETE FROM nasub_channel_placement WHERE channel_id = ?", p.ChannelId).Error; err != nil {
					return err
				}
				logf("claim: channel %d is gone, dropped its orphan placements", p.ChannelId)
				continue
			}
			if err := tx.Exec(`
				UPDATE nasub_channel_placement SET
				  state = CASE WHEN state = 'created' THEN 'created' ELSE 'pushing' END,
				  attempt_started_at = CASE WHEN attempt_started_at = 0 THEN ? ELSE attempt_started_at END,
				  next_attempt_at = ?, updated_at = NOW(3)
				WHERE channel_id = ? AND pool_id = ?`, now, leaseUntil, p.ChannelId, p.PoolId).Error; err != nil {
				return err
			}
			var pl models.ChannelPlacement
			if err := tx.Where("channel_id = ? AND pool_id = ?", p.ChannelId, p.PoolId).First(&pl).Error; err != nil {
				return err
			}
			newapiID := 0
			if pl.NewapiChannelId != nil {
				newapiID = *pl.NewapiChannelId
			}
			j = Job{ChannelID: pl.ChannelId, PoolID: pl.PoolId, Seq: pl.Seq, State: pl.State, NewAPIID: newapiID,
				Remark: pl.Remark, Attempts: pl.Attempts, StartedAt: pl.AttemptStartedAt,
				StatusDirty: pl.StatusDirty, ConfigDirty: pl.ConfigDirty, KeysDirty: pl.KeysDirty,
				Name: ch.Name, Spec: ch.Spec, WantStatus: ch.WantStatus, KeySealed: ch.KeySealed, Lease: leaseUntil}
			found = true
			return nil
		}
		return nil
	})
	if err != nil {
		return Job{}, err
	}
	if !found {
		return Job{}, ErrNotFound
	}
	return j, nil
}

// MarkCreated records the new-api channel a create made, with the status it was
// sent with: a want_status that moved on since leaves status_dirty. A
// multi-key channel already in another pool gets keys_dirty, to follow that
// pool's disabled keys. ErrNotFound: the placement is no longer being pushed
// (the channel was purged, or another worker recorded it), so the new-api
// channel is an orphan the caller deletes.
func MarkCreated(ctx context.Context, orm *gorm.DB, channelID int, poolID int64, newapiID, sentStatus int, multiKey bool) error {
	db := orm.WithContext(ctx).Exec(`
		UPDATE nasub_channel_placement p
		JOIN nasub_channel c ON c.id = p.channel_id
		SET p.state = 'created', p.newapi_channel_id = ?, p.last_error = '',
		    p.status_dirty = (p.status_dirty OR c.want_status <> ?),
		    p.keys_dirty = (p.keys_dirty OR (? AND EXISTS (SELECT 1 FROM (SELECT 1 FROM nasub_channel_placement ip
		      WHERE ip.channel_id = p.channel_id AND ip.pool_id <> p.pool_id AND ip.state = 'created') AS drv))),
		    p.next_attempt_at = ?, p.updated_at = NOW(3)
		WHERE p.channel_id = ? AND p.pool_id = ? AND p.state = 'pushing'`,
		newapiID, sentStatus, multiKey, time.Now().Unix(), channelID, poolID)
	if db.Error != nil {
		return db.Error
	}
	if db.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// FailPush gives up on a create: new-api refused it, or it failed too often.
// msg is a fixed text or new-api's masked refusal. Only a retry starts it again.
func FailPush(ctx context.Context, orm *gorm.DB, channelID int, poolID int64, msg string) error {
	db := orm.WithContext(ctx).Model(&models.ChannelPlacement{}).
		Where("channel_id = ? AND pool_id = ? AND state = 'pushing'", channelID, poolID).
		Updates(map[string]any{"state": "failed", "last_error": msg, "attempts": gorm.Expr("attempts + 1")})
	if db.Error != nil {
		return db.Error
	}
	if db.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// Backoff puts a job off by after: a create goes back to pending, dirty work
// stays dirty. counted is false for what is not the pool's fault, a rate limit.
func Backoff(ctx context.Context, orm *gorm.DB, channelID int, poolID int64, after time.Duration, msg string, counted bool) error {
	return orm.WithContext(ctx).Exec(`
		UPDATE nasub_channel_placement SET
		  state = CASE WHEN state = 'pushing' THEN 'pending' ELSE state END,
		  next_attempt_at = ?, last_error = ?,
		  attempts = attempts + CASE WHEN ? THEN 1 ELSE 0 END, updated_at = NOW(3)
		WHERE channel_id = ? AND pool_id = ? AND state IN ('pushing', 'created')`,
		time.Now().Add(after).Unix(), msg, counted, channelID, poolID).Error
}

// ClearDirty clears what a job carried out. ErrNotFound: the placement was
// marked dirty again meanwhile (another lease), so its flags stay for the next
// round.
func ClearDirty(ctx context.Context, orm *gorm.DB, j Job) error {
	db := orm.WithContext(ctx).Exec(`
		UPDATE nasub_channel_placement SET
		  status_dirty = (status_dirty AND NOT ?), config_dirty = (config_dirty AND NOT ?),
		  keys_dirty = (keys_dirty AND NOT ?), last_error = '', next_attempt_at = ?, updated_at = NOW(3)
		WHERE channel_id = ? AND pool_id = ? AND next_attempt_at = ?`,
		j.StatusDirty, j.ConfigDirty, j.KeysDirty, time.Now().Unix(),
		j.ChannelID, j.PoolID, j.Lease)
	if db.Error != nil {
		return db.Error
	}
	if db.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// MarkDirty flags placements of a channel for the worker to bring in line:
// those in poolIDs, or all for none. Created ones are due at once.
func MarkDirty(ctx context.Context, orm *gorm.DB, channelID int, poolIDs []int64, status, config, keys bool) error {
	args := []any{status, config, keys, time.Now().Unix(), channelID}
	cond := ""
	if len(poolIDs) > 0 {
		cond = " AND pool_id IN (?)"
		args = append(args, poolIDs)
	}
	return orm.WithContext(ctx).Exec(`
		UPDATE nasub_channel_placement SET
		  status_dirty = (status_dirty OR ?), config_dirty = (config_dirty OR ?), keys_dirty = (keys_dirty OR ?),
		  next_attempt_at = CASE WHEN state = 'created' THEN ? ELSE next_attempt_at END, updated_at = NOW(3)
		WHERE channel_id = ?`+cond, args...).Error
}

// SetWantStatus records the status every placement is to have, and flags for
// the push worker only the pools the call did not reach (pending: down pools
// and failed fan-outs). The pools applyStatus already changed need no second
// delivery — flagging them made the worker repeat every status write, which
// the site's audit log showed as duplicate updates. A create still under way
// needs no flag either: MarkCreated compares want_status with the status it
// was sent with and flags itself when they moved apart.
func SetWantStatus(ctx context.Context, orm *gorm.DB, channelID, status int, pending []int64) error {
	return orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := affected(tx.Model(&models.Channel{}).Where("id = ?", channelID).Update("want_status", status)); err != nil {
			return err
		}
		if len(pending) == 0 {
			return nil
		}
		return tx.Exec(`
			UPDATE nasub_channel_placement SET status_dirty = 1,
			  next_attempt_at = CASE WHEN state = 'created' THEN ? ELSE next_attempt_at END, updated_at = CURRENT_TIMESTAMP
			WHERE channel_id = ? AND pool_id IN ?`, time.Now().Unix(), channelID, pending).Error
	})
}

func affected(db *gorm.DB) error {
	if db.Error != nil {
		return db.Error
	}
	if db.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// updateDirty runs the channel update and flags its placements together.
func updateDirty(ctx context.Context, orm *gorm.DB, channelID int, flag string, update func(tx *gorm.DB) error) error {
	return orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := update(tx); err != nil {
			return err
		}
		return tx.Exec(`
			UPDATE nasub_channel_placement SET `+flag+` = 1,
			  next_attempt_at = CASE WHEN state = 'created' THEN ? ELSE next_attempt_at END, updated_at = NOW(3)
			WHERE channel_id = ?`, time.Now().Unix(), channelID).Error
	})
}

// RetryPlacement starts a failed create again. ErrNotFound: it has not failed.
func RetryPlacement(ctx context.Context, orm *gorm.DB, channelID int, poolID int64) error {
	return affected(orm.WithContext(ctx).Model(&models.ChannelPlacement{}).
		Where("channel_id = ? AND pool_id = ? AND state = 'failed'", channelID, poolID).
		Updates(map[string]any{"state": "pending", "attempts": 0, "last_error": "", "next_attempt_at": time.Now().Unix()}))
}

// CacheStates stores what was read of a pool's new-api channels: by new-api
// id, the channel row as JSON, or nil for one new-api no longer has.
func CacheStates(ctx context.Context, orm *gorm.DB, poolID int64, rows map[int]*newapi.Channel) error {
	for id, c := range rows {
		var raw []byte
		if c != nil {
			var err error
			if raw, err = json.Marshal(c); err != nil {
				return err
			}
		}
		db := orm.WithContext(ctx).Model(&models.ChannelPlacement{}).
			Where("pool_id = ? AND newapi_channel_id = ?", poolID, id).
			Updates(map[string]any{"state_json": raw, "state_at": time.Now().Unix()})
		if db.Error != nil {
			return db.Error
		}
	}
	return nil
}

// Mapping records a channel's owner and placements, the read model of the
// domain.
type Mapping struct {
	ChannelID     int
	OwnerUserID   int64
	OwnerUsername string
	AdminID       int64
	AdminUsername string
	Label         string
	Name          string
	CreatedAt     int64
	DeletedAt     *int64 // soft-delete time; nil while active
	TemplateID    *int64
	WantStatus    int
	// CachedUsedQuota 是最后一次 Refresh 从站点同步的已使用额度：
	// 站点读不到时列表用它兜底。
	CachedUsedQuota *float64
	// SettleRate 本渠道结算折扣覆盖；nil = 随模板（定价查找 渠道>模板>1）。
	SettleRate  *float64
	Spec        json.RawMessage
	Placements  []Placement
}

// Placement is a channel in one pool. NewAPIID is its id there, 0 until State
// is created.
type Placement struct {
	PoolID      int64           `json:"pool_id"`
	Seq         int             `json:"seq"`
	NewAPIID    int             `json:"newapi_channel_id"`
	State       string          `json:"state"`
	Remark      string          `json:"remark"`
	Attempts    int             `json:"attempts"`
	Error       string          `json:"last_error"`
	StatusDirty bool            `json:"status_dirty"`
	ConfigDirty bool            `json:"config_dirty"`
	KeysDirty   bool            `json:"keys_dirty"`
	Cached      json.RawMessage `json:"state_json"`
	CachedAt    int64           `json:"state_at"`
}

// Filter selects mappings; zero fields mean "any".
type Filter struct {
	AdminID     int64
	UserID      int64
	OwnerLike   string // 归属用户名模糊匹配（owner 或 self-onboarded admin）
	OwnKeys     bool   // only channels no supplier owns
	ActiveOnly  bool
	DeletedOnly bool
	// IncludeDeleted reads soft-deleted rows too. gorm's soft_delete plugin
	// hides them from every normal read — without this, restore and purge can
	// never address the record they exist for (lookup would 404 on the very
	// row that was deleted).
	IncludeDeleted bool
	ChannelID      int
	Name           string // 推送名（标识是其前缀）模糊匹配
	PoolID         int64  // 投放所在站点
	TemplateID     int64  // 上号所用模板
	Type           int    // 渠道类型：经模板过滤（一个模板一个类型；工作台按类型筛）
	Status         int    // 1 启用 / 2 禁用，按实际展示状态（快照优先，意向兜底）
	Limit          int    // paging of the channel rows; 0 = all
	Offset         int
	// Lean skips the two fat columns — channel Spec (0.5–2KB) and placement
	// StateJson (1–8KB) — for read paths that only need identity and routing
	// (the log pages' scope resolution). A ten-thousand-channel deploy loads
	// tens of MB per call without it.
	Lean bool
}

func (f Filter) scope(db *gorm.DB) *gorm.DB {
	if f.AdminID > 0 {
		db = db.Where("admin_id = ?", f.AdminID)
	}
	if f.UserID > 0 {
		db = db.Where("owner_user_id = ?", f.UserID)
	}
	if f.OwnerLike != "" {
		// 归属 as the pages show it: the supplier, else the admin who
		// self-onboarded -- either name matching counts.
		db = db.Where("EXISTS (SELECT 1 FROM sys_user u WHERE (u.user_id = nasub_channel.owner_user_id OR u.user_id = nasub_channel.admin_id) AND u.username LIKE ?)",
			"%"+f.OwnerLike+"%")
	}
	if f.ChannelID > 0 {
		db = db.Where("id = ?", f.ChannelID)
	}
	if f.ChannelID < 0 {
		// 负数显式匹配不存在：调用方要求一个 id 却给了非法值时，宁可不命中
		// 也绝不退化成"列表第一条"——那会把别人的渠道当成它的操作对象。
		db = db.Where("id = -1")
	}
	if f.Name != "" {
		db = db.Where("name LIKE ?", "%"+f.Name+"%")
	}
	if f.PoolID > 0 {
		db = db.Where("EXISTS (SELECT 1 FROM nasub_channel_placement p WHERE p.channel_id = nasub_channel.id AND p.pool_id = ? AND p.deleted_at = 0)", f.PoolID)
	}
	if f.TemplateID > 0 {
		db = db.Where("template_id = ?", f.TemplateID)
	}
	if f.Type > 0 {
		// 类型不是渠道的列：提交时随模板冻结（一个模板一个类型），经模板
		// 过滤与读侧 templateInfo 同源。模板被软删的存量渠道不参与该筛选
		// （下拉里也选不到它）。
		db = db.Where("EXISTS (SELECT 1 FROM nasub_template t WHERE t.id = nasub_channel.template_id AND t.channel_type = ? AND t.deleted_at = 0)", f.Type)
	}
	// The switch column shows the merged status of the cached new-api rows —
	// a channel new-api disabled (2, or auto-disabled 3) is OFF whatever the
	// local want still says — so the filter reads the snapshot first and the
	// intent only where no snapshot exists yet (a channel just pushed).
	// cached_status 0 is "unknown", not disabled (new-api statuses start at
	// 1; light list rows carry none), so it falls back to the intent too.
	switch f.Status {
	case 1:
		db = db.Where("COALESCE(NULLIF(cached_status, 0), want_status) = 1")
	case 2:
		db = db.Where("COALESCE(NULLIF(cached_status, 0), want_status) IN (2, 3)")
	}
	if f.OwnKeys {
		db = db.Where("NOT EXISTS (SELECT 1 FROM nasub_portal_profile p WHERE p.user_id = nasub_channel.owner_user_id)")
	}
	if f.ActiveOnly {
		db = db.Where("deleted_at = 0")
	}
	if f.DeletedOnly {
		db = db.Where("deleted_at > 0")
	}
	return db
}

// Mappings is the only source of a caller's channel scope. Limit/Offset page
// the channel rows (the placements of the page's channels all come along).
func Mappings(ctx context.Context, orm *gorm.DB, f Filter) ([]Mapping, error) {
	var chans []models.Channel
	q := orm.WithContext(ctx).Order("id DESC")
	if f.IncludeDeleted {
		q = q.Unscoped() // see Filter.IncludeDeleted
	}
q = f.scope(q)
	if f.Limit > 0 {
		q = q.Limit(f.Limit)
		if f.Offset > 0 {
			q = q.Offset(f.Offset)
		}
	}
	if err := q.Find(&chans).Error; err != nil {
		return nil, err
	}
	if len(chans) == 0 {
		return []Mapping{}, nil
	}
	ids := make([]int, len(chans))
	byID := make(map[int]*Mapping, len(chans))
	out := make([]Mapping, len(chans))
	for i, c := range chans {
		ids[i] = c.Id
		var deleted *int64
		if c.DeletedAt > 0 { // ModelTime's marker is milliseconds; the domain speaks seconds
			secs := int64(c.DeletedAt / 1000)
			deleted = &secs
		}
		out[i] = Mapping{ChannelID: c.Id, OwnerUserID: int64(c.OwnerUserId), AdminID: int64(c.AdminId),
			Label: c.Label, Name: c.Name, CreatedAt: c.CreatedAt.Unix(), DeletedAt: deleted, TemplateID: tplID64(c.TemplateId),
			WantStatus: c.WantStatus, CachedUsedQuota: c.CachedUsedQuota, SettleRate: c.SettleRate, Spec: c.Spec}
		byID[c.Id] = &out[i]
	}
	var ps []models.ChannelPlacement
	pq := orm.WithContext(ctx).Where("channel_id IN ?", ids).Order("seq, pool_id")
	if f.Lean {
		pq = pq.Select("channel_id, pool_id, seq, newapi_channel_id, state, remark, attempts, last_error, status_dirty, config_dirty, keys_dirty, state_at, deleted_at, created_at, updated_at, create_by, update_by")
	}
	if err := pq.Find(&ps).Error; err != nil {
		return nil, err
	}
	for _, p := range ps {
		m := byID[p.ChannelId]
		newapiID := 0
		if p.NewapiChannelId != nil {
			newapiID = *p.NewapiChannelId
		}
		m.Placements = append(m.Placements, Placement{PoolID: p.PoolId, Seq: p.Seq, NewAPIID: newapiID,
			State: p.State, Remark: p.Remark, Attempts: p.Attempts, Error: p.LastError,
			StatusDirty: p.StatusDirty, ConfigDirty: p.ConfigDirty, KeysDirty: p.KeysDirty,
			Cached: p.StateJson, CachedAt: p.StateAt})
	}
	fillNames(ctx, orm, out)
	return out, nil
}

func tplID64(p *int) *int64 {
	if p == nil {
		return nil
	}
	id := int64(*p)
	return &id
}

func tplPtr(id int64) *int {
	i := int(id)
	return &i
}

// fillNames looks up the user names of the owners and admins in one query,
// best effort: a deleted account shows an empty name, not an error.
func fillNames(ctx context.Context, orm *gorm.DB, ms []Mapping) {
	ids := map[int64]bool{}
	for _, m := range ms {
		ids[m.OwnerUserID], ids[m.AdminID] = true, true
	}
	keys := make([]int64, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	var rows []struct {
		Id       int
		Username string
	}
	if err := orm.WithContext(ctx).Table("sys_user").Select("user_id AS id, username").Where("user_id IN ?", keys).Find(&rows).Error; err != nil {
		return
	}
	names := map[int64]string{}
	for _, r := range rows {
		names[int64(r.Id)] = r.Username
	}
	for i := range ms {
		ms[i].OwnerUsername = names[ms[i].OwnerUserID]
		ms[i].AdminUsername = names[ms[i].AdminID]
	}
}

// MappingOne returns one mapping within f, or ErrNotFound. A non-positive
// channelID never matches — a caller that passes one gets ErrNotFound, never
// some other channel's mapping.
func MappingOne(ctx context.Context, orm *gorm.DB, channelID int, f Filter) (Mapping, error) {
	f.ChannelID = channelID
	if f.ChannelID <= 0 {
		return Mapping{}, ErrNotFound
	}
	ms, err := Mappings(ctx, orm, f)
	if err != nil {
		return Mapping{}, err
	}
	if len(ms) == 0 {
		return Mapping{}, ErrNotFound
	}
	return ms[0], nil
}

// NewChannel is a channel as submitted: Spec is what the pool gets of it,
// without key and remark, and Key is sealed by CreateChannels once the
// channel's id exists. It goes to PoolID, if that pool takes new channels.
// NewAPIID > 0 marks the synchronous push: the channel was already created
// on the pool and the placement is recorded created with that id; Remark is
// its idempotency marker there.
type NewChannel struct {
	OwnerUserID int64 // the supplier, or the admin who self-onboarded (then == AdminID)
	AdminID     int64
	TemplateID  int64
	Label       string
	Name        string
	Spec        json.RawMessage
	Key         string
	PoolID      int64
	NewAPIID    int    // 0: queue the push worker's create; > 0: already pushed
	Remark      string // the marker the push looks the channel up by on the pool
}

// KeyField is what a channel's key is sealed to.
func KeyField(channelID int) string { return fmt.Sprintf("channel:%d:key", channelID) }

// ProxyField is what a template's egress proxy is sealed to — a fixed label,
// not per id: the sealed bytes are snapshotted into the channel's spec as
// they are, and every proxy under it is operator-set, so id binding buys
// nothing (the label still keeps it from standing in for a key or a pool
// secret).
const ProxyField = "template:proxy"

// SetChannelKey reseals the channel's key. Pending placements need no extra
// work: the push worker reads the sealed column when it creates the remote
// channel, so the new key rides the next attempt.
func SetChannelKey(ctx context.Context, orm *gorm.DB, box *secret.Box, channelID int, key string, by int) error {
	sealed := box.ChannelKey.Seal(KeyField(channelID), []byte(key))
	return orm.WithContext(ctx).Model(&models.Channel{}).Where("id = ?", channelID).
		Updates(map[string]any{"key_sealed": sealed, "update_by": by}).Error
}

// UpdateChannelEdit persists a 修改: the spec always (it carries the extra
// config the dialog may have changed), the key only when one was given — an
// empty key means the dialog left the credential alone.
func UpdateChannelEdit(ctx context.Context, orm *gorm.DB, box *secret.Box, channelID int, spec json.RawMessage, key string, by int) error {
	upd := map[string]any{"spec": spec, "update_by": by}
	if key != "" {
		upd["key_sealed"] = box.ChannelKey.Seal(KeyField(channelID), []byte(key))
	}
	db := orm.WithContext(ctx).Model(&models.Channel{}).Where("id = ?", channelID).
		Updates(upd)
	if db.Error != nil {
		return db.Error
	}
	if db.RowsAffected == 0 { // lost a race with a soft delete: say so, don't silently drop the edit
		return ErrNotFound
	}
	return nil
}

// newRemark names the owner for whoever reads new-api's panel. The nonce makes
// it unique, so the channel can be found again when new-api's response does
// not say which id it got.
func newRemark(ownerUserID, adminID int64) string {
	nonce := make([]byte, 16)
	rand.Read(nonce) // never fails: crypto/rand crashes instead
	if adminID != ownerUserID {
		return fmt.Sprintf("portal:u%d:%s", ownerUserID, hex.EncodeToString(nonce))
	}
	return fmt.Sprintf("admin:a%d:%s", adminID, hex.EncodeToString(nonce))
}

// CreateChannels records channels and their placement in the pool, all or
// none. The ids come from the table's own allocation (which starts at 10000
// — see the tables migration), so each key is sealed to its channel's id
// before the insert. A queued channel (NewAPIID 0) still checks the pool
// takes new channels and lands pending for the push worker; a synchronously
// pushed one is recorded created with the new-api id it already has there.
func CreateChannels(ctx context.Context, orm *gorm.DB, box *secret.Box, chs []NewChannel) ([]int, error) {
	ids := make([]int, len(chs))
	err := orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The pool's accept_new is checked once per submission, not once per
		// key: a 50-key batch used to run the same indexed COUNT 50 times
		// inside this transaction. The row lock the COUNT shares with the
		// pool update keeps a stop-taking-channels from racing the batch.
		takesNew := map[int64]bool{}
		for _, c := range chs {
			if c.NewAPIID == 0 && !takesNew[c.PoolID] {
				var n int64
				if err := tx.Model(&models.Pool{}).Where("id = ? AND accept_new = ?", c.PoolID, true).Count(&n).Error; err != nil {
					return err
				}
				if n == 0 {
					return ErrNoPool
				}
				takesNew[c.PoolID] = true
			}
		}
		for i, c := range chs {
			row := models.Channel{OwnerUserId: int(c.OwnerUserID), AdminId: int(c.AdminID),
				TemplateId: tplPtr(c.TemplateID), Label: c.Label, Name: c.Name, Spec: c.Spec, WantStatus: 1}
			row.CreateBy, row.UpdateBy = int(c.OwnerUserID), int(c.OwnerUserID)
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			ids[i] = row.Id
			sealed := box.ChannelKey.Seal(KeyField(row.Id), []byte(c.Key))
			if err := tx.Model(&models.Channel{}).Where("id = ?", row.Id).Update("key_sealed", sealed).Error; err != nil {
				return err
			}
			pl := models.ChannelPlacement{ChannelId: row.Id, PoolId: c.PoolID,
				Remark: cmp.Or(c.Remark, newRemark(c.OwnerUserID, c.AdminID))}
			if c.NewAPIID > 0 {
				pl.State, pl.NewapiChannelId = models.PlacementCreated, &c.NewAPIID
				pl.NextAttemptAt = time.Now().Unix()
			} else {
				pl.State = models.PlacementPending
			}
			pl.CreateBy = int(c.OwnerUserID)
			if err := tx.Create(&pl).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// SoftDeleteChannel marks an active channel deleted; ErrNotFound if it was not.
// The soft-delete marker is milliseconds (models.ModelTime).
func SoftDeleteChannel(ctx context.Context, orm *gorm.DB, channelID int, by int) error {
	return affected(orm.WithContext(ctx).Model(&models.Channel{}).
		Where("id = ? AND deleted_at = 0", channelID).
		Updates(map[string]any{"deleted_by": by, "deleted_at": time.Now().UnixMilli()}))
}

// IDs returns the local channel ids of ms: for scope checks.
func IDs(ms []Mapping) []int {
	ids := make([]int, len(ms))
	for i, m := range ms {
		ids[i] = m.ChannelID
	}
	return ids
}

// InPool returns the new-api ids in poolID of the channels of ms placed there.
func InPool(ms []Mapping, poolID int64) []int {
	var ids []int
	for _, m := range ms {
		for _, p := range m.Placements {
			if p.PoolID == poolID && p.State == "created" {
				ids = append(ids, p.NewAPIID)
			}
		}
	}
	return ids
}

// PoolChannel is a new-api channel: its pool and its id there.
type PoolChannel struct {
	PoolID   int64
	NewAPIID int
}
