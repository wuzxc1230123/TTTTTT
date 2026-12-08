package channels

import (
	"context"
	"encoding/json"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/dbx"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/accounts"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// 同步异常台账（nasub_channel_anomaly）：同步轮在写快照前后比对渠道现状，
// 把「不能对」的事记下来——消耗变少（站点计数被清零或渠道被带外重建，
// 出账/结算的口径从此对不上）、站点模型超出配置范围（远端 models 比我方
// spec 多出模型，等于渠道在站点上被改宽）、远端已删（站点点读确认渠道行
// 已不存在，本地仍是「启用」幽灵）与换钥未送达（这一站还在跑上一把密钥，
// 补推补不上，只有重新提交才收口）。一行 = 一个问题实例：指纹
// （kind|渠道|站点|形态）去重，复现只涨次数与最近时间——同步每几分钟一轮，
// 不去重台账会被同一问题刷满。快照列（渠道名/标识/分组/站点/归属人）在
// 发现时刻定格，渠道改名、迁移、删除后这行仍能独立回答「问题在哪里」。

// 台账 Kind 列的四个档位（前端文案按它映射）。
const (
	AnomalyQuotaDrop      = "quota_drop"      // 消耗变少：本轮消耗 < 上一轮落库值
	AnomalyModelsMismatch = "models_mismatch" // 站点模型超出配置：远端 models 多出配置外模型
	AnomalyRemoteDeleted  = "remote_deleted"  // 远端已删：站点点读确认渠道行已不存在
	AnomalyKeyStale       = "key_stale"       // 换钥未送达：这一站仍在跑上一把密钥（投放的 key_stale_at）
)

// 台账类别（AnomalyRow.Category）：比 Kind 粗一档的分组，页面的类别列与
// 类别筛选读它。Kind 是代码拥有的封闭集合，类别由 Kind 派生（不落库）
// ——历史行无需回填，新增档位在 anomalyKinds 挂上类别即自动进过滤。
const (
	AnomalyCatBilling   = "billing"   // 账务：消耗与出账/结算口径对不上
	AnomalyCatConfig    = "config"    // 配置：站点侧配置漂移（被改宽）
	AnomalyCatLifecycle = "lifecycle" // 生命周期：渠道在站点上消失，或停在上一把密钥上
)

// anomalyKinds is the closed set of 台账 Kinds, each with its 类别.
var anomalyKinds = map[string]string{
	AnomalyQuotaDrop:      AnomalyCatBilling,
	AnomalyModelsMismatch: AnomalyCatConfig,
	AnomalyRemoteDeleted:  AnomalyCatLifecycle,
	AnomalyKeyStale:       AnomalyCatLifecycle,
}

// AnomalyCategoryOf maps a Kind to its 类别; an unknown kind reads as ""
// (页面显示 —，类别过滤匹配不到它)。
func AnomalyCategoryOf(kind string) string { return anomalyKinds[kind] }

// anomalyCategoryKinds expands a 类别 into the Kind set it filters to
// (WHERE kind IN)。未知类别展开为空——调用方按空集短路。
func anomalyCategoryKinds(category string) []string {
	var kinds []string
	for _, kind := range slices.Sorted(maps.Keys(anomalyKinds)) {
		if anomalyKinds[kind] == category {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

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

// Watch runs the checks for one channel this pass merged:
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
//   - 远端已删: this pool's placement claims a site row (state created, has
//     an id) and this pass's point read answered ErrNoChannel（fresh 里该 id
//     带 nil 条目）——站点上已无此行，本地还挂着「在册」。列表页缺席不算数
//     （分页可能略过停用行），只有点读确认的 nil 是删除的事实；id 没被读过
//     （fresh 无此键）不判——积压点读自会去确认。
//   - 换钥未送达: this pool's placement carries key_stale_at — the site still
//     runs the channel's previous key and nothing delivers the new one (the
//     catch-up patch has no key field). Filed every pass while it stands: the
//     occurrence count is how long it has been left. A site row this pass
//     confirmed gone retires it with the key.
func (w *AnomalyWatcher) Watch(m Mapping, newQuota int64) {
	sp := ParseSpec(m.Spec)
	base := models.ChannelAnomaly{
		ChannelId: m.ChannelID, PoolId: w.poolID,
		ChannelName: m.Name, ChannelLabel: m.Label,
		// 分组快照两类异常都带（spec 冻结值）：此前只在 models_mismatch 落，
		// quota_drop 行的分组列一直是空（页面显示 —）。
		GroupName: sp.Group,
		PoolName:  w.poolName, OwnerUserId: int(m.OwnerUserID), OwnerName: m.OwnerUsername,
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
	// 远端已删：本池投放声称站点有行，而本轮点读确认没有了。指纹只取
	// kind|渠道|站点——重建后再删是同一问题的复现（bump 次数，detail 刷新
	// 为最新 id），不为它另开一行。
	for _, p := range m.Placements {
		if p.PoolID != w.poolID || p.State != "created" || p.NewAPIID <= 0 {
			continue
		}
		raw, read := w.fresh[p.NewAPIID]
		if !read || raw != nil {
			continue
		}
		detail, _ := json.Marshal(map[string]any{"newapi_channel_id": p.NewAPIID})
		row := base
		row.Kind = AnomalyRemoteDeleted
		row.Fingerprint = anomalyFingerprint(AnomalyRemoteDeleted, m.ChannelID, w.poolID, "")
		row.Detail = string(detail)
		w.anoms = append(w.anoms, row)
	}
	// 换钥未送达：本池投放带着没收到新密钥的标记（recordKeyRotation 写的
	// key_stale_at）。每一轮都记——它不会自愈，台账上的次数就是「这事挂了
	// 多少轮」；站点删了这条渠道之后旧钥随之作废（上一格判的正是它），不记。
	for _, p := range m.Placements {
		if p.PoolID != w.poolID || p.State != "created" || p.KeyStaleAt <= 0 {
			continue
		}
		if raw, read := w.fresh[p.NewAPIID]; read && raw == nil {
			continue
		}
		detail, _ := json.Marshal(map[string]any{"newapi_channel_id": p.NewAPIID,
			"since": p.KeyStaleAt, "stopped": p.KeyStaleStopped > 0})
		row := base
		row.Kind = AnomalyKeyStale
		row.Fingerprint = anomalyFingerprint(AnomalyKeyStale, m.ChannelID, w.poolID, "")
		row.Detail = string(detail)
		w.anoms = append(w.anoms, row)
	}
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
// it happened, whom it belongs to) plus the counts. The evidence JSON stays in
// the ledger's detail column (write-side only) — the page no longer serves it.
type AnomalyRow struct {
	Id           int    `json:"id"`
	ChannelId    int    `json:"channel_id"`
	PoolId       int64  `json:"pool_id"`
	PoolName     string `json:"pool_name"`
	Kind         string `json:"kind"`
	// Category 是 Kind 的粗分组（AnomalyCategoryOf 派生，不落库）：页面的
	// 类别列与类别筛选用；未知 kind 退空串（前端显示 —）。
	Category     string `json:"category,omitempty"`
	SupplyLabel  string `json:"supply_label"`
	ChannelName  string `json:"channel_name"`
	ChannelLabel string `json:"channel_label"`
	GroupName    string `json:"group_name"`
	OwnerUserId  int    `json:"owner_user_id"`
	OwnerName    string `json:"owner_name"`
	Occurrences  int    `json:"occurrences"`
	FirstSeenAt  int64  `json:"first_seen_at"`
	LastSeenAt   int64  `json:"last_seen_at"`
}

// AnomaliesQuery narrows the台账: Kind the anomaly class (empty = all),
// Category the coarser grouping it derives from (empty = all; both set = AND),
// StartTime/EndTime the 最近复现 window (unix seconds, inclusive ends),
// SupplyLabel the 批次名称 fuzzy match, ChannelName the 渠道名称 fuzzy match,
// UserID one owner (admins narrow freely — a master's id reads the whole
// family, matching the channel list; suppliers only within their own scope).
// （站点的 pool 过滤已随页面的四筛选定版移除；id 维度仍可按 UserID 收窄。）
type AnomaliesQuery struct {
	Kind        string
	Category    string
	StartTime   int64
	EndTime     int64
	SupplyLabel string
	ChannelName string
	UserID      int64
	PageIndex   int
	PageSize    int
}

// ListAnomalies answers one page of the台账 in the caller's scope, newest
// recurrence first — the ops reading order (what came back just now). Names
// resolve fresh against sys_user (a rename must not hide the person), the
// detection-time snapshots stay as the fallback for gone accounts.
func (s Service) ListAnomalies(ctx context.Context, c Caller, q AnomaliesQuery) ([]AnomalyRow, int64, error) {
	// 未知类别直接短路：空集的 kind IN () 在部分驱动上是语法错误，语义上
	// 也本就是「什么都没有」。
	if q.Category != "" && len(anomalyCategoryKinds(q.Category)) == 0 {
		return []AnomalyRow{}, 0, nil
	}
	orm := runtime.Orm()
	scope := c.Scope()
	build := func() *gorm.DB {
		db := inSupplyScope(orm.WithContext(ctx).Model(&models.ChannelAnomaly{}), scope, "")
		if q.Kind != "" {
			db = db.Where("kind = ?", q.Kind)
		}
		if q.Category != "" {
			db = db.Where("kind IN ?", anomalyCategoryKinds(q.Category))
		}
		if q.StartTime > 0 {
			db = db.Where("last_seen_at >= ?", q.StartTime)
		}
		if q.EndTime > 0 {
			db = db.Where("last_seen_at <= ?", q.EndTime)
		}
		// LIKE 的入参走 EscapeLike：名称里的 % _ 是字面，不是通配（与其余
		// 列表同一条防线——输入 "_" 曾命中一切单字符位）。
		if name := strings.TrimSpace(q.ChannelName); name != "" {
			db = db.Where("channel_name LIKE ? ESCAPE '\\'", "%"+EscapeLike(name)+"%")
		}
		if label := strings.TrimSpace(q.SupplyLabel); label != "" {
			// 批次名称是现解析的（渠道 → supply → label），筛选用 IN 下探；
			// 台账是历史，不避软删（与 supplyLabels 同一口径——软删批次的
			// 行仍要能被搜到）。
			db = db.Where("channel_id IN (SELECT nc.id FROM nasub_channel nc "+
				"JOIN nasub_supply ns ON ns.id = nc.supply_id WHERE ns.label LIKE ? ESCAPE '\\')",
				"%"+EscapeLike(label)+"%")
		}
		// 管理员：总代按家族取（同渠道列表的 family 口径），其余按本人；
		// 供应商只能在 Scope 已划定的可见集里再收紧。
		return narrowToOwner(ctx, orm, db, q.UserID, c.Supplier, "owner_user_id")
	}
	var count int64
	if err := build().Count(&count).Error; err != nil {
		return nil, 0, err
	}
	if count == 0 {
		return []AnomalyRow{}, 0, nil
	}
	db := dbx.PageScopeOpt(build().Order("last_seen_at DESC, id DESC"), q.PageIndex, q.PageSize)
	var rows []models.ChannelAnomaly
	if err := db.Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]AnomalyRow, len(rows))
	ownerIDs := make([]int64, 0, len(rows))
	for _, r := range rows {
		ownerIDs = append(ownerIDs, int64(r.OwnerUserId))
	}
	names := accounts.Names(ctx, orm, ownerIDs)
	labels := supplyLabels(ctx, orm, rows)
	for i, r := range rows {
		owner := names[int64(r.OwnerUserId)]
		if owner == "" {
			owner = r.OwnerName // 账号已删：退回发现时刻的快照名
		}
		out[i] = AnomalyRow{Id: r.Id, ChannelId: r.ChannelId, PoolId: r.PoolId, PoolName: r.PoolName,
			Kind: r.Kind, Category: AnomalyCategoryOf(r.Kind), SupplyLabel: labels[r.ChannelId],
			ChannelName: r.ChannelName, ChannelLabel: r.ChannelLabel,
			GroupName: r.GroupName,
			OwnerUserId: r.OwnerUserId, OwnerName: owner,
			Occurrences: r.Occurrences,
			FirstSeenAt: r.FirstSeenAt, LastSeenAt: r.LastSeenAt}
	}
	return out, count, nil
}

// supplyLabels resolves each台账 row's 批次名称 (渠道挂批次：channel_id →
// nasub_channel.supply_id → nasub_supply.label)，按页批量读一次。批次名是
// 生成即定、不再可改的（修改已下线），现读即快照；台账是历史，裸表读不
// 避软删——渠道或批次行没了这列仍要能答「问题在哪个批次」，读不到退空串
//（页面显示 —）。
func supplyLabels(ctx context.Context, orm *gorm.DB, rows []models.ChannelAnomaly) map[int]string {
	ids := map[int]bool{}
	for _, r := range rows {
		ids[r.ChannelId] = true
	}
	keys := make([]int, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	out := map[int]string{}
	if len(keys) == 0 {
		return out
	}
	var cs []struct {
		ChannelId int
		Label     string
	}
	if err := orm.WithContext(ctx).Table("nasub_channel c").
		Select("c.id AS channel_id, s.label AS label").
		Joins("LEFT JOIN nasub_supply s ON s.id = c.supply_id").
		Where("c.id IN ?", keys).Find(&cs).Error; err != nil {
		return out // 读失败退空映射：批次名列退 —，不挡台账本身
	}
	for _, c := range cs {
		out[c.ChannelId] = c.Label
	}
	return out
}
