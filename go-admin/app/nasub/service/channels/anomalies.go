package channels

import (
	"context"
	"encoding/json"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// 同步异常台账（nasub_channel_anomaly）：同步轮在写快照前后比对渠道现状，
// 把「不能对」的事记下来——消耗变少（站点计数被清零或渠道被带外重建，
// 出账/结算的口径从此对不上）与站点模型超出配置范围（远端 models 比我方
// spec 多出模型，等于渠道在站点上被改宽）。一行 = 一个问题实例：指纹
// （kind|渠道|站点|形态）去重，复现只涨次数与最近时间——同步每几分钟一轮，
// 不去重台账会被同一问题刷满。快照列（渠道名/标识/分组/站点/归属人）在
// 发现时刻定格，渠道改名、迁移、删除后这行仍能独立回答「问题在哪里」。

// 台账 Kind 列的两个档位（前端文案按它映射）。
const (
	AnomalyQuotaDrop      = "quota_drop"      // 消耗变少：本轮消耗 < 上一轮落库值
	AnomalyModelsMismatch = "models_mismatch" // 站点模型超出配置：远端 models 多出配置外模型
)

// AnomalyWatcher accumulates one sync pass's detection candidates (per pool,
// per round) and files them into the台账 at the end. Detection is read-only
// on the mappings; only Record writes.
type AnomalyWatcher struct {
	pool     *connection.Pool
	poolID   int64
	fresh    map[int]*newapi.Channel
	now      int64
	anoms    []models.ChannelAnomaly
	poolName string
}

// NewAnomalyWatcher starts a pass's watcher: pool is the site this round
// synced (its name is snapshotted into every row it files), fresh the pass's
// raw remote rows keyed by new-api id (models mismatch reads them).
func NewAnomalyWatcher(pool *connection.Pool, poolID int64, fresh map[int]*newapi.Channel) *AnomalyWatcher {
	poolName := ""
	if pool != nil {
		poolName = pool.Name
	}
	return &AnomalyWatcher{pool: pool, poolID: poolID, fresh: fresh, now: time.Now().Unix(), poolName: poolName}
}

// Watch runs both checks for one channel this pass merged:
//   - 消耗变少: newQuota (the merged consumption this pass computed, home-pool
//     units — the same尺 the cached column is written in) is below the
//     channel's last synced reading (m.CachedUsedQuota). new-api's counter
//     only ever grows, so a drop means the channel was rebuilt on the site or
//     the counter was reset out of band. A nil cached column (never synced)
//     has no previous reading to compare — not judged.
//   - 站点模型超出配置: the site's raw model list holds models our scope never
//     granted — the channel was widened remotely. The scope is the spec's
//     frozen value (current intent, edits included), falling back to the
//     upload-frozen intersection; neither present, nothing to compare.
func (w *AnomalyWatcher) Watch(m Mapping, newQuota int64) {
	base := models.ChannelAnomaly{
		ChannelId: m.ChannelID, PoolId: w.poolID,
		ChannelName: m.Name, ChannelLabel: m.Label,
		PoolName: w.poolName, OwnerUserId: int(m.OwnerUserID), OwnerName: m.OwnerUsername,
		AdminId: int(m.AdminID), AdminName: m.AdminUsername,
		Occurrences: 1, FirstSeenAt: w.now, LastSeenAt: w.now,
	}
	if m.CachedUsedQuota != nil && newQuota < int64(*m.CachedUsedQuota) {
		detail, _ := json.Marshal(map[string]any{"old": *m.CachedUsedQuota, "new": newQuota})
		base.Kind = AnomalyQuotaDrop
		base.Fingerprint = anomalyFingerprint(AnomalyQuotaDrop, m.ChannelID, w.poolID,
			strconv.FormatFloat(*m.CachedUsedQuota, 'f', -1, 64)+"/"+strconv.FormatInt(newQuota, 10))
		base.Detail = string(detail)
		w.anoms = append(w.anoms, base)
	}
	sp := ParseSpec(m.Spec)
	configured := sp.Models
	if configured == "" {
		configured = m.ModelsUpload
	}
	if configured == "" {
		return
	}
	for _, p := range m.Placements {
		if p.PoolID != w.poolID || p.State != "created" || p.NewAPIID <= 0 {
			continue
		}
		raw, ok := w.fresh[p.NewAPIID]
		if !ok || raw == nil {
			continue
		}
		extras := extraModels(configured, raw.Models)
		if len(extras) == 0 {
			continue
		}
		detail, _ := json.Marshal(map[string]any{
			"configured": configured, "actual": raw.Models, "extra": extras})
		row := base
		row.Kind = AnomalyModelsMismatch
		row.GroupName = sp.Group
		row.Fingerprint = anomalyFingerprint(AnomalyModelsMismatch, m.ChannelID, w.poolID, strings.Join(extras, ","))
		row.Detail = string(detail)
		w.anoms = append(w.anoms, row)
	}
}

// Record files the pass's candidates: a fingerprint already in the台账 means
// the same problem again — bump occurrences, refresh the last-seen stamp and
// the evidence, keep first-seen. New fingerprints open a row. Per-candidate
// best-effort: one failure never blocks its siblings or the sync round (the
// next round re-detects and re-files).
func (w *AnomalyWatcher) Record(ctx context.Context, orm *gorm.DB) {
	for i := range w.anoms {
		a := &w.anoms[i]
		var exist models.ChannelAnomaly
		err := orm.WithContext(ctx).Where("fingerprint = ?", a.Fingerprint).First(&exist).Error
		if err == nil {
			updates := map[string]any{
				"occurrences":  exist.Occurrences + 1,
				"last_seen_at": a.LastSeenAt,
				"detail":       a.Detail,
			}
			if err := orm.WithContext(ctx).Model(&models.ChannelAnomaly{}).
				Where("id = ?", exist.Id).Updates(updates).Error; err != nil {
				log.Printf("anomaly ledger bump %d: %v", exist.Id, err)
			}
			continue
		}
		if err := orm.WithContext(ctx).Create(a).Error; err != nil {
			// 并发轮可能同指纹抢建：唯一键冲突说明已有人记了，当 bump 输掉
			// 即可；其余错误记日志不阻断本轮。
			log.Printf("anomaly ledger record channel %d pool %d: %v", a.ChannelId, a.PoolId, err)
		}
	}
	w.anoms = nil
}

// anomalyFingerprint hashes the dedup key into the台账's fingerprint column
// (FNV-64a, the same hash the cache diff uses): a stable id for「同一问题」
// that stays far inside the 64-char column for any shape.
func anomalyFingerprint(kind string, channelID int, poolID int64, shape string) string {
	key := kind + "|" + strconv.Itoa(channelID) + "|" + strconv.FormatInt(poolID, 10) + "|" + shape
	return strconv.FormatUint(CacheRowHash([]byte(key)), 10)
}

// extraModels answers the names in actual that configured lacks (order kept).
func extraModels(configured, actual string) []string {
	allowed := ModelList(configured)
	var extras []string
	for _, name := range ModelList(actual) {
		if !slices.Contains(allowed, name) {
			extras = append(extras, name)
		}
	}
	return extras
}

// ---- 读侧：台账列表（供货管理 · 同步异常页）----

// AnomalyRow is one台账 row as the page shows it: the snapshot columns (where
// it happened, whom it belongs to) plus the evidence and the counts.
type AnomalyRow struct {
	Id           int             `json:"id"`
	ChannelId    int             `json:"channel_id"`
	PoolId       int64           `json:"pool_id"`
	PoolName     string          `json:"pool_name"`
	Kind         string          `json:"kind"`
	ChannelName  string          `json:"channel_name"`
	ChannelLabel string          `json:"channel_label"`
	GroupName    string          `json:"group_name"`
	OwnerUserId  int             `json:"owner_user_id"`
	OwnerName    string          `json:"owner_name"`
	Detail       json.RawMessage `json:"detail"`
	Occurrences  int             `json:"occurrences"`
	FirstSeenAt  int64           `json:"first_seen_at"`
	LastSeenAt   int64           `json:"last_seen_at"`
}

// AnomaliesQuery narrows the台账: Kind the anomaly class (empty = all),
// PoolID the site, Label the批次标识 fuzzy match, UserID one owner (admins
// narrow freely — a master's id reads the whole family, matching the channel
// list; suppliers only within their own scope).
type AnomaliesQuery struct {
	Kind      string
	PoolID    int64
	Label     string
	UserID    int64
	PageIndex int
	PageSize  int
}

// ListAnomalies answers one page of the台账 in the caller's scope, newest
// recurrence first — the ops reading order (what came back just now). Names
// resolve fresh against sys_user (a rename must not hide the person), the
// detection-time snapshots stay as the fallback for gone accounts.
func (s Service) ListAnomalies(ctx context.Context, c Caller, q AnomaliesQuery) ([]AnomalyRow, int64, error) {
	orm := runtime.Orm()
	scope := c.Scope()
	build := func() *gorm.DB {
		db := orm.WithContext(ctx).Model(&models.ChannelAnomaly{})
		switch {
		case len(scope.UserIDs) > 0:
			db = db.Where("owner_user_id IN ?", scope.UserIDs)
		case scope.UserID > 0:
			db = db.Where("owner_user_id = ?", scope.UserID)
		case scope.AdminID > 0:
			db = db.Where("admin_id = ?", scope.AdminID)
		}
		if q.Kind != "" {
			db = db.Where("kind = ?", q.Kind)
		}
		if q.PoolID > 0 {
			db = db.Where("pool_id = ?", q.PoolID)
		}
		if label := strings.TrimSpace(q.Label); label != "" {
			db = db.Where("channel_label LIKE ?", "%"+label+"%")
		}
		if q.UserID > 0 {
			// 管理员：总代按家族取（同渠道列表的 family 口径），其余按本人；
			// 供应商只能在 Scope 已划定的可见集里再收紧。
			if !c.Supplier {
				if userIDs, userID := adminOwnerSet(ctx, orm, q.UserID); len(userIDs) > 0 {
					db = db.Where("owner_user_id IN ?", userIDs)
				} else {
					db = db.Where("owner_user_id = ?", userID)
				}
			} else {
				db = db.Where("owner_user_id = ?", q.UserID)
			}
		}
		return db
	}
	var count int64
	if err := build().Count(&count).Error; err != nil {
		return nil, 0, err
	}
	if count == 0 {
		return []AnomalyRow{}, 0, nil
	}
	db := build().Order("last_seen_at DESC, id DESC")
	if q.PageSize > 0 {
		db = db.Limit(q.PageSize)
		if q.PageIndex > 1 {
			db = db.Offset((q.PageIndex - 1) * q.PageSize)
		}
	}
	var rows []models.ChannelAnomaly
	if err := db.Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]AnomalyRow, len(rows))
	names := userNames(ctx, orm, rows)
	for i, r := range rows {
		owner := names[int64(r.OwnerUserId)]
		if owner == "" {
			owner = r.OwnerName // 账号已删：退回发现时刻的快照名
		}
		out[i] = AnomalyRow{Id: r.Id, ChannelId: r.ChannelId, PoolId: r.PoolId, PoolName: r.PoolName,
			Kind: r.Kind, ChannelName: r.ChannelName, ChannelLabel: r.ChannelLabel, GroupName: r.GroupName,
			OwnerUserId: r.OwnerUserId, OwnerName: owner,
			Detail: json.RawMessage(r.Detail), Occurrences: r.Occurrences,
			FirstSeenAt: r.FirstSeenAt, LastSeenAt: r.LastSeenAt}
	}
	return out, count, nil
}

// userNames resolves the owner ids the page shows (best-effort: a failed
// read leaves the snapshot names in place).
func userNames(ctx context.Context, orm *gorm.DB, rows []models.ChannelAnomaly) map[int64]string {
	ids := map[int64]bool{}
	for _, r := range rows {
		ids[int64(r.OwnerUserId)] = true
	}
	keys := make([]int64, 0, len(ids))
	for id := range ids {
		if id > 0 {
			keys = append(keys, id)
		}
	}
	out := map[int64]string{}
	if len(keys) == 0 {
		return out
	}
	var us []struct {
		Id       int
		Username string
	}
	if err := orm.WithContext(ctx).Table("sys_user").Select("user_id AS id, username").
		Where("user_id IN ?", keys).Find(&us).Error; err != nil {
		return out
	}
	for _, u := range us {
		out[int64(u.Id)] = u.Username
	}
	return out
}
