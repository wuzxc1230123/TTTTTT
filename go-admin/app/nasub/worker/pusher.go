package worker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/dataalert"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/secret"
)

const (
	pushMaxAttempts = 10
	pushCooldown    = time.Minute // a pool that failed is left alone this long
	pushBackoffMax  = time.Hour
	// A pool's channels are read this often, from new-api's list while it has
	// at most statePages pages, else one by one.
	stateEvery = 5 * time.Minute
	stateAgain = time.Minute // while stateRate left some unread
	statePages = 30
	// stateReserve of the pages are left to the reads by id while the last
	// round could not do them all.
	stateReserve = 5
)

// new-api limits this host to 360 calls in 180s, which the pages and the log
// sync share: the worker's own calls, and its reads of channel lists.
var (
	pushRate  = rateWindow{limit: 60, per: 180 * time.Second}
	stateRate = rateWindow{limit: 30, per: 180 * time.Second}
)

// rateWindow hands out limit units per key in each fixed window.
type rateWindow struct {
	limit int
	per   time.Duration
	mu    sync.Mutex
	start time.Time
	used  map[int]int
}

// take counts up to n units of key and returns how many were granted.
func (w *rateWindow) take(key, n int) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if now := time.Now(); now.Sub(w.start) >= w.per {
		w.start, w.used = now, map[int]int{}
	}
	n = min(n, w.limit-w.used[key])
	w.used[key] += n
	return n
}

// Pusher creates the channels recorded by a submission in their pools and
// brings created ones in line with what was changed since, one new-api write
// at a time. It runs under the worker lock. A channel's key is decrypted only
// here, only in memory. Its refresh pass also feeds the snapshot columns the
// list page reads (D16) — sync-only means it reads every pool, which the
// source system only did for pools without a database.
type Pusher struct {
	DB    *gorm.DB
	Pools func() *connection.Pools // the runtime set, hot-reloaded
	Box   *secret.Box
	// Every 是渠道快照同步间隔（extend.nasub.channelevery）；零值退回
	// 编译期默认 stateEvery。
	Every time.Duration

	cooling map[int64]time.Time // pool -> until when it is left alone
	due     map[int64]time.Time // pool -> when its channels are read next
	unread  map[int64]bool      // pool -> stateRate left reads by id undone
	// lastCache is the previous refresh round's serialized row per new-api
	// channel per pool: the write-amplification guard for CacheStates.
	lastCache map[int64]map[int]string
	offset    map[int64]time.Duration
}

// Run drains the queue every every until ctx ends.
func (p *Pusher) Run(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		p.Drain(ctx)
		p.Refresh(ctx)
		p.metrics(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Drain carries out the jobs that are due, until none is left of the pools
// that can take them.
func (p *Pusher) Drain(ctx context.Context) {
	for ctx.Err() == nil {
		j, err := channels.ClaimJob(ctx, p.DB, p.skip())
		if errors.Is(err, channels.ErrNotFound) {
			return
		}
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("push worker: claim a job: %v", err)
			}
			return
		}
		p.run(ctx, j)
	}
}

// skip is the pools no job may go to now: cooling down, or down.
func (p *Pusher) skip() []int64 {
	var out []int64
	now := time.Now()
	pools := p.Pools()
	if pools == nil {
		return out
	}
	for _, pool := range pools.List() {
		if pool.Reason != "" || p.cooling[pool.ID].After(now) {
			out = append(out, pool.ID)
		}
	}
	return out
}

func (p *Pusher) cool(poolID int64) {
	if p.cooling == nil {
		p.cooling = map[int64]time.Time{}
	}
	p.cooling[poolID] = time.Now().Add(pushCooldown)
}

// jobErr is a job that did not go through: Rejected means new-api refused it,
// which counts towards giving up a create; limited is new-api's rate limit or
// ours, which counts for nothing.
type jobErr struct {
	msg      string // a fixed text or new-api's masked refusal
	rejected bool
	limited  bool
}

func (e *jobErr) Error() string { return e.msg }

// callErr sorts a failed new-api call of pool; the full error goes to the
// server log.
func callErr(pool *connection.Pool, err error) *jobErr {
	var rej *newapi.Rejected
	if errors.As(err, &rej) {
		return &jobErr{msg: rej.Message, rejected: true}
	}
	log.Printf("push worker: pool %d %q: %s", pool.ID, pool.Name, logged(err))
	if strings.Contains(err.Error(), ": HTTP 429:") {
		return &jobErr{msg: "new-api 限流", limited: true}
	}
	return &jobErr{msg: "new-api 暂时不可用"}
}

// logged is err for the server log, without the address of the pool's new-api:
// the log names the pool.
func logged(err error) string {
	s := err.Error()
	var ue *url.Error
	if errors.As(err, &ue) {
		s = strings.ReplaceAll(s, strconv.Quote(ue.URL), "(new-api)")
	}
	// A dial error names the host:port it could not reach.
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Addr != nil {
		s = strings.ReplaceAll(s, oe.Addr.String(), "(new-api)")
	}
	return s
}

var errRate = &jobErr{msg: "推送太频繁，稍后继续", limited: true}

// write counts one new-api call of the worker to pool against pushRate.
func write(poolID int64) error {
	if pushRate.take(int(poolID), 1) == 0 {
		return errRate
	}
	return nil
}

func (p *Pusher) run(ctx context.Context, j channels.Job) {
	pool := poolOf(p.Pools(), j.PoolID)
	var err error
	switch {
	case pool == nil || pool.Reason != "":
		err = &jobErr{msg: "站点不可用", limited: true}
	case j.State == "pushing":
		err = p.create(ctx, pool, j)
	default:
		err = p.reconcile(ctx, pool, j)
	}
	var je *jobErr
	if err == nil || !errors.As(err, &je) {
		if err != nil {
			log.Printf("push worker: channel %d in pool %d: %s", j.ChannelID, j.PoolID, logged(err))
		}
		return
	}
	p.cool(j.PoolID)
	if j.State == "pushing" && !je.limited && (je.rejected || j.Attempts+1 >= pushMaxAttempts) {
		if err := channels.FailPush(ctx, p.DB, j.ChannelID, j.PoolID, je.msg); err != nil {
			log.Printf("push worker: give up channel %d in pool %d: %v", j.ChannelID, j.PoolID, err)
			return
		}
		p.auditSystem(ctx, "channel.push", j.ChannelID, false, map[string]any{"error": je.msg, "pool_id": j.PoolID})
		return
	}
	after := min(30*time.Second<<min(j.Attempts, 7), pushBackoffMax)
	if je.limited {
		after = pushCooldown
	}
	if err := channels.Backoff(ctx, p.DB, j.ChannelID, j.PoolID, after, je.msg, !je.limited); err != nil && !errors.Is(err, channels.ErrNotFound) {
		log.Printf("push worker: put off channel %d in pool %d: %v", j.ChannelID, j.PoolID, err)
	}
}

// create pushes a channel to a pool. The remark is looked up first, every
// time: a create of an earlier attempt may have gone through without its
// answer, or the worker died before recording it.
func (p *Pusher) create(ctx context.Context, pool *connection.Pool, j channels.Job) error {
	if found, err := p.byRemark(ctx, pool, j); err != nil || found {
		return err
	}
	// 方案 B：系统不保存密钥，worker 的补推没有密钥可用。新上号已是请求内
	// 同步推送（推送成功才落库），能走到这里的 pending 都是历史遗留行——
	// 明确失败并指路，不再无限退避重试。
	return &jobErr{msg: "系统不保存密钥，该渠道当时未能推送到站点；请删除后重新上号，或在「修改渠道」重新提交密钥保存", rejected: true}
}

// byRemark records the new-api channel of j's remark, if there is one. There
// is no database to look it up in (sync-only): new-api's own list, three
// pages at most, or back to 5 minutes before the create was first tried.
func (p *Pusher) byRemark(ctx context.Context, pool *connection.Pool, j channels.Job) (bool, error) {
	var ids []int
	var err error
	for page := 1; page <= 3; page++ {
		if err := write(pool.ID); err != nil {
			return false, err
		}
		cs, total, cerr := pool.API.RecentChannels(ctx, page)
		if cerr != nil {
			err = cerr
			break
		}
		older := false
		for _, c := range cs {
			if c.Remark == j.Remark {
				ids = append(ids, c.ID)
			}
			older = older || c.CreatedTime < j.StartedAt-300
		}
		if older || len(cs) == 0 || page*newapi.ChannelPageSize >= total {
			break
		}
	}
	if err != nil {
		var limited *jobErr // our rate limit
		if errors.As(err, &limited) {
			return false, err
		}
		je := callErr(pool, err) // a refused read gives up nothing
		je.rejected = false
		return false, je
	}
	if len(ids) == 0 {
		return false, nil
	}
	if len(ids) > 1 {
		log.Printf("ORPHAN new-api channels %v in pool %d share remark=%s: channel %d takes %d", ids[1:], pool.ID, j.Remark, j.ChannelID, ids[0])
	}
	return true, p.record(ctx, pool, j, ids[0])
}

// record registers the new-api channel a create made. Whether it took the
// status it was sent with is not known, so a want_status other than 1 leaves
// status_dirty, to be confirmed. A placement no longer being pushed (the
// channel was purged meanwhile) leaves an orphan, deleted at once: the one
// place this system calls new-api's DELETE.
func (p *Pusher) record(ctx context.Context, pool *connection.Pool, j channels.Job, newapiID int) error {
	err := channels.MarkCreated(ctx, p.DB, j.ChannelID, pool.ID, newapiID, 1, channels.ParseSpec(j.Spec).Mode == "multi_to_single")
	detail := map[string]any{"pool_id": pool.ID, "newapi_channel_id": newapiID, "remark": j.Remark}
	if !errors.Is(err, channels.ErrNotFound) {
		if err == nil {
			p.auditSystem(ctx, "channel.push", j.ChannelID, true, detail)
			delete(p.due, pool.ID) // the pages read the new channel from there
		}
		return err
	}
	ok := true
	if err := pool.API.DeleteChannel(ctx, newapiID); err != nil {
		ok, detail["error"] = false, callErr(pool, err).msg
		log.Printf("ORPHAN new-api channel %d in pool %d remark=%s: its channel is gone and the compensating delete failed", newapiID, pool.ID, j.Remark)
	}
	p.auditSystem(ctx, "channel.create_compensate", j.ChannelID, ok, detail)
	return nil
}

// reconcile brings a created placement in line with what is flagged dirty.
func (p *Pusher) reconcile(ctx context.Context, pool *connection.Pool, j channels.Job) error {
	c, exists, err := p.current(ctx, pool, j)
	if err != nil {
		return err
	}
	if !exists { // deleted in new-api's panel: nothing left to bring in line
		return p.clear(ctx, j)
	}
	have := 0 // unknown: the row was not read yet
	if c != nil {
		have = c.Status
	}
	// A cached status can be behind, so the status is always sent.
	if j.StatusDirty {
		if err := write(pool.ID); err != nil {
			return err
		}
		changed, err := pool.API.SetStatus(ctx, j.NewAPIID, j.WantStatus)
		if err != nil {
			return callErr(pool, err)
		}
		if !changed && have != j.WantStatus { // new-api's cache has not learned the channel yet
			return &jobErr{msg: "new-api 尚未同步该渠道", limited: true}
		}
	}
	sp := channels.ParseSpec(j.Spec)
	if j.ConfigDirty {
		if err := write(pool.ID); err != nil {
			return err
		}
		// config_dirty 的语义是「按新 spec 补推」（SetKey 的 patch 形式）。
		// 方案 B 下系统不保存密钥：patch 不带 key 字段，站点保留其现有
		// 密钥，附加配置与模型照常补达——轮换的新密钥对当时离线的站点
		// 无法自动补推，恢复后需重新提交密钥。
		if err := pool.API.SetKey(ctx, j.NewAPIID, "", j.Name, sp.Models, sp.Extra); err != nil {
			return callErr(pool, err)
		}
	}
	if j.KeysDirty {
		if err := p.alignKeys(ctx, pool, j); err != nil {
			return err
		}
	}
	if c != nil {
		channels.Recache(ctx, p.DB, pool, j.NewAPIID, *c, func(row *newapi.Channel) {
			if j.StatusDirty {
				row.Status = j.WantStatus
			}
			if j.ConfigDirty {
				row.Name, row.Models = j.Name, sp.Models
			}
		}, j.ChannelID)
	}
	return p.clear(ctx, j)
}

// current is j's new-api row, exists false if new-api no longer has it: the
// row last read, nil before the first read.
func (p *Pusher) current(ctx context.Context, pool *connection.Pool, j channels.Job) (c *newapi.Channel, exists bool, err error) {
	m, err := channels.MappingOne(ctx, p.DB, j.ChannelID, channels.Filter{})
	if errors.Is(err, channels.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	for _, pl := range m.Placements {
		if pl.PoolID != pool.ID {
			continue
		}
		c, err := channels.CachedRow(pl)
		if errors.Is(err, channels.ErrNotRead) {
			return nil, true, nil
		}
		return c, err == nil && c != nil, err
	}
	return nil, false, nil
}

// Refresh reads the channels of every pool that is due, for the pages and the
// group filter, notes those new-api no longer has, and rewrites the snapshot
// columns (D16). Pools start staggered by id, so a restart does not send every
// list read at the same moment (design doc C3). A pool whose reads stateRate
// cut short is due again sooner.
func (p *Pusher) Refresh(ctx context.Context) {
	if p.due == nil {
		p.due, p.unread, p.offset = map[int64]time.Time{}, map[int64]bool{}, map[int64]time.Duration{}
	}
	pools := p.Pools()
	if pools == nil {
		return
	}
	every := p.Every
	if every <= 0 {
		every = stateEvery
	}
	for _, pool := range pools.List() {
		if ctx.Err() != nil || pool.Reason != "" || time.Now().Before(p.due[pool.ID]) {
			continue
		}
		if _, set := p.offset[pool.ID]; !set { // first round after a reload: stagger by id
			// 错峰随间隔自适应：默认 5 分钟仍是 %5，更短的间隔按分钟数取模
			slots := int(every / time.Minute)
			if slots < 1 {
				slots = 1
			}
			p.offset[pool.ID] = time.Duration(int(pool.ID)%slots) * time.Minute
			p.due[pool.ID] = time.Now().Add(p.offset[pool.ID])
			if p.offset[pool.ID] > 0 {
				continue
			}
		}
		left, err := p.readChannels(ctx, pool, p.unread[pool.ID])
		p.due[pool.ID] = time.Now().Add(every)
		if left > 0 {
			p.due[pool.ID] = time.Now().Add(stateAgain)
		}
		p.unread[pool.ID] = left > 0
		if err != nil && ctx.Err() == nil {
			log.Printf("push worker: read the channels of pool %d, those not read stay as last read: %s", pool.ID, logged(err))
		}
	}
}

// readChannels caches the rows of the channels placed in a pool: those on
// new-api's list while it is short enough to read whole (100 a call), every
// other one by its id, the longest unread first. Only new-api saying it has no
// such id marks one gone. left is how many stateRate left unread.
func (p *Pusher) readChannels(ctx context.Context, pool *connection.Pool, reserve bool) (left int, err error) {
	ms, err := channels.Mappings(ctx, p.DB, channels.Filter{})
	if err != nil {
		return 0, err
	}
	var ours []channels.Placement
	for _, m := range ms {
		for _, pl := range m.Placements {
			if pl.PoolID == pool.ID && pl.State == "created" {
				ours = append(ours, pl)
			}
		}
	}
	slices.SortFunc(ours, func(a, b channels.Placement) int { return cmp.Compare(a.CachedAt, b.CachedAt) })
	want := map[int]bool{}
	for _, pl := range ours {
		want[pl.NewAPIID] = true
	}
	rows, whole := map[int]*newapi.Channel{}, false
	pages := statePages
	if reserve {
		pages -= stateReserve
	}
	for page := 1; page <= pages && stateRate.take(int(pool.ID), 1) > 0; page++ {
		cs, total, err := pool.API.RecentChannels(ctx, page)
		if err != nil {
			return 0, err
		}
		for _, c := range cs {
			if want[c.ID] {
				row := c.Channel
				rows[c.ID] = &row
			}
		}
		// A list too long to read whole is read no further than its first page.
		if whole = len(cs) == 0 || page*newapi.ChannelPageSize >= total; whole || total > statePages*newapi.ChannelPageSize {
			break
		}
	}
	// Beyond the pages read, or moved by a delete while they were read.
	var rest []int
	for _, pl := range ours {
		if _, ok := rows[pl.NewAPIID]; !ok {
			rest = append(rest, pl.NewAPIID)
		}
	}
	left, err = p.readStates(ctx, pool, rest, rows)
	p.mergeLogQuota(ctx, pool, rows)
	// Write amplification guard: most rows are unchanged round over round
	// (status and quota idle), and an unconditional per-row UPDATE per
	// placement per pool per 5 minutes scales badly. Only the rows whose
	// JSON actually moved (or vanished) are persisted this round; a restart
	// starts from an empty diff set, i.e. one full write, then settles.
	changed := p.diffCache(pool.ID, rows)
	if len(changed) > 0 {
		if cerr := channels.CacheStates(ctx, p.DB, pool.ID, changed); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}
	// 本轮刚从远端读到的行就是最新事实：快照直接用它，而不是等下一轮的
	// 缓存读——否则远端刚发生的状态变化要晚整整一轮（5 分钟）才落到
	// 渠道列表上。
	p.snapshots(ctx, ms, pool.ID, rows)
	return left, err
}

// mergeLogQuota repairs the consumed quota of rows the far side reports as 0.
// The list's 消耗口径 is the site channel row's used_quota, but deployments
// exist whose relay never moves that column (its logs do move) — such a
// channel would sit at $0.00 forever, disagreeing with its own 实时账单. For
// every row still at zero this asks the site's log stat (consume logs only,
// type 2, no time bounds — the exact sum the bill page shows) and takes it
// when larger. Rows already above zero are the site's own bookkeeping and are
// left alone, so a healthy site pays not a single extra call. The stat shares
// the stateRate budget with the row reads: what the reads leave, the stats
// may spend — a pool too big to stat whole just corrects a slice per round,
// the rest staying at their row value until a later round. The first failure
// ends the pass: a refused or limited stat means the rest would fail too, and
// everything keeps the pre-fix behaviour (row value) for this round.
func (p *Pusher) mergeLogQuota(ctx context.Context, pool *connection.Pool, rows map[int]*newapi.Channel) {
	for id, c := range rows {
		if c == nil || c.UsedQuota > 0 {
			continue
		}
		if stateRate.take(int(pool.ID), 1) == 0 {
			return
		}
		stat, err := pool.API.LogStat(ctx, id, newapi.LogQuery{})
		if err != nil {
			log.Printf("push worker: pool %d %q: log stat of channel %d: %s", pool.ID, pool.Name, id, logged(err))
			return
		}
		if stat.Quota > c.UsedQuota {
			c.UsedQuota = stat.Quota
		}
	}
}

// diffCache filters rows to those whose serialized form differs from the
// last round's, and remembers this round's forms. A nil row (new-api no longer has
// the channel) always counts as changed: it clears the cache.
func (p *Pusher) diffCache(poolID int64, rows map[int]*newapi.Channel) map[int]*newapi.Channel {
	if p.lastCache == nil {
		p.lastCache = map[int64]map[int]string{}
	}
	prev := p.lastCache[poolID]
	next := make(map[int]string, len(rows))
	out := map[int]*newapi.Channel{}
	for id, c := range rows {
		if c == nil {
			if prev != nil {
				if _, had := prev[id]; had {
					continue // absent last round too, cache already clear
				}
			}
			out[id] = nil
			next[id] = ""
			continue
		}
		b, err := json.Marshal(c)
		if err != nil {
			out[id] = c // unserializable: fall back to writing it
			continue
		}
		h := string(b)
		next[id] = h
		if prev == nil || prev[id] != h {
			out[id] = c
		}
	}
	p.lastCache[poolID] = next
	return out
}

// readStates reads ids of a pool one at a time into rows, as far as stateRate
// allows: the row, or nil for an id new-api does not have. It stops at the
// first failure: the rest stay as last read. left is how many stateRate left
// unread.
func (p *Pusher) readStates(ctx context.Context, pool *connection.Pool, ids []int, rows map[int]*newapi.Channel) (left int, err error) {
	for i, id := range ids {
		if stateRate.take(int(pool.ID), 1) == 0 {
			return len(ids) - i, nil
		}
		c, err := pool.API.Channel(ctx, id)
		if errors.Is(err, newapi.ErrNoChannel) {
			rows[id] = nil
			continue
		}
		if err == nil {
			rows[id] = &c
		}
		if err != nil {
			return 0, fmt.Errorf("channel %d: %w", id, err)
		}
	}
	return 0, nil
}

// snapshots rewrites every channel's merged snapshot columns from the cached
// rows (D16): the list page then reads only local columns. ms is the mapping
// set the caller (readChannels) already loaded — the refresh pass used to
// load it a second time per pool, doubling the full-table read. fresh holds
// the rows just read from poolID this round: they override the cached copy,
// so a status that changed on the far side lands in the list this round, not
// one round late.
//
// On the way it watches the money: m.CachedUsedQuota is what the last sync
// wrote, and the merged value only ever grows — a real shrink (past
// dataalert.Dropped's tolerance) is a data problem on the far side or in the
// sync itself, recorded as an open alert; a value back at or above the open
// row's baseline closes it. A channel whose pool could not be read keeps its
// cached value, so an unreachable pool files nothing.
func (p *Pusher) snapshots(ctx context.Context, ms []channels.Mapping, poolID int64, fresh map[int]*newapi.Channel) {
	pools := p.Pools()
	if pools == nil {
		return
	}
	found, down := channels.RowsOf(ms, pools)
	for id, c := range fresh {
		if c != nil {
			found[channels.PoolChannel{PoolID: poolID, NewAPIID: id}] = *c
		}
	}
	ids := make([]int64, len(ms))
	for i, m := range ms {
		ids[i] = int64(m.ChannelID)
	}
	open := dataalert.OpenMap(ctx, p.DB, dataalert.KindUsedQuotaDrop, ids)
	for _, m := range ms {
		t := channels.ResolveOf(m, found, down, pools)
		c, _ := channels.MergedOf(pools, t)
		if old := m.CachedUsedQuota; old != nil {
			nowV := float64(c.UsedQuota)
			if dataalert.Dropped(*old, nowV) {
				dataalert.Record(ctx, p.DB, dataalert.KindUsedQuotaDrop, dataalert.TargetChannel,
					int64(m.ChannelID), *old, nowV, map[string]any{"name": m.Name})
			} else if row, isOpen := open[int64(m.ChannelID)]; isOpen && nowV >= row.OldValue {
				dataalert.Recover(ctx, p.DB, dataalert.KindUsedQuotaDrop, dataalert.TargetChannel,
					int64(m.ChannelID), nowV)
			}
		}
		channels.WriteSnapshot(ctx, p.DB, m.ChannelID, channels.Snapshot{Status: c.Status, UsedQuota: c.UsedQuota})
	}
}

func (p *Pusher) clear(ctx context.Context, j channels.Job) error {
	if err := channels.ClearDirty(ctx, p.DB, j); err != nil && !errors.Is(err, channels.ErrNotFound) {
		return err // ErrNotFound: flagged again meanwhile, the flags stay for the next round
	}
	return nil
}

// alignKeys gives j's placement the manually disabled keys (status 2) of the
// lead placement: the first created one, in a pool that is up, that is not
// itself behind; when every one is behind (each pool fell short at another
// key), the first created one, which all the others then follow. One whose
// keys new-api refuses to tell (deleted in its panel) hands the lead on to
// the next. Keys new-api disabled by itself (3) are left alone on both sides.
func (p *Pusher) alignKeys(ctx context.Context, pool *connection.Pool, j channels.Job) error {
	m, err := channels.MappingOne(ctx, p.DB, j.ChannelID, channels.Filter{})
	if errors.Is(err, channels.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	pools := p.Pools()
	if pools == nil {
		return nil
	}
	var leads, behind []*channels.Placement
	for i := range m.Placements {
		pl := &m.Placements[i]
		if q := pools.Get(pl.PoolID); pl.State != "created" || q == nil || q.Reason != "" {
			continue
		}
		if pl.PoolID != pool.ID && !pl.KeysDirty {
			leads = append(leads, pl)
		} else {
			behind = append(behind, pl)
		}
	}
	for _, lead := range append(leads, behind...) {
		if lead.PoolID == pool.ID { // j's placement leads: the keys stay as the request left them
			return nil
		}
		ref := pools.Get(lead.PoolID)
		want, err := ref.API.KeyStatuses(ctx, lead.NewAPIID)
		// Only a refusal of this channel (success=false, no HTTP error) moves the lead on;
		// a 401/403 or a failing new-api backs off, so a broken PAT cannot clear j's flag.
		if rej := (*newapi.Rejected)(nil); errors.As(err, &rej) && rej.Status == 0 {
			log.Printf("push worker: channel %d: keys of pool %d refused, the next placement leads: %v", j.ChannelID, ref.ID, err)
			continue
		}
		if err != nil {
			return callErr(ref, err)
		}
		return p.copyKeys(ctx, pool, j, want)
	}
	return nil // not reached: j's own placement is among them
}

// copyKeys enables and disables the keys of j's placement as want has them.
func (p *Pusher) copyKeys(ctx context.Context, pool *connection.Pool, j channels.Job, want []newapi.KeyStatus) error {
	have, err := pool.API.KeyStatuses(ctx, j.NewAPIID)
	if err != nil {
		return callErr(pool, err)
	}
	for i := range min(len(want), len(have)) {
		w, h := want[i].Status, have[i].Status
		if w == h || w == 3 || h == 3 {
			continue
		}
		if err := write(pool.ID); err != nil {
			return err
		}
		if err := pool.API.SetKeyEnabled(ctx, j.NewAPIID, i, w == 1); err != nil {
			return callErr(pool, err)
		}
	}
	return nil
}

// metrics records the queue depth of the push states once per round (B3).
func (p *Pusher) metrics(ctx context.Context) {
	var rows []struct {
		State string
		N     int64
	}
	if err := p.DB.WithContext(ctx).Model(&models.ChannelPlacement{}).
		Select("state, COUNT(*) AS n").Group("state").Scan(&rows).Error; err != nil {
		return
	}
	setPlacementCounts(rows)
}

func poolOf(pools *connection.Pools, id int64) *connection.Pool {
	if pools == nil {
		return nil
	}
	return pools.Get(id)
}

func (p *Pusher) auditSystem(ctx context.Context, action string, channelID int, ok bool, detail map[string]any) {
	d := audit.Detail{}
	for k, v := range detail {
		d[k] = v
	}
	if err := audit.Write(ctx, p.DB, audit.Record{ActorName: "system", Action: action,
		Target: "channel", TargetID: strconv.Itoa(channelID), Success: ok, Detail: d}); err != nil {
		log.Printf("audit %s channel %d: %v", action, channelID, err)
	}
}
