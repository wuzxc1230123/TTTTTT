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
	"hash/fnv"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/accounts"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// ErrNoPool means none of a template's pools takes new channels.
var ErrNoPool = errors.New("no pool takes new channels")

// ErrNotFound maps to a 404 that confirms nothing about scope.
var ErrNotFound = errors.New("not found")

// jobLease is how long a claimed job stays the claimer's: longer than any one
// new-api call, so a worker that lost its lock mid-call is not raced.
const jobLease = 5 * time.Minute

// Job is a placement the push worker claimed. A create (State pushing) has no
// key to carry — the system does not store keys (方案 B) — so a create the
// worker takes over can only fail with the re-submit hint. Lease (the row's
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
	Lease       int64 // Unix seconds, matches the row's next_attempt_at
}

// ClaimJob takes the next due job outside the pools in skip: dirty work on
// created placements first, as it may stop a supplier being charged, then
// creates in pools that take new channels. ErrNotFound when there is none. A
// create left pushing by a worker that died is claimed again once its lease
// ends; the worker looks it up by remark before creating anything.
//
// The SELECT ... FOR UPDATE SKIP LOCKED runs inside the same transaction as
// the UPDATE that claims the row, so two workers cannot take the same job
// (sqlite has no row locks: the claim reads unlocked there, which is the
// dialect switch the cache writer uses too).
// A candidate whose channel record is gone — purged, the row itself deleted —
// is garbage: its placements are removed in the same transaction and the next
// candidate is taken, so one stale row cannot poison the queue by failing the
// whole claim round forever.
//
// 软删的渠道不是垃圾，必须照常认领。SoftDelete 是意图先行：请求内没能把禁用
// 送达的站点留着 status_dirty，承诺由 worker 补到位（软删的渠道绝不能继续在
// 远端路由）；推送进行中被删的渠道也一样，创建落库时按 want_status 自查置
// 脏。渠道行在这里必须不带软删除作用域读：带作用域读不到软删行，会把「还没
// 禁用完的投放」当成孤儿删掉——站点上的渠道从此永远是启用的，本地再无记录。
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
		rowLock := ""
		if tx.Dialector.Name() == "mysql" {
			rowLock = " FOR UPDATE SKIP LOCKED"
		}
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
				  AND ((q.state = 'created' AND (q.status_dirty OR q.config_dirty OR q.keys_dirty)
				      AND q.key_stale_stopped = 0)
				    OR (q.state IN ('pending', 'pushing') AND np.accept_new = 1))
				ORDER BY q.state = 'created' DESC, q.next_attempt_at, q.channel_id, q.seq
				LIMIT 1`+rowLock, args...).Scan(&picked).Error; err != nil {
				return err
			}
			if len(picked) == 0 {
				return nil
			}
			p := picked[0]
			var ch models.Channel
			// Unscoped: a soft-deleted channel keeps its pending work (see the
			// comment above). Only a row that is physically gone is an orphan.
			if err := tx.Unscoped().First(&ch, "id = ?", p.ChannelId).Error; err != nil {
				if !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				// The channel row is gone for good (purged): nobody can ever
				// push these. Drop them and take the next candidate, in the
				// same commit.
				if err := tx.Exec("DELETE FROM nasub_channel_placement WHERE channel_id = ?", p.ChannelId).Error; err != nil {
					return err
				}
				logf("claim: channel %d is purged, dropped its orphan placements", p.ChannelId)
				continue
			}
			if err := tx.Exec(`
				UPDATE nasub_channel_placement SET
				  state = CASE WHEN state = 'created' THEN 'created' ELSE 'pushing' END,
				  attempt_started_at = CASE WHEN attempt_started_at = 0 THEN ? ELSE attempt_started_at END,
				  next_attempt_at = ?, updated_at = CURRENT_TIMESTAMP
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
				Name: ch.Name, Spec: ch.Spec, WantStatus: ch.WantStatus, Lease: leaseUntil}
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

// ClaimStatusBatch atomically claims up to limit pure status-dirty jobs
// belonging to the SAME (pool_id, want_status) so the worker can deliver them
// in a single POST /api/channel/status/batch call. Returns nil when fewer than
// 2 eligible jobs exist (callers fall back to ClaimJob).
func ClaimStatusBatch(ctx context.Context, orm *gorm.DB, skip []int64, limit int) ([]Job, error) {
	if limit < 2 {
		limit = 2
	}
	now := time.Now().Unix()
	leaseUntil := now + int64(jobLease.Seconds())
	var jobs []Job
	err := orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		rowLock := ""
		if tx.Dialector.Name() == "mysql" {
			rowLock = " FOR UPDATE SKIP LOCKED"
		}
		skipCond, args := "", []any{now}
		if len(skip) > 0 {
			skipCond = " AND q.pool_id NOT IN (?)"
			args = append(args, skip)
		}
		// Pick the hottest (pool_id, want_status) bucket with >=2 pure status jobs.
		var bucket struct {
			PoolId     int64
			WantStatus int
		}
		if err := tx.Raw(`
				SELECT q.pool_id, c.want_status FROM nasub_channel_placement q
				JOIN nasub_channel c ON c.id = q.channel_id
				WHERE q.next_attempt_at <= ? AND q.deleted_at = 0`+skipCond+`
				  AND q.state = 'created' AND q.newapi_channel_id > 0 AND q.key_stale_stopped = 0
				  AND q.status_dirty = 1 AND q.config_dirty = 0 AND q.keys_dirty = 0
				GROUP BY q.pool_id, c.want_status
				HAVING COUNT(*) >= 2
				ORDER BY MIN(q.next_attempt_at)
				LIMIT 1`, args...).Scan(&bucket).Error; err != nil || bucket.PoolId == 0 {
			return err
		}
		var picked []struct {
			ChannelId       int
			PoolId          int64
			Seq             int
			NewapiChannelId int
			Remark          string
			Attempts        int
			AttemptStarted  int64
			Name            string
			Spec            json.RawMessage
			WantStatus      int
		}
		if err := tx.Raw(`
				SELECT q.channel_id, q.pool_id, q.seq, q.newapi_channel_id, q.remark,
				       q.attempts, q.attempt_started_at AS attempt_started,
				       c.name, c.spec, c.want_status
				FROM nasub_channel_placement q
				JOIN nasub_channel c ON c.id = q.channel_id
				WHERE q.pool_id = ? AND c.want_status = ? AND q.next_attempt_at <= ? AND q.deleted_at = 0
				  AND q.state = 'created' AND q.newapi_channel_id > 0 AND q.key_stale_stopped = 0
				  AND q.status_dirty = 1 AND q.config_dirty = 0 AND q.keys_dirty = 0
				ORDER BY q.next_attempt_at, q.channel_id
				LIMIT ?`+rowLock, bucket.PoolId, bucket.WantStatus, now, limit).Scan(&picked).Error; err != nil {
			return err
		}
		if len(picked) < 2 {
			return nil
		}
		chIDs := make([]int, len(picked))
		jobs = make([]Job, len(picked))
		for i, r := range picked {
			chIDs[i] = r.ChannelId
			jobs[i] = Job{
				ChannelID: r.ChannelId, PoolID: r.PoolId, Seq: r.Seq, State: "created",
				NewAPIID: r.NewapiChannelId, Remark: r.Remark, Attempts: r.Attempts,
				StartedAt: r.AttemptStarted, StatusDirty: true,
				Name: r.Name, Spec: r.Spec, WantStatus: r.WantStatus, Lease: leaseUntil,
			}
		}
		return tx.Exec(`
				UPDATE nasub_channel_placement SET next_attempt_at = ?, updated_at = CURRENT_TIMESTAMP
				WHERE pool_id = ? AND channel_id IN ?`, leaseUntil, bucket.PoolId, chIDs).Error
	})
	return jobs, err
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

// PlacementClaimAlive reports whether the claim lease a create was recorded
// under is still the row's. MarkCreated's ErrNotFound covers both "the
// placement was adjudicated away" and "a second claim took over after the job
// lease expired" — the second flipped next_attempt_at to its own lease. The
// compensating delete of a freshly created site channel may only run for the
// first; for the second the site channel belongs to the new claim. false also
// answers when the row is gone entirely.
func PlacementClaimAlive(ctx context.Context, orm *gorm.DB, channelID int, poolID int64, lease int64) (bool, error) {
	var row struct {
		NextAttemptAt int64 `gorm:"column:next_attempt_at"`
	}
	err := orm.WithContext(ctx).Table("nasub_channel_placement").
		Select("next_attempt_at").
		Where("channel_id = ? AND pool_id = ? AND deleted_at = 0", channelID, poolID).
		Scan(&row).Error
	if err != nil {
		return false, err
	}
	return row.NextAttemptAt == lease, nil
}

// FailPush gives up on a create: new-api refused it, or it failed too often.
// msg is a fixed text or new-api's masked refusal. Only a retry starts it
// again. lease 是认领时锁下的 next_attempt_at：过期认领迟到落库不得覆盖别
// 个认领刚写下的新状态（与 ClearDirty/GiveUpDirty 同一条 CAS）。
func FailPush(ctx context.Context, orm *gorm.DB, channelID int, poolID int64, lease int64, msg string) error {
	db := orm.WithContext(ctx).Model(&models.ChannelPlacement{}).
		Where("channel_id = ? AND pool_id = ? AND state = 'pushing' AND next_attempt_at = ?", channelID, poolID, lease).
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
// stays dirty. counted is false for what is not the pool's fault, a rate
// limit. lease 是认领时锁下的 next_attempt_at：过期认领迟到落库不得把
// MarkDirty 拉回的行推到未来（与 ClearDirty/GiveUpDirty 同一条 CAS）。
func Backoff(ctx context.Context, orm *gorm.DB, channelID int, poolID int64, lease int64, after time.Duration, msg string, counted bool) error {
	return orm.WithContext(ctx).Exec(`
		UPDATE nasub_channel_placement SET
		  state = CASE WHEN state = 'pushing' THEN 'pending' ELSE state END,
		  next_attempt_at = ?, last_error = ?,
		  attempts = attempts + CASE WHEN ? THEN 1 ELSE 0 END, updated_at = CURRENT_TIMESTAMP
		WHERE channel_id = ? AND pool_id = ? AND state IN ('pushing', 'created') AND next_attempt_at = ?`,
		time.Now().Add(after).Unix(), msg, counted, channelID, poolID, lease).Error
}

// ClearDirty clears what a job carried out. ErrNotFound: the placement was
// marked dirty again meanwhile (another lease), so its flags stay for the next
// round.
func ClearDirty(ctx context.Context, orm *gorm.DB, j Job) error {
	db := orm.WithContext(ctx).Exec(`
		UPDATE nasub_channel_placement SET
		  status_dirty = (status_dirty AND NOT ?), config_dirty = (config_dirty AND NOT ?),
		  keys_dirty = (keys_dirty AND NOT ?), last_error = '', next_attempt_at = ?, updated_at = CURRENT_TIMESTAMP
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

// GiveUpDirty 停掉一条补推：连续 pushMaxAttempts 次没送达站点（或站点明确
// 拒绝）后，定时重试到此为止——脏标记原样保留（渠道在站点上的实际状态与
// want_status 仍不一致，这个事实不能被冲掉），last_error 留给页面与对账；
// next_attempt_at 停到 park 之后，不再按节奏空转。abandoned 同步置位：
// 停泊的投放不再是一次在途的投递，派生口径（批次在途/承载判据、快照降级）
// 据此排除——否则脏标志会永久钉死批次状态（模型层 Abandoned 注释）。运营
// 侧下一次 MarkDirty（重新编辑/启停该渠道）清零 abandoned 并把
// next_attempt_at 拉回当下，自然再试一轮。
// ErrNotFound：该投放已被新一轮标脏（lease 变了），本轮放弃作废，交给新
// 任务正常退避。
func GiveUpDirty(ctx context.Context, orm *gorm.DB, j Job, park time.Duration, msg string) error {
	db := orm.WithContext(ctx).Exec(`
		UPDATE nasub_channel_placement SET
		  next_attempt_at = ?, last_error = ?, attempts = attempts + 1, abandoned = TRUE, updated_at = CURRENT_TIMESTAMP
		WHERE channel_id = ? AND pool_id = ? AND next_attempt_at = ?`,
		time.Now().Add(park).Unix(), msg, j.ChannelID, j.PoolID, j.Lease)
	if db.Error != nil {
		return db.Error
	}
	if db.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// MarkDirty flags placements of a channel for the worker to bring in line:
// those in poolIDs, or all for none. Created ones are due at once. 任何重新
// 标脏都把 abandoned 清零——人工介入（重新编辑/启停/换钥）即撤销放弃，
// 投放回到正常补推节奏。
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
		  abandoned = FALSE,
		  next_attempt_at = CASE WHEN state = 'created' THEN ? ELSE next_attempt_at END, updated_at = CURRENT_TIMESTAMP
		WHERE channel_id = ?`+cond, args...).Error
}

// CommitWantStatus 意图先行（CAP 本地消息表顺序）：want_status 与需要补推
// 的 status_dirty 在**同一事务**里落库，推送在其后才尽力而为——进程在
// 提交后、推送前中断，worker 也会按 dirty 标志把每个站点补到位，意图不丢
// （旧顺序是先推远端再落意图，两步之间挂掉即丢）。送达的站点由 fast path
// 用 ClearDirtyPools 撤旗，worker 不重复投递；a create still under way needs
// no flag either: MarkCreated compares want_status with the status it was
// sent with and flags itself when they moved apart.
// intentDBBudget 意图落库段的墙钟预算。落库段是本地事务（行级写，正常
// 亚秒级），10s 已远超正常余量。
const intentDBBudget = 10 * time.Second

// intentDB 意图落库（本地消息表提交）专用 context：请求取消不再传导（意图
// 先行——客户端断开也要把 want/快照落稳），再补一道 DB 墙钟预算——请求
// 结束后 DB 僵死时 goroutine 至多再挂 intentDBBudget，不无限期占住连接池。
// 只包纯落库调用；远端推送扇出不走这里（各调用自带分级超时，整段耗时随
// 在投站点数线性，不设总预算）。
func intentDB(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), intentDBBudget)
}

// CommitWantStatus lands one channel's status intent; the rules are
// CommitWantStatuses'.
func CommitWantStatus(ctx context.Context, orm *gorm.DB, channelID, status int) error {
	return CommitWantStatuses(ctx, orm, []int{channelID}, status)
}

// intentChunk is how many channel ids one statement of a bulk intent commit
// carries: well inside every driver's parameter budget, however large the
// group being stopped is.
const intentChunk = 500

// CommitWantStatuses is the intent-first commit over any number of channels
// (one, or the whole of a group/template being stopped — DisableCascade):
// every channel's want_status and the placements' status_dirty land in one
// commit, all of the intent or none of it. The push worker brings the sites
// in line afterwards; a process dying between the two loses nothing.
func CommitWantStatuses(ctx context.Context, orm *gorm.DB, channelIDs []int, status int) error {
	if len(channelIDs) == 0 {
		return nil
	}
	ctx, cancel := intentDB(ctx)
	defer cancel()
	return orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 存在性由调用方负责：这里不能用 affected() 判行数——MySQL 同值
		// UPDATE 影响行数为 0，会把「重复启停」误判成 404/500（clientFoundRows
		// 未开）。
		for ids := range slices.Chunk(channelIDs, intentChunk) {
			if err := tx.Model(&models.Channel{}).Where("id IN ?", ids).Update("want_status", status).Error; err != nil {
				return err
			}
			// 只标 created 投放：它们才有站点上的渠道可送 status；在途的创建
			// （pending/pushing）由 MarkCreated 按 want_status 自查，failed 由
			// RetryPlacement 管理重启。置脏按状态比较而非无条件：want 刚改、或
			// 远端快照（cached_status）与目标不一致——含同值重提修复站点漂移
			// ——的才标；已收敛的重复启停保持安静，不产生站点写入。
			if err := tx.Exec(`
				UPDATE nasub_channel_placement SET status_dirty = 1,
				  next_attempt_at = ?, updated_at = CURRENT_TIMESTAMP
				WHERE channel_id IN ? AND state = 'created'
				  AND (status_dirty = 1 OR EXISTS (SELECT 1 FROM nasub_channel c
				    WHERE c.id = nasub_channel_placement.channel_id
				      AND COALESCE(c.cached_status, 0) <> ?))`,
				time.Now().Unix(), ids, status).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// CommitSupplyStatus 批次级启停的意图先行（CAP 本地消息表顺序）：主表
// status 与全部子表渠道的 want_status 在**同一事务**里落库；需要补推的已建
// 投放置 status_dirty，推送在其后由 worker 收敛——进程在提交后任意时刻
// 中断，重启后 worker 照 dirty 标志补推，批次意图不丢。置脏按状态比较而非
// 影响行数（MySQL 同值 UPDATE 影响行数为 0，n==0 短路会让「重复提交同值」
// 变成彻底的 no-op，站点漂移修不回来）：want 刚改、或远端快照与目标不一致
// ——含同值重提修复漂移——的才置脏；已收敛的渠道保持安静。返回需要补推
// 的渠道数。置脏语句用子查询而非 UPDATE…JOIN：SQLite/MySQL 通用（测试跑
// sqlite，生产是 MySQL）。这是人工意图的入口；同步链路的自动回写走
// SyncSupplyStatuses（只改主表行，不级联），两者互不越界。
func CommitSupplyStatus(ctx context.Context, orm *gorm.DB, supplyID, status int) (int, error) {
	ctx, cancel := intentDB(ctx)
	defer cancel()
	n := 0
	err := orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 存在性由 SetSupplyStatus 先行 Count 校验：同值 UPDATE 在 MySQL 影响行
		// 数为 0，不能用 affected() 判行数（会把重复启停误判成不存在）。
		if err := tx.Model(&models.Supply{}).Where("id = ?", supplyID).Update("status", status).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.Channel{}).
			Where("supply_id = ? AND deleted_at = 0", supplyID).Update("want_status", status).Error; err != nil {
			return err
		}
		flagged := tx.Exec(`
			UPDATE nasub_channel_placement
			SET status_dirty = 1, next_attempt_at = ?, updated_at = CURRENT_TIMESTAMP
			WHERE state = 'created' AND deleted_at = 0
			  AND channel_id IN (SELECT c.id FROM nasub_channel c
			    WHERE c.supply_id = ? AND c.deleted_at = 0)
			  AND (status_dirty = 1 OR EXISTS (SELECT 1 FROM nasub_channel c2
			    WHERE c2.id = nasub_channel_placement.channel_id
			      AND COALESCE(c2.cached_status, 0) <> ?))`,
			time.Now().Unix(), supplyID, status)
		if flagged.Error != nil {
			return flagged.Error
		}
		// 计数在置脏之后：= worker 将要补推的渠道数（与响应的 channels 同口径）。
		var cnt int64
		if err := tx.Raw(`
			SELECT COUNT(DISTINCT channel_id) FROM nasub_channel_placement
			WHERE state = 'created' AND deleted_at = 0 AND status_dirty = 1
			  AND channel_id IN (SELECT c.id FROM nasub_channel c
			    WHERE c.supply_id = ? AND c.deleted_at = 0)`, supplyID).Scan(&cnt).Error; err != nil {
			return err
		}
		n = int(cnt)
		return nil
	})
	return n, err
}

// ClearDirtyPools is MarkDirty's dual: the fast path delivered to these pools
// （现场改掉的池不能再让 worker 重复下发——站点审计曾显示每次启停两条重复
// 更新），so their flags go back off. 撤旗失败最多多一次幂等的补推，不影响
// 收敛；next_attempt_at 不动——它可能是 worker 正持有的 lease，改了会让
// ClearDirty 的 lease 校验失配。
func ClearDirtyPools(ctx context.Context, orm *gorm.DB, channelID int, poolIDs []int64, status, config, keys bool) error {
	if len(poolIDs) == 0 {
		return nil
	}
	// last_error 的 CASE 重复写撤旗后的表达式而非引用新值：SQLite 的
	// UPDATE 右值全部取旧行，MySQL 取已更新值——重复表达式让两者一致
	// （测试跑 sqlite，生产是 MySQL）。external_note 只随**本次撤的是状态
	// 旗**而清空（我方状态送达即覆盖了带外改动，那份「为什么不一致」的
	// 说明已过时）；config/keys 撤旗不动归因。
	return orm.WithContext(ctx).Exec(`
		UPDATE nasub_channel_placement SET
		  status_dirty = (status_dirty AND NOT ?), config_dirty = (config_dirty AND NOT ?), keys_dirty = (keys_dirty AND NOT ?),
		  last_error = CASE WHEN (status_dirty AND NOT ?) = 0 AND (config_dirty AND NOT ?) = 0 AND (keys_dirty AND NOT ?) = 0 THEN '' ELSE last_error END,
		  external_note = CASE WHEN ? AND (status_dirty AND NOT ?) = 0 THEN '' ELSE external_note END,
		  updated_at = CURRENT_TIMESTAMP
		WHERE channel_id = ? AND pool_id IN ?`,
		status, config, keys, status, config, keys, status, status, channelID, poolIDs).Error
}

// MarkKeyRotation records what a key-carrying edit left behind. 方案 B keeps
// no key, so nothing can deliver it to a site later (the push worker's
// catch-up patch carries no key field): stale are the pools that did not take
// the new key and keep running the previous one, marked with when they were
// left behind — the first such time stays, a second rotation the site missed
// too makes its key no newer; fresh are the pools that took it, whose mark
// goes off. A placement that is already gone is simply not hit.
//
// A fresh pool whose placement the recovery round had stopped (方案决策点
// D3C: the site must not serve the old key) also has its stop cleared, and
// the placement re-enters reconciliation: status_dirty + a wake-up so the
// worker pushes want_status (usually re-enable) with the new key in place.
func MarkKeyRotation(ctx context.Context, orm *gorm.DB, channelID int, fresh, stale []int64, at int64) error {
	return orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if len(fresh) > 0 {
			// 停过的才要恢复收敛：先记下哪些 fresh 池真的带着停标记。
			var stopped []int64
			if err := tx.Raw(`SELECT pool_id FROM nasub_channel_placement
				WHERE channel_id = ? AND pool_id IN ? AND key_stale_at <> 0 AND key_stale_stopped <> 0`,
				channelID, fresh).Scan(&stopped).Error; err != nil {
				return err
			}
			if err := tx.Exec(`UPDATE nasub_channel_placement SET key_stale_at = 0, key_stale_stopped = 0
				WHERE channel_id = ? AND pool_id IN ? AND key_stale_at <> 0`, channelID, fresh).Error; err != nil {
				return err
			}
			if len(stopped) > 0 {
				// 重新提交密钥后恢复：按 want_status 重新收敛启停。置脏不限
				// 状态快照——停投把站点压在禁用上，无论 want 是几都要补推
				// 一轮（want=1 解禁，want=2 幂等落同值）。
				if err := tx.Exec(`UPDATE nasub_channel_placement SET status_dirty = 1,
					next_attempt_at = ?, updated_at = CURRENT_TIMESTAMP
					WHERE channel_id = ? AND pool_id IN ?`, time.Now().Unix(), channelID, stopped).Error; err != nil {
					return err
				}
			}
		}
		if len(stale) > 0 {
			return tx.Exec(`UPDATE nasub_channel_placement SET
				key_stale_at = CASE WHEN key_stale_at = 0 THEN ? ELSE key_stale_at END
				WHERE channel_id = ? AND pool_id IN ?`, at, channelID, stale).Error
		}
		return nil
	})
}

// StaleKeyStop is one placement the recovery round must stop: the site took
// its channel back but is still running the key the last rotation left there
// (方案决策点 D3C).
type StaleKeyStop struct {
	ChannelID int
	PoolID    int64
	NewAPIID  int
	Name      string
	Since     int64 // the key_stale_at: when the site was left behind
}

// StaleKeyStops answers the pool's created placements that carry the stale
// key and are not stopped yet: the site is up (the caller checks Reason),
// so serving with the old key starts the moment it opens. Only channels
// whose want is enabled are returned — a disabled channel does not serve,
// and its own dirty status push will disable it in the usual way.
func StaleKeyStops(ctx context.Context, orm *gorm.DB, poolID int64) ([]StaleKeyStop, error) {
	var rows []StaleKeyStop
	err := orm.WithContext(ctx).Raw(`SELECT p.channel_id AS channel_id, p.pool_id AS pool_id,
			p.newapi_channel_id AS new_api_id, c.name AS name, p.key_stale_at AS since
		FROM nasub_channel_placement p
		JOIN nasub_channel c ON c.id = p.channel_id
		WHERE p.pool_id = ? AND p.deleted_at = 0 AND p.state = 'created'
		  AND p.key_stale_at > 0 AND p.key_stale_stopped = 0
		  AND c.deleted_at = 0 AND c.want_status = 1 AND p.newapi_channel_id > 0`, poolID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// MarkKeyStaleStopped records that the recovery round stopped this placement
// (worker pushes disable to the site first, then marks). Idempotent: the
// first stop time stays, a re-stop never refreshes it.
func MarkKeyStaleStopped(ctx context.Context, orm *gorm.DB, channelID int, poolID int64, at int64) error {
	return orm.WithContext(ctx).Exec(`UPDATE nasub_channel_placement SET
		key_stale_stopped = CASE WHEN key_stale_stopped = 0 THEN ? ELSE key_stale_stopped END,
		updated_at = CURRENT_TIMESTAMP
		WHERE channel_id = ? AND pool_id = ? AND key_stale_at > 0`, at, channelID, poolID).Error
}

// NoteExternalChange records the newest out-of-band change attribution on a
// channel's placement of one pool — the 失联渠道页「来源」列 reads it. Only
// the latest note is kept: the page cares about what diverged the channel
// most recently. Best-effort: a failed write costs the attribution, not the
// convergence.
func NoteExternalChange(ctx context.Context, orm *gorm.DB, channelID int, poolID int64, actor, action string, at int64) {
	if orm == nil || channelID <= 0 || actor == "" {
		return
	}
	note, err := json.Marshal(map[string]any{"actor": actor, "action": action, "at": at})
	if err != nil {
		return
	}
	_ = orm.WithContext(ctx).Model(&models.ChannelPlacement{}).
		Where("channel_id = ? AND pool_id = ? AND deleted_at = 0", channelID, poolID).
		Update("external_note", string(note)).Error
}

// ReassertWantStatus 把渠道已建投放重新置脏并立即唤醒——失联渠道页「以本
// 系统为准」的动作：want 不动，worker 把站点拉回意图。
func ReassertWantStatus(ctx context.Context, orm *gorm.DB, channelID int) error {
	ctx, cancel := intentDB(ctx)
	defer cancel()
	return orm.WithContext(ctx).Exec(`
		UPDATE nasub_channel_placement SET status_dirty = 1,
		  next_attempt_at = ?, updated_at = CURRENT_TIMESTAMP
		WHERE channel_id = ? AND state = 'created'`, time.Now().Unix(), channelID).Error
}

// AdoptRemoteStatus 采纳站点现状（失联渠道页「以站点为准」）：want 改为
// 快照实值，状态旗与外部归因一并撤下——站点现状成为新意图，worker 不会
// 再把它改回去。同一事务落库。
func AdoptRemoteStatus(ctx context.Context, orm *gorm.DB, channelID, target int) error {
	ctx, cancel := intentDB(ctx)
	defer cancel()
	return orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.Channel{}).Where("id = ?", channelID).Update("want_status", target).Error; err != nil {
			return err
		}
		return tx.Exec(`
			UPDATE nasub_channel_placement SET status_dirty = 0, external_note = '',
			  updated_at = CURRENT_TIMESTAMP
			WHERE channel_id = ? AND state = 'created'`, channelID).Error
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

// ErrPoolNoNew: the placement's pool is disabled（accept_new = false）——重试
// 排进它会变成 ClaimJob 永不认领的 pending（静默死端），调用方按 409 带中文
// 原因回掉。
var ErrPoolNoNew = errors.New("pool stopped taking new channels")

// RetryPlacement starts a failed create again. ErrNotFound: it has not failed.
// ErrPoolNoNew: the pool is disabled——ClaimJob 只认领 `accept_new = 1` 站点的
// 新建投放，先把死端挡在门外（down 站点不拦：pending 只是排队等恢复）。
func RetryPlacement(ctx context.Context, orm *gorm.DB, channelID int, poolID int64) error {
	var takesNew int64
	if err := orm.WithContext(ctx).Model(&models.Pool{}).Where("id = ? AND accept_new = ?", poolID, true).Count(&takesNew).Error; err != nil {
		return err
	}
	if takesNew == 0 {
		return ErrPoolNoNew
	}
	return affected(orm.WithContext(ctx).Model(&models.ChannelPlacement{}).
		Where("channel_id = ? AND pool_id = ? AND state = 'failed'", channelID, poolID).
		Updates(map[string]any{"state": "pending", "attempts": 0, "last_error": "", "next_attempt_at": time.Now().Unix()}))
}

// cacheStateBatch bounds how many placements one CASE UPDATE touches at a time,
// eliminating multi-second single-row-loop transactions on large pools while
// staying well inside driver placeholder limits.
const cacheStateBatch = 500

// publicationPayload digs other_info.supplier_publication out of a cached
// remote row and rewraps it as {"supplier_publication":…} — the only part
// that has to outlive the row itself (cached_publication column). nil = the
// row says nothing about publication: a live row's stale value is cleared
// with it, a gone row keeps whatever it had.
func publicationPayload(raw []byte) []byte {
	if len(raw) == 0 {
		return nil
	}
	var row struct {
		OtherInfo string `json:"other_info"`
	}
	if json.Unmarshal(raw, &row) != nil || row.OtherInfo == "" {
		return nil
	}
	var info struct {
		Publication json.RawMessage `json:"supplier_publication"`
	}
	if json.Unmarshal([]byte(row.OtherInfo), &info) != nil ||
		len(info.Publication) == 0 || string(info.Publication) == "null" {
		return nil
	}
	out, err := json.Marshal(map[string]json.RawMessage{"supplier_publication": info.Publication})
	if err != nil {
		return nil
	}
	return out
}

// CacheRowHash is the cache-diff fingerprint of one upstream channel row's
// JSON encoding. nil (the row is gone upstream) hashes to 0 — that is the
// stored "gone" marker in nasub_channel_placement.state_hash — and a hash
// that lands on 0 is remapped to 1, so 0 stays unambiguous.
func CacheRowHash(raw []byte) uint64 {
	if raw == nil {
		return 0
	}
	h := fnv.New64a()
	_, _ = h.Write(raw)
	if s := h.Sum64(); s != 0 {
		return s
	}
	return 1
}

// CacheStates stores what was read of a pool's new-api channels: by new-api
// id, the channel row as JSON, or nil for one new-api no longer has. Written
// in 500-row batched CASE statements (matching WriteSnapshots), keeping InnoDB
// row locks short and avoiding 24k-statement transactions on large pools.
// Alongside state_json it keeps cached_publication — the supplier_publication
// of other_info, extracted so the last listing state survives the clearing of
// a gone row (the lost page's synthesized rows read it back through merged).
//
// The diff lives in the database, not in worker memory: each batch opens a
// transaction, reads the rows' current state_hash (FOR UPDATE on MySQL, so a
// concurrent cache writer for the same rows serializes here), and skips every
// row whose stored hash equals the incoming one. A worker restart therefore
// does not rewrite the pool, and two writers cannot both write the same
// content. It answers how many rows it actually wrote, so callers can tell
// "fresh" (something changed) from "idempotent no-op" (all hashes matched).
func CacheStates(ctx context.Context, orm *gorm.DB, poolID int64, rows map[int]*newapi.Channel) (int, error) {
	return CacheStatesFenced(ctx, orm, poolID, rows, nil)
}

// CacheStatesFenced is CacheStates under the writer's fencing lease: every
// batch's transaction renews the lease first, on itself — the renewal commits
// or rolls back with the rows it gates, and a successor's claim, which has to
// update the same lease row, waits until they have. Renewed once before the
// first of a long run of batches (or outside them at all), a batch that
// stalls past the lease TTL commits anyway behind the successor's back: stale
// content over fresh — and nothing repairs it, because the successor's own
// hash cache says the row is in step. A batch the gate refuses answers
// ErrLeaseLost, together with what the batches before it wrote.
func CacheStatesFenced(ctx context.Context, orm *gorm.DB, poolID int64, rows map[int]*newapi.Channel, fence *syncinfra.LeaseGuard) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	items := make([]cacheItem, 0, len(rows))
	for id, c := range rows {
		var raw []byte
		if c != nil {
			var err error
			if raw, err = json.Marshal(c); err != nil {
				return 0, err
			}
		}
		items = append(items, cacheItem{id: id, raw: raw, pub: publicationPayload(raw), h: CacheRowHash(raw)})
	}
	now := time.Now().Unix()
	written := 0
	for len(items) > 0 {
		batch := items
		if len(batch) > cacheStateBatch {
			batch = batch[:cacheStateBatch]
		}
		items = items[len(batch):]
		n, err := writeCacheBatch(ctx, orm, poolID, now, batch, fence)
		if err != nil {
			return written, err
		}
		written += n
	}
	return written, nil
}

// cacheItem is one row CacheStates would write: the new-api id, its JSON
// (nil = gone), the extracted publication payload, and the row's fingerprint.
type cacheItem struct {
	id  int
	raw []byte
	pub []byte
	h   uint64
}

// writeCacheBatch is one CASE-updated batch of CacheStates, diffed against
// the stored state hashes inside its own transaction; fenced when a guard is
// given (see CacheStatesFenced).
func writeCacheBatch(ctx context.Context, orm *gorm.DB, poolID int64, now int64, batch []cacheItem, fence *syncinfra.LeaseGuard) (int, error) {
	ids := make([]int, len(batch))
	for i, it := range batch {
		ids[i] = it.id
	}
	var written int
	err := orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 门禁续约是这个事务的第一条语句：与它放的行一起落、一起作废。
		if fence != nil && !fence.FenceOn(ctx, tx) {
			return syncinfra.ErrLeaseLost
		}
		var cur []struct {
			NewapiChannelID *int
			StateHash       *int64
		}
		sel := tx.Table("nasub_channel_placement").
			Select("newapi_channel_id, state_hash").
			Where("pool_id = ?", poolID).
			Where("newapi_channel_id IN ?", ids)
		// FOR UPDATE keeps two concurrent cache writers for the same rows
		// serialized through hash-read and write (MySQL; sqlite tests skip it,
		// matching the dialect switch used elsewhere in the module).
		if tx.Dialector.Name() == "mysql" {
			sel = sel.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := sel.Scan(&cur).Error; err != nil {
			return err
		}
		stored := make(map[int]*int64, len(cur))
		for _, r := range cur {
			if r.NewapiChannelID != nil {
				stored[*r.NewapiChannelID] = r.StateHash
			}
		}
		changed := make([]cacheItem, 0, len(batch))
		for _, it := range batch {
			if s, ok := stored[it.id]; !ok {
				continue // the placement is gone: an UPDATE would match no row
			} else if s != nil && *s == int64(it.h) {
				continue // identical content already stored: idempotent no-op
			}
			changed = append(changed, it)
		}
		if len(changed) == 0 {
			return nil
		}
		written = len(changed)

		var sb strings.Builder
		args := make([]any, 0, 7*len(changed)+2)
		sb.WriteString("UPDATE nasub_channel_placement SET state_json = CASE newapi_channel_id")
		for _, it := range changed {
			if it.raw == nil {
				sb.WriteString(" WHEN ? THEN NULL")
				args = append(args, it.id)
			} else {
				sb.WriteString(" WHEN ? THEN ?")
				args = append(args, it.id, it.raw)
			}
		}
		sb.WriteString(" ELSE state_json END, state_at = ?")
		args = append(args, now)
		// 指纹随内容一并更新：NULL = 从未缓存，0 = 已消失，其余 = 行哈希
		//（uint64 按位重解释为 int64 绑定，sqlite 才收；比较语义不变）。
		sb.WriteString(", state_hash = CASE newapi_channel_id")
		for _, it := range changed {
			sb.WriteString(" WHEN ? THEN ?")
			args = append(args, it.id, int64(it.h))
		}
		sb.WriteString(" ELSE state_hash END")
		// cached_publication 随缓存更新：消失行不给 CASE 臂，落 ELSE 保留——
		// 最后一次上架状态要比被站点删掉的行活得久。整批都消失时整个子句
		// 不写（MySQL 的 CASE 不接受零个 WHEN）。
		var pubCase strings.Builder
		for _, it := range changed {
			if it.raw == nil {
				continue
			}
			pubCase.WriteString(" WHEN ? THEN ?")
			args = append(args, it.id, string(it.pub)) // payload 为空 = 清掉残留
		}
		if pubCase.Len() > 0 {
			sb.WriteString(", cached_publication = CASE newapi_channel_id")
			sb.WriteString(pubCase.String())
			sb.WriteString(" ELSE cached_publication END")
		}
		sb.WriteString(" WHERE pool_id = ? AND newapi_channel_id IN (")
		args = append(args, poolID)
		for i, it := range changed {
			if i > 0 {
				sb.WriteString(",")
			}
			sb.WriteString("?")
			args = append(args, it.id)
		}
		sb.WriteString(")")
		return tx.Exec(sb.String(), args...).Error
	})
	return written, err
}

// PoolIndexEntry is the light shape the refresh pass matches a pool's list
// pages and log tail against: a created placement's two ids and the
// channel's name (bill-watch rows carry it for the audit page), none of the
// fat cached columns.
type PoolIndexEntry struct {
	ChannelID int
	NewAPIID  int
	Name      string
}

// PoolIndex answers a pool's created placements as index entries. The
// event-driven refresh starts here: it is the only whole-pool read left, an
// index-only scan under (pool_id, newapi_channel_id) — channel_id rides
// along in the primary key — instead of the mappings load (Spec and
// StateJson included) it replaced. Raw, like ClaimJob's scan: the builder
// form mangles the argument count against the soft-delete clause.
func PoolIndex(ctx context.Context, orm *gorm.DB, poolID int64) ([]PoolIndexEntry, error) {
	var rows []struct {
		ChannelID       int
		NewapiChannelID *int
		Name            string
	}
	if err := orm.WithContext(ctx).Raw(`SELECT p.channel_id, p.newapi_channel_id, c.name FROM nasub_channel_placement p
		JOIN nasub_channel c ON c.id = p.channel_id
		WHERE p.pool_id = ? AND p.state = 'created' AND p.newapi_channel_id IS NOT NULL AND p.newapi_channel_id > 0 AND p.deleted_at = 0`,
		poolID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]PoolIndexEntry, 0, len(rows))
	for _, r := range rows {
		if r.NewapiChannelID != nil {
			out = append(out, PoolIndexEntry{ChannelID: r.ChannelID, NewAPIID: *r.NewapiChannelID, Name: r.Name})
		}
	}
	return out, nil
}

// PlacementIndexIDs answers which of the given new-api ids are ours on
// poolID: newapi id → local channel id, created placements only. The bulk
// refresh's per-page reverse index — one bounded IN query per page, so a
// million-row pool never loads whole (PoolIndex's whole-pool shape is the
// rotation's, this one is the walker's).
func PlacementIndexIDs(ctx context.Context, orm *gorm.DB, poolID int64, newapiIDs []int) (map[int]int, error) {
	out := make(map[int]int, len(newapiIDs))
	if len(newapiIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		ChannelID       int
		NewapiChannelID int
	}
	if err := orm.WithContext(ctx).Raw(`SELECT channel_id, newapi_channel_id FROM nasub_channel_placement
		WHERE pool_id = ? AND state = 'created' AND deleted_at = 0 AND newapi_channel_id IN ?`,
		poolID, newapiIDs).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.NewapiChannelID] = r.ChannelID
	}
	return out, nil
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
	SupplyID      int // 上传主表行（渠道必挂批次；0 = 批次行读不到）
	WantStatus    int
	// CachedUsedQuota 是最后一次 Refresh 从站点同步的已使用额度：
	// 站点读不到时列表用它兜底。
	CachedUsedQuota *float64
	// ModelsUpload/ModelsSynced 是两个模型口径列的读影（models.Channel）：
	// 上号冻结的交集与最近同步的现值。存量行可能为空，读侧各自兜底。
	ModelsUpload string
	ModelsSynced string
	Spec         json.RawMessage
	Placements   []Placement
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
	// CachedPublication 是 last cached_publication 的读影（models.ChannelPlacement）：
	// 站点行被删后失联页明细仍能显示最后一次上架状态。
	CachedPublication string `json:"cached_publication"`
	// KeyStaleAt 是换钥未送达的读影（models.ChannelPlacement.KeyStaleAt）：
	// 带新密钥的修改没送到这个站点，它仍在跑上一把密钥。
	KeyStaleAt int64 `json:"key_stale_at"`
	// KeyStaleStopped 是「旧钥投放已停」的读影（方案决策点 D3C）：站点恢复
	// 后恢复轮把该投放停了，重新提交密钥才恢复。
	KeyStaleStopped int64 `json:"key_stale_stopped"`
}

// Filter selects mappings; zero fields mean "any".
type Filter struct {
	AdminID int64
	UserID  int64
	// UserIDs is the multi-owner form of UserID: the supplier-family reads
	// (a master agent's settlement view covering its sub-suppliers) select
	// several owners in one filter. Both set → UserID wins is undefined;
	// callers set exactly one.
	UserIDs     []int64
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
	// IDs selects exactly these channels; the worker's refresh pass loads
	// only the channels its round touched through it (the full-table read it
	// replaced was the read amplifier of a large pool). Empty means "any".
	IDs        []int
	Name       string // 关键字模糊匹配：渠道名（标识-日期-时间-随机码）或其批次名称（主表 label）
	PoolID     int64  // 投放所在站点
	TemplateID int64  // 上号所用模板
	SupplyID   int    // 上传主表行（批次明细：只取该提交的子表渠道；0 = 不限）
	Type       int    // 渠道类型：经模板过滤（一个模板一个类型；工作台按类型筛）
	Status     int    // 1 启用 / 2 禁用，按实际展示状态（快照优先，意向兜底）
	Limit      int    // paging of the channel rows; 0 = all
	Offset     int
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
	if len(f.UserIDs) > 0 {
		db = db.Where("owner_user_id IN ?", f.UserIDs)
	}
	if f.OwnerLike != "" {
		// 归属 as the pages show it: the supplier, else the admin who
		// self-onboarded -- either name matching counts.
		db = db.Where("EXISTS (SELECT 1 FROM sys_user u WHERE (u.user_id = nasub_channel.owner_user_id OR u.user_id = nasub_channel.admin_id) AND u.username LIKE ? ESCAPE '\\')",
			"%"+EscapeLike(f.OwnerLike)+"%")
	}
	if f.ChannelID > 0 {
		db = db.Where("id = ?", f.ChannelID)
	}
	if len(f.IDs) > 0 {
		db = db.Where("id IN ?", f.IDs)
	}
	if f.ChannelID < 0 {
		// 负数显式匹配不存在：调用方要求一个 id 却给了非法值时，宁可不命中
		// 也绝不退化成"列表第一条"——那会把别人的渠道当成它的操作对象。
		db = db.Where("id = -1")
	}
	if f.Name != "" {
		// 按主表（批次）的名字查数据：渠道挂 supply_id，关键字命中批次的
		// 名称即命中其全部子表渠道——主表是查询口径（渠道名是「标识-日期-
		// 时间-随机码」，改名只改主表）。渠道名本身也顺带匹配：按时间/随机
		// 段搜单条渠道仍走得通。关键字走 EscapeLike（% _ 是字面，不是通配）。
		like := "%" + EscapeLike(f.Name) + "%"
		db = db.Where("(name LIKE ? ESCAPE '\\' OR EXISTS (SELECT 1 FROM nasub_supply s WHERE s.id = nasub_channel.supply_id AND s.deleted_at = 0 AND s.label LIKE ? ESCAPE '\\'))",
			like, like)
	}
	if f.PoolID > 0 {
		db = db.Where("EXISTS (SELECT 1 FROM nasub_channel_placement p WHERE p.channel_id = nasub_channel.id AND p.pool_id = ? AND p.deleted_at = 0)", f.PoolID)
	}
	if f.TemplateID > 0 {
		db = db.Where("template_id = ?", f.TemplateID)
	}
	if f.SupplyID > 0 {
		db = db.Where("supply_id = ?", f.SupplyID)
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

// PlacedPoolIDs answers the pools the caller's channels sit on, under the
// same scope a Mappings read of that filter would list (方案决策点 D2): the
// site filter of a supplier's channel list and the sites their board shows.
// A placement counts until it is deleted — a parked (abandoned) one too, the
// channel still sits on that site — and a deleted channel is out like in the
// list, unless the filter asks for deleted rows (IncludeDeleted).
func PlacedPoolIDs(ctx context.Context, orm *gorm.DB, f Filter) (map[int64]struct{}, error) {
	// The scope rides in a subquery, not a join: its predicates name bare
	// columns (deleted_at, id, ...) that a joined placement table shares.
	channels := orm.WithContext(ctx).Model(&models.Channel{}).Select("id")
	if f.IncludeDeleted {
		channels = channels.Unscoped()
	} else {
		channels = channels.Where("nasub_channel.deleted_at = 0")
	}
	channels = f.scope(channels)
	var ids []int64
	err := orm.WithContext(ctx).Table("nasub_channel_placement p").
		Where("p.deleted_at = 0").
		Where("p.channel_id IN (?)", channels).
		Distinct("p.pool_id").Pluck("p.pool_id", &ids).Error
	if err != nil {
		return nil, err
	}
	out := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		out[id] = struct{}{}
	}
	return out, nil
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
			SupplyID: intVal(c.SupplyId), WantStatus: c.WantStatus, CachedUsedQuota: c.CachedUsedQuota,
			ModelsUpload: c.ModelsUpload, ModelsSynced: c.ModelsSynced, Spec: c.Spec}
		byID[c.Id] = &out[i]
	}
	var ps []models.ChannelPlacement
	pq := orm.WithContext(ctx).Where("channel_id IN ?", ids).Order("seq, pool_id")
	if f.Lean {
		pq = pq.Select("channel_id, pool_id, seq, newapi_channel_id, state, remark, attempts, last_error, status_dirty, config_dirty, keys_dirty, key_stale_at, key_stale_stopped, state_at, deleted_at, created_at, updated_at, create_by, update_by")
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
			Cached: p.StateJson, CachedAt: p.StateAt, CachedPublication: p.CachedPublication,
			KeyStaleAt: p.KeyStaleAt, KeyStaleStopped: p.KeyStaleStopped})
	}
	fillNames(ctx, orm, out)
	return out, nil
}

// StaleDisabledIDs answers the pool's created placements whose absence from
// the enabled pages is already confirmed — a snapshot saying disabled (2
// manual / 3 auto) or a cache cleared by a point read that found the channel
// deleted — in both cases confirmed longer than horizon seconds ago. New-api
// ids only. The refresh loop's backlog skips these: their state was
// confirmed by a successful read (a FAILED read leaves both the snapshot and
// the cache row untouched, so they stay in the backlog and are retried), and
// re-reading them every pass would spend the budget on rows that cannot
// move. A channel re-enabled later re-enters the rotation set on its own —
// either its pool writes status 1 back through us (the snapshot flips and
// the filter stops matching) or it simply reappears on the enabled pages.
func StaleDisabledIDs(ctx context.Context, orm *gorm.DB, poolID int64, horizon int64) (map[int]bool, error) {
	var rows []struct {
		NewapiChannelID *int
	}
	if err := orm.WithContext(ctx).Raw(`SELECT p.newapi_channel_id FROM nasub_channel_placement p
		JOIN nasub_channel c ON c.id = p.channel_id
		WHERE p.pool_id = ? AND p.state = 'created' AND p.deleted_at = 0
		  AND p.newapi_channel_id IS NOT NULL AND p.newapi_channel_id > 0
		  AND (
		    (COALESCE(NULLIF(c.cached_status, 0), 0) IN (2, 3)
		      AND c.cached_updated_at IS NOT NULL AND c.cached_updated_at < ?)
		    OR
		    ((p.state_json IS NULL OR p.state_json = 'null') AND p.state_at > 0 AND p.state_at < ?)
		  )`,
		poolID, horizon, horizon).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int]bool, len(rows))
	for _, r := range rows {
		if r.NewapiChannelID != nil {
			out[*r.NewapiChannelID] = true
		}
	}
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

// intPtr nils zero ids: supply_id 0 means the old no-master path, and the
// column must stay NULL there, not 0.
func intPtr(id int) *int {
	if id == 0 {
		return nil
	}
	return &id
}

// intVal is intPtr's dual: reads a nullable column back as a plain int.
func intVal(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// fillNames looks up the user names of the owners and admins in one query,
// best effort: a deleted account shows an empty name, not an error.
func fillNames(ctx context.Context, orm *gorm.DB, ms []Mapping) {
	ids := make([]int64, 0, 2*len(ms))
	for _, m := range ms {
		ids = append(ids, m.OwnerUserID, m.AdminID)
	}
	names := accounts.Names(ctx, orm, ids)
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
// without key and remark. It goes to PoolID, if that pool takes new channels.
// NewAPIID > 0 marks the synchronous push (方案 B: every submission pushes in
// the request, the key existing only in flight): the channel was already
// created on the pool and the placement is recorded created with that id;
// Remark is its idempotency marker there.
type NewChannel struct {
	OwnerUserID int64 // the supplier, or the admin who self-onboarded (then == AdminID)
	AdminID     int64
	TemplateID  int64
	SupplyID    int // 上传主表行（createChannels 写入；渠道必挂批次，0 只在读不到批次行时出现）
	Label       string
	Name        string
	Spec        json.RawMessage
	// ModelsUpload 是这条渠道上号时冻结的模型清单（本命模板的交集）：落行
	// 时写入 models_upload 一次，编辑与同步都不再碰它。
	ModelsUpload string
	PoolID       int64
	NewAPIID     int    // > 0: already pushed; the key was never stored
	Remark       string // the marker the push looks the channel up by on the pool
}

// ProxyField is what a template's egress proxy is sealed to — a fixed label,
// not per id: the sealed bytes are snapshotted into the channel's spec as
// they are, and every proxy under it is operator-set, so id binding buys
// nothing (the label still keeps it from standing in for a key or a pool
// secret).
const ProxyField = "template:proxy"

// UpdateChannelEdit persists a 修改: the spec always (it carries the extra
// config the dialog may have changed). The key is never stored (方案 B) — a
// new key rides the edit's push to the live placements; the local record has
// no credential at all.
func UpdateChannelEdit(ctx context.Context, orm *gorm.DB, channelID int, spec json.RawMessage, by int) error {
	upd := map[string]any{"spec": spec, "update_by": by}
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

// ErrNoBatch says a submission tried to record channels under no 上传主表
// row: every channel hangs under a batch (nasub_supply) — a channel without
// one has no billing or settlement to belong to.
var ErrNoBatch = errors.New("nasub: channel without a batch")

// createChannels records a submission's 上传主表 row and the channels hanging
// under it (子表, SupplyId) in one transaction — a half-recorded submission
// would read as a batch with missing channels. supply is never nil and is
// created here (Id == 0 on the way in). The ids come from the table's
// own allocation (which starts at 10000 — see the tables migration). The key
// is NOT stored (方案 B): it rides the submission only — the synchronous push
// (createMatched) carries it to the pool, and only the hits that were pushed
// get here, recorded created with the new-api id they already have there. A
// hit whose push failed is not recorded at all; its remedy is 补齐
// (RetryOfSupply): the supplier re-submits the key for the failed hits. The
// channel key edit (SetKey) cannot stand in for it — it pushes the live
// placements only, and with no key stored it has nothing to create a missing
// one with. A queued channel (NewAPIID 0) is the legacy shape: it still
// checks the pool takes new channels and lands pending for the push worker,
// which has no key and can only fail it.
func createChannels(ctx context.Context, orm *gorm.DB, chs []NewChannel, supply *models.Supply) ([]int, error) {
	if supply == nil {
		return nil, ErrNoBatch
	}
	ids := make([]int, len(chs))
	ctx, cancel := intentDB(ctx)
	defer cancel()
	err := orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		supply.CreateBy = int(supply.OwnerUserId)
		if err := tx.Create(supply).Error; err != nil {
			return err
		}
		for i := range chs {
			chs[i].SupplyID = supply.Id
		}
		return insertChannelBatch(tx, chs, 1, ids)
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// attachChannels records channels under an EXISTING batch — the 补齐失败命中
// path: the failed hits of a submission are re-submitted with fresh keys and
// attached to the batch they belong to, instead of duplicating it as a new
// row. New channels take the batch's status as their want (a disabled batch
// stays disabled end to end), so batch and channels never diverge at birth.
// The batch row itself is untouched (KeyCount stays the original submission's
// — it counts keys of one submission, not channels).
func attachChannels(ctx context.Context, orm *gorm.DB, chs []NewChannel, supplyID int) ([]int, error) {
	ids := make([]int, len(chs))
	ctx, cancel := intentDB(ctx)
	defer cancel()
	err := orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var status int
		if err := tx.Model(&models.Supply{}).Select("status").Where("id = ?", supplyID).
			Scan(&status).Error; err != nil {
			return err
		}
		for i := range chs {
			chs[i].SupplyID = supplyID
		}
		// 新渠道沿批次现值作 want（停用批次补齐的渠道保持停用，批次/渠道
		// 在出生时就不分叉）；新建批次恒为启用。
		return insertChannelBatch(tx, chs, cmp.Or(status, 1), ids)
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// insertChannelBatch 是 createChannels/attachChannels 共用的落库体：accept_new
// 每池只查一次，逐渠道一行主表 + 一行投放。want 是渠道出生时的启停意图。
// The pool's accept_new is checked once per submission, not once per
// key: a 50-key batch used to run the same indexed COUNT 50 times
// inside this transaction. The row lock the COUNT shares with the
// pool update keeps a stop-taking-channels from racing the batch.
func insertChannelBatch(tx *gorm.DB, chs []NewChannel, want int, ids []int) error {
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
			TemplateId: tplPtr(c.TemplateID), SupplyId: intPtr(c.SupplyID),
			Label: c.Label, Name: c.Name, Spec: c.Spec, ModelsUpload: c.ModelsUpload, WantStatus: want}
		row.CreateBy, row.UpdateBy = int(c.OwnerUserID), int(c.OwnerUserID)
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		ids[i] = row.Id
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
}

// WipeStoredKeys nulls whatever key material still sits in channel rows (方案
// B: keys are never stored — the key_sealed column predates the policy). The
// writer runs it once per tenure, before jobs can claim a key that is not
// there anymore.
func WipeStoredKeys(ctx context.Context, orm *gorm.DB) error {
	return orm.WithContext(ctx).Model(&models.Channel{}).
		Where("key_sealed IS NOT NULL").Update("key_sealed", gorm.Expr("NULL")).Error
}

// SoftDeleteChannel marks an active channel deleted; ErrNotFound if it was not.
// The soft-delete marker is milliseconds (models.ModelTime).
func SoftDeleteChannel(ctx context.Context, orm *gorm.DB, channelID int, by int) error {
	return affected(orm.WithContext(ctx).Model(&models.Channel{}).
		Where("id = ? AND deleted_at = 0", channelID).
		Updates(map[string]any{"deleted_by": by, "deleted_at": time.Now().UnixMilli()}))
}

// IDs returns the local channel ids of ms: for scope checks.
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
