package channels

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/naslog"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// A channel is one local record and a placement in every pool it goes to; each
// created placement is a new-api channel with that pool's own id. The local id
// is the only one any answer calls the channel by.
//
// Sync-only: a pool's own rows are read live nowhere — every live row below is
// the push worker's cached read of the placement (state_json), refreshed every
// few minutes and right after a write that went through that pool (recache).

var (
	errPushing  = errf(http.StatusConflict, "渠道正在推送到站点，请稍后再试")
	errPoolDown = errf(http.StatusServiceUnavailable, "站点暂时不可用，请稍后再试")
	errGone     = errf(http.StatusNotFound, "渠道已在 new-api 删除")
	errFailed   = errf(http.StatusConflict, "渠道推送到站点失败，请联系管理员重试")
	// errCreateFailed 与 errGone 分开说：创建失败的投放从未到达站点，站点上
	// 没有它可改；方案 B 不存密钥，这里也补推不了。处置不是「渠道被删了」。
	errCreateFailed = errf(http.StatusConflict, "该渠道当时未能推送到站点，站点上没有它可改；系统不保存密钥，无法在这里补推，请用同一把密钥重新上号")
)

// errNotRead: the push worker has not read the channels of a pool since one
// of them was created.
var errNotRead = errors.New("channel not read yet")

// staleAfter is how old a cached row is called stale: the worker refreshes
// each pool's rows every few minutes when it can.
const staleAfter = 15 * time.Minute

// stale says a cached row was read longer than staleAfter ago.
func stale(at int64) bool { return at > 0 && at < time.Now().Add(-staleAfter).Unix() }

// cached is the row a placement was last read with: nil if new-api no longer
// had it, errNotRead before the first read.
func cached(p Placement) (*newapi.Channel, error) {
	if p.CachedAt == 0 {
		return nil, errNotRead
	}
	// A placement that was read once and later dropped by new-api keeps its
	// state_at with a NULL state_json: that is "gone", not a damaged row —
	// CacheStates always writes the two together, and the channel being
	// absent is exactly what a refresh after its deletion records.
	if len(p.Cached) == 0 || string(p.Cached) == "null" {
		return nil, nil
	}
	var c *newapi.Channel
	if err := json.Unmarshal(p.Cached, &c); err != nil {
		return nil, fmt.Errorf("cached row of channel %d: %w", p.NewAPIID, err)
	}
	return c, nil
}

// rows reads the cached new-api rows of the channels of ms; a pool that is
// down marks its created placements down rather than answering with a hole.
func rows(ms []Mapping, pools *connection.Pools) (map[PoolChannel]newapi.Channel, map[PoolChannel]bool) {
	found := map[PoolChannel]newapi.Channel{}
	down := map[PoolChannel]bool{}
	if pools == nil {
		return found, down
	}
	for _, p := range pools.List() {
		ids := InPool(ms, p.ID)
		if len(ids) == 0 {
			continue
		}
		if p.Reason != "" {
			for _, id := range ids {
				down[PoolChannel{p.ID, id}] = true
			}
			continue
		}
		for _, m := range ms {
			for _, pl := range m.Placements {
				if pl.PoolID != p.ID || pl.State != "created" {
					continue
				}
				c, err := cached(pl)
				if err != nil {
					if err != errNotRead {
						log.Printf("cached row %s: %v", naslog.KV("pool", p.ID), err)
					}
					down[PoolChannel{p.ID, pl.NewAPIID}] = true
					continue
				}
				if c != nil {
					found[PoolChannel{p.ID, pl.NewAPIID}] = *c
				}
			}
		}
	}
	return found, down
}

// recache keeps the cached row of a placement in step with a change that went
// through its pool; the push worker reads it again later anyway. The write
// that called it also updates the channel's snapshot columns (D16), so the
// list page sees the change at once. fence 是写者的围栏（API 路径传 nil——
// 请求路径不持写者租约，围栏是 worker 专属的活性证明）。
func recache(ctx context.Context, orm *gorm.DB, pool *connection.Pool, newapiID int, c newapi.Channel, edit func(*newapi.Channel), snapshotFor int, fence *syncinfra.LeaseGuard) {
	edit(&c)
	if _, err := CacheStatesFenced(ctx, orm, pool.ID, map[int]*newapi.Channel{newapiID: &c}, fence); err != nil {
		log.Printf("cache %s: %v", naslog.KV("pool", pool.ID, "site_channel", newapiID), err)
	}
	if snapshotFor > 0 {
		// The snapshot columns hold the home pool's unit -- what merged() and
		// the settlements fallback read -- so scale this pool's live figure
		// before it overwrites the merged one. Units unknown: skip the quota
		// (KeepQuota keeps the column) -- a raw site-unit figure is a lie in
		// the home-unit column, and with the snapshot's only-forward guard it
		// would also be pinned. WriteWatchedBill refuses for the same reason.
		used := c.UsedQuota
		quotaKnown := true
		if pools := runtime.Pools(); pools != nil {
			if f, ok := factor(pools, pool); ok {
				used = scale(used, f)
			} else {
				quotaKnown = false
			}
		}
		// Models 一并刷进 models_synced：编辑模型范围后现值当请求落列，
		// 不等 worker 的下一轮快照。
		_ = WriteSnapshotsFenced(ctx, orm, []SnapshotRow{{ChannelID: snapshotFor,
			Snapshot: Snapshot{Status: c.Status, UsedQuota: used, Models: c.Models, KeepQuota: !quotaKnown}}}, fence)
	}
}

// Snapshot is the merged view of one channel as the list columns hold it.
// Models 是模型现值（merged 口径，spec 优先）：空串保留列里的旧值（读失败/
// 轻量行没有模型可写），与 Status 0 的语义同款。KeepQuota 保留消耗列（换算
// 系数未知时 recache 用——落一个未换算的裸值进主站点口径列是谎言，且快照
// 写是只向前的，落错了会被钉住），与 Status 0/Models 空串同款语义。
type Snapshot struct {
	Status    int
	UsedQuota int64
	Models    string
	KeepQuota bool
}

// SnapshotRow is one channel's snapshot on its way to the columns.
type SnapshotRow struct {
	ChannelID int
	Snapshot  Snapshot
}

// snapshotBatch is how many channels one WriteSnapshots statement covers.
// A round's changed set is at most a few thousand rows; 500 keeps the CASE
// statement and its placeholder list well inside every driver's limits.
const snapshotBatch = 500

// WriteSnapshot stores the merged status/used quota of one channel in its
// row (D16). Status 0 means the read could not tell (light list rows carry
// no status): persisting it would flip a just-pushed channel out of the
// 已启用 filter until the next full read, so 0 keeps the last known status
// instead. Failures are logged, not returned: a stale list beats a failed
// write over a value the next refresh corrects anyway.
func WriteSnapshot(ctx context.Context, orm *gorm.DB, channelID int, s Snapshot) {
	if err := WriteSnapshots(ctx, orm, []SnapshotRow{{ChannelID: channelID, Snapshot: s}}); err != nil {
		log.Printf("snapshot %s: %v", naslog.KV("channel", channelID), err)
	}
}

// WriteSnapshots stores many channels' merged snapshots in one statement per
// snapshotBatch rows — a CASE over `id IN (...)`, each batch committed alone.
// The per-row loop it replaced was neither atomic (a failure mid-batch left
// half a round applied) nor able to keep up with a full pass of a large pool.
// A status of 0 keeps the column's current value (the CASE arm reads the
// column itself), exactly as WriteSnapshot always did.
func WriteSnapshots(ctx context.Context, orm *gorm.DB, rows []SnapshotRow) error {
	return WriteSnapshotsFenced(ctx, orm, rows, nil)
}

// snapshotQuotaExpr 是快照消耗列的写入臂：只向前——新读数高于存量才覆盖
// （NULL 视作 0）。站点宕机/轻量读只覆盖部分投放时，merged 合计会短暂偏低，
// 无条件覆盖曾把更高的金额读数打回去（账单有水位保护不重复计费，但回落窗
// 口内定型的渠道增量会永久漏计，状态也会被误降级）；真正的站点重置落在本
// 语义之内——回落不记账，涨回水位以上才再计费。方言分支：sqlite 的两参数
// MAX 是标量函数，MySQL/PostgreSQL 用 GREATEST。
func snapshotQuotaExpr(orm *gorm.DB) string {
	if orm.Dialector.Name() == "sqlite" {
		return "MAX(COALESCE(cached_used_quota, 0), ?)"
	}
	return "GREATEST(COALESCE(cached_used_quota, 0), ?)"
}

// WriteSnapshotsFenced is WriteSnapshots under the writer's fencing lease:
// with a guard, each batch's statement runs in a transaction that renews the
// lease first, on itself (the reasoning is CacheStatesFenced's — a snapshot
// committed late by a demoted writer overwrites the successor's fresher one,
// and the successor's own skip cache never asks for it again). Without a
// guard the statement runs as it always did.
func WriteSnapshotsFenced(ctx context.Context, orm *gorm.DB, rows []SnapshotRow, fence *syncinfra.LeaseGuard) error {
	now := time.Now().Unix()
	for len(rows) > 0 {
		batch := rows
		if len(batch) > snapshotBatch {
			batch = batch[:snapshotBatch]
		}
		rows = rows[len(batch):]

		var sb strings.Builder
		args := make([]any, 0, 3*len(batch)+len(batch)+1)
		sb.WriteString("UPDATE nasub_channel SET cached_status = CASE id")
		for _, r := range batch {
			sb.WriteString(" WHEN ? THEN ")
			args = append(args, r.ChannelID)
			if r.Snapshot.Status > 0 {
				sb.WriteString("?")
				args = append(args, r.Snapshot.Status)
			} else {
				sb.WriteString("cached_status") // unknown: keep the last known
			}
		}
		quotaExpr := snapshotQuotaExpr(orm)
		sb.WriteString(" ELSE cached_status END, cached_used_quota = CASE id")
		for _, r := range batch {
			sb.WriteString(" WHEN ? THEN ")
			args = append(args, r.ChannelID)
			if r.Snapshot.KeepQuota {
				sb.WriteString("cached_used_quota") // 换算系数未知：保留列值
			} else {
				sb.WriteString(quotaExpr) // 只向前：高读数不被低读数打回
				args = append(args, r.Snapshot.UsedQuota)
			}
		}
		// models_synced 只在快照真带了模型（非空）时覆盖：空 = 本次读没有
		// 模型可记，保留旧值——与 cached_status 的 0 同款语义。
		sb.WriteString(" ELSE cached_used_quota END, models_synced = CASE id")
		for _, r := range batch {
			args = append(args, r.ChannelID)
			if r.Snapshot.Models != "" {
				sb.WriteString(" WHEN ? THEN ?")
				args = append(args, r.Snapshot.Models)
			} else {
				sb.WriteString(" WHEN ? THEN models_synced")
			}
		}
		sb.WriteString(" ELSE models_synced END, cached_updated_at = ? WHERE id IN (")
		args = append(args, now)
		for i, r := range batch {
			if i > 0 {
				sb.WriteString(",")
			}
			sb.WriteString("?")
			args = append(args, r.ChannelID)
		}
		sb.WriteString(")")

		run := func(db *gorm.DB) error { return db.Exec(sb.String(), args...).Error }
		var err error
		if fence == nil {
			err = run(orm.WithContext(ctx))
		} else {
			err = orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				// 续约是事务的第一条语句：与快照一起落、一起作废。
				if !fence.FenceOn(ctx, tx) {
					return syncinfra.ErrLeaseLost
				}
				return run(tx)
			})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// live is a placement whose new-api channel is there.
type live struct {
	pool *connection.Pool
	p    Placement
	c    newapi.Channel
}

// target is a channel of the caller's scope as the pools have it now.
type target struct {
	m     Mapping
	lives []live  // by seq; the first leads
	down  []int64 // pools of created placements that could not be read
}

func resolve(m Mapping, rowsFound map[PoolChannel]newapi.Channel, down map[PoolChannel]bool, pools *connection.Pools) target {
	t := target{m: m}
	for _, p := range m.Placements {
		if p.State != "created" {
			continue
		}
		k := PoolChannel{PoolID: p.PoolID, NewAPIID: p.NewAPIID}
		if down[k] {
			t.down = append(t.down, p.PoolID)
		} else if c, ok := rowsFound[k]; ok {
			t.lives = append(t.lives, live{pools.Get(p.PoolID), p, c})
		}
	}
	return t
}

// pushing says some placement is not created yet.
func (t target) pushing() bool {
	return slices.ContainsFunc(t.m.Placements, func(p Placement) bool { return p.State == "pending" || p.State == "pushing" })
}

// gone: no pool has the channel or will get it.
func (t target) gone() bool { return len(t.lives) == 0 && len(t.down) == 0 && !t.pushing() }

// unreachable answers why no site can take an operation for a channel that
// has nothing live and nothing coming, nil when it is not that channel. A
// creation that failed never reached the site — nothing there to edit, and
// 方案 B keeps no key to push with — so it must not read as a channel the
// site deleted: the remedy is another onboarding, not a lookup on the site.
func (t target) unreachable() error {
	if !t.gone() {
		return nil
	}
	if slices.ContainsFunc(t.m.Placements, func(p Placement) bool { return p.State == "failed" }) {
		return errCreateFailed
	}
	return errGone
}

// need is for what only a live new-api channel can do.
func (t target) need() error {
	switch {
	case len(t.lives) > 0:
		return nil
	case len(t.down) > 0:
		return errPoolDown
	case t.pushing():
		return errPushing
	case slices.ContainsFunc(t.m.Placements, func(p Placement) bool { return p.State == "failed" }):
		return errFailed
	}
	return errGone
}

// lead is the live placement an operation on one pool uses: the first, or for
// an admin asking for one with poolID (> 0), that pool's.
func lead(t target, poolID int64) (live, error) {
	if err := t.need(); err != nil {
		return live{}, err
	}
	if poolID == 0 {
		return t.lives[0], nil
	}
	for _, l := range t.lives {
		if poolID == l.pool.ID {
			return l, nil
		}
	}
	return live{}, errf(http.StatusNotFound, "该渠道在此站点没有可用的投放")
}

// fanOut runs fn on every live placement. pending are the pools it did not
// reach, those down included, which the push worker brings in line; err is the
// first failure, and the answer when it is the only outcome (failed).
func (t target) fanOut(fn func(live) error) (pending []int64, err error) {
	pending = slices.Clone(t.down)
	for _, l := range t.lives {
		if e := fn(l); e != nil {
			var ce *connection.Error
			if errors.As(e, &ce) {
				log.Printf("push %s: %s", naslog.KV("channel", t.m.ChannelID, "pool", l.pool.ID), ce.Msg)
			}
			pending, err = append(pending, l.pool.ID), cmp.Or(err, e)
		}
	}
	return pending, err
}

// delivered answers the live pools a fan-out reached with what it sent: the
// ones its pending left out.
func (t target) delivered(pending []int64) []int64 {
	var fresh []int64
	for _, l := range t.lives {
		if !slices.Contains(pending, l.pool.ID) {
			fresh = append(fresh, l.pool.ID)
		}
	}
	return fresh
}

// recordKeyRotation leaves the trace a key-carrying edit must not lose. The
// pools that did not take the new key keep running the previous one, and
// nothing can deliver it to them later — 方案 B keeps no key, and the push
// worker's catch-up patch carries no key field. So those placements are
// marked with when they were left behind (the pages read it as 旧钥仍在站点
// 生效), and the ones that took the key are unmarked. A refused edit (accepted
// false) recorded nothing locally, so its misses are only marked when another
// pool did take the key — the pools then really are on different keys. When
// none did, the rotation was refused everywhere: no pool is behind. Best-
// effort: the pools are what they are whatever this write does; a failure is
// logged and costs the visibility, not the edit.
func recordKeyRotation(ctx context.Context, orm *gorm.DB, t target, key string, pending []int64, accepted bool) {
	if key == "" {
		return
	}
	fresh := t.delivered(pending)
	if len(fresh) == 0 && (len(pending) == 0 || !accepted) {
		return
	}
	if err := MarkKeyRotation(ctx, orm, t.m.ChannelID, fresh, pending, time.Now().Unix()); err != nil {
		log.Printf("channel %d: record the key rotation (took it %v, missed it %v): %v",
			t.m.ChannelID, fresh, pending, err)
	}
}

// staleKeys sums up the placements still running the channel's previous key
// (models.ChannelPlacement.KeyStaleAt): how many, and since when the oldest
// of them was left behind (Unix seconds; 0 with none). Only a placement the
// site still has counts — live, or unread because its pool is down; one the
// site deleted carries no key any more, whatever it was left with. It is
// staleKeyCond in Go, for the channel rows the pages show.
func (t target) staleKeys() (n int, since int64, stopped int) {
	note := func(p Placement) {
		if p.KeyStaleAt <= 0 {
			return
		}
		n++
		if p.KeyStaleStopped > 0 {
			stopped++
		}
		if since == 0 || p.KeyStaleAt < since {
			since = p.KeyStaleAt
		}
	}
	for _, l := range t.lives {
		note(l.p)
	}
	for _, p := range t.m.Placements {
		if p.State == "created" && slices.Contains(t.down, p.PoolID) {
			note(p)
		}
	}
	return n, since, stopped
}

// Spec is what every pool gets of a channel: its key, name, remark and status
// are added when it is pushed. ProxySealed is the template's egress proxy
// snapshotted at submission ([]byte marshals as base64): the pusher opens it
// and routes this channel's create/test calls through it. It never leaves
// this system — CreateRequest carries only the ChannelInput.
type Spec struct {
	newapi.ChannelInput
	Mode         string `json:"mode"` // single or multi_to_single
	MultiKeyMode string `json:"multi_key_mode,omitempty"`
	ProxySealed  []byte `json:"proxy_sealed,omitempty"`
}

// parseSpec reads a channel's spec; unreadable logs and answers as an empty
// one (written by this package only).
func parseSpec(raw json.RawMessage) Spec {
	var sp Spec
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &sp); err != nil {
			log.Printf("unreadable channel spec: %v", err)
		}
	}
	return sp
}

// PlacementView shows the state and pool of each placement, an admin also why
// it failed, a full-data caller also its new-api id.
type PlacementView struct {
	State    string `json:"state"`
	PoolID   int64  `json:"pool_id,omitempty"`
	PoolName string `json:"pool_name,omitempty"`
	Error    string `json:"error,omitempty"`
	NewAPIID int    `json:"newapi_channel_id,omitempty"`
	StateAt  int64  `json:"state_at,omitempty"`
	Stale    bool   `json:"stale,omitempty"`
}

// pushState sums up the placements: pending before any is created, done when
// all are, failed when one failed and none is created, partial otherwise.
func pushState(ps []Placement) string {
	created, failed := 0, 0
	for _, p := range ps {
		switch p.State {
		case "created":
			created++
		case "failed":
			failed++
		}
	}
	switch {
	case len(ps) > 0 && created == len(ps):
		return "done"
	case created > 0:
		return "partial"
	case failed > 0:
		return "failed"
	}
	return "pending"
}

// merged is the one row the pages show of a channel: the lead pool's, enabled
// if any pool has it enabled, the used quota of all of them in the home pool's
// unit and the latest balance. Without any live row it is made of the local
// record.
func merged(pools *connection.Pools, t target) (c newapi.Channel, exists bool) {
	if len(t.lives) == 0 {
		sp := parseSpec(t.m.Spec)
		c = newapi.Channel{ID: t.m.ChannelID, Name: t.m.Name, Type: sp.Type, Models: sp.Models, Group: sp.Group,
			CreatedTime: t.m.CreatedAt, ChannelInfo: json.RawMessage("{}")}
		if t.pushing() { // the status it will be created with
			c.Status = t.m.WantStatus
		}
		if t.m.CachedUsedQuota != nil { // 站点读不到：消耗列保留最后一次同步的已使用
			c.UsedQuota = int64(math.Round(*t.m.CachedUsedQuota))
		}
		// 失联行没有站点缓存可透传：注入最后同步留存的上架状态（lead 站点
		// 优先），失联页明细的状态列靠它继续显示远端原因。
		for _, p := range t.m.Placements {
			if p.CachedPublication != "" {
				c.OtherInfo = p.CachedPublication
				break
			}
		}
		return c, len(t.down) > 0
	}
	c = t.lives[0].c
	c.ID, c.UsedQuota = t.m.ChannelID, 0
	// 模型范围以本地 spec 为准：new-api 的管理读接口有 SYNC_FREQUENCY 内存
	// 缓存（约 60 秒），编辑刚保存时站点行还是旧值，列表/编辑回填会晚一分
	// 钟才反映收窄。spec 是运营者刚写入的权威意图（未送达的站点由 worker
	// 按 spec 补推），展示读写模型而不是读投影；名字仍用站点真名（pushName
	// 形态，SetKey 的同名约束）。
	if sp := parseSpec(t.m.Spec); sp.Models != "" {
		c.Models = sp.Models
	}
	statuses := map[int]bool{}
	for _, l := range t.lives {
		statuses[l.c.Status] = true
		if f, ok := factor(pools, l.pool); ok {
			c.UsedQuota += scale(l.c.UsedQuota, f)
		}
	}
	switch {
	case statuses[1]:
		c.Status = 1
	case statuses[3]:
		c.Status = 3
	default:
		c.Status = 2
	}
	return c, true
}

// factor converts a pool's quota into the home pool's, which the pages show
// money in; false while either is not known.
func factor(pools *connection.Pools, p *connection.Pool) (float64, bool) {
	home := pools.Home()
	if home == nil {
		return 0, false
	}
	return home.QuotaPerUnit / p.QuotaPerUnit, home.QuotaPerUnit > 0 && p.QuotaPerUnit > 0
}

func scale(quota int64, factor float64) int64 {
	if factor == 1 {
		return quota
	}
	return int64(math.Round(float64(quota) * factor))
}

// UpstreamErr turns a failed new-api call into a 502. new-api's own refusal,
// from which the client has hidden any quoted key, is passed on so the user
// sees why. Any other failure names new-api's internal address, and this text
// reaches users and the audit log they read, so the full error goes to the
// server log only.
func UpstreamErr(err error) error {
	var rej *newapi.Rejected
	if errors.As(err, &rej) {
		return errf(http.StatusBadGateway, "%s", rej.Message)
	}
	log.Printf("new-api call failed: %v", err)
	if strings.Contains(err.Error(), ": HTTP 429:") {
		return errf(http.StatusBadGateway, "new-api 限流，请约 3 分钟后再试")
	}
	return errf(http.StatusBadGateway, "new-api 暂时不可用")
}

// CachedRow is the row a placement was last read with, exported for the push
// worker's own reads: nil if new-api no longer had it, errNotRead before the
// first read.
func CachedRow(p Placement) (*newapi.Channel, error) { return cached(p) }

// ErrNotRead says the push worker has not read the placement's row yet.
var ErrNotRead = errNotRead

// Recache is recache for the push worker: after a write that went through a
// pool, keep that placement's cached row and the channel's snapshot columns
// in step. fence 是写者的围栏租约（worker 传 p.Fence；无租约的调用方传 nil）。
func Recache(ctx context.Context, orm *gorm.DB, pool *connection.Pool, newapiID int, c newapi.Channel, edit func(*newapi.Channel), snapshotFor int, fence *syncinfra.LeaseGuard) {
	recache(ctx, orm, pool, newapiID, c, edit, snapshotFor, fence)
}

// ParseSpec is parseSpec for the push worker.
func ParseSpec(raw json.RawMessage) Spec { return parseSpec(raw) }

// RowsOf is rows for the push worker's snapshot pass.
func RowsOf(ms []Mapping, pools *connection.Pools) (map[PoolChannel]newapi.Channel, map[PoolChannel]bool) {
	return rows(ms, pools)
}

// ResolveOf is resolve for the push worker's snapshot pass.
func ResolveOf(m Mapping, found map[PoolChannel]newapi.Channel, down map[PoolChannel]bool, pools *connection.Pools) target {
	return resolve(m, found, down, pools)
}

// MergedOf is merged for the push worker's snapshot pass: the second return
// says whether any pool had the channel.
func MergedOf(pools *connection.Pools, t target) (newapi.Channel, bool) { return merged(pools, t) }
