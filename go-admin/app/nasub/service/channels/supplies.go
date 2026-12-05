package channels

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
)

// SuppliesQuery narrows the 上传主表 list: Label a fuzzy 标识 match（一次
// 提交的批次标识）, Type the channel category the submission recorded,
// Status the batch's intent state (1 启用 / 2 停用; 0 = 不限), UserID the
// owning supplier (admins narrow freely — a master agent's id reads the
// whole family, matching the supplier page's family rollups; suppliers may
// only pick themselves or a family member), LostOnly 失联批次（存在未收敛
// 渠道，失联渠道页的数据面）.
type SuppliesQuery struct {
	Label     string
	Type      int
	Status    int
	UserID    int64
	LostOnly  bool
	PageIndex int
	PageSize  int
}

// SupplyRow is one 上传主表 row as the page shows it: the submission's
// config（标识/分类/模型/密钥数）, its 子表渠道汇总（渠道数与已用/已结/待结，
// 见 SupplyRollup 的口径） and the ownership view. Label is clickable: the
// page's detail dialog lists the row's channels (GET /nasub/channels?
// supply_id=…), so the 主表 stays one level and the 子表 lives in the dialog.
type SupplyRow struct {
	ID    int    `json:"id"`
	Label string `json:"label"`
	// Names 是子表渠道的实际名称（站点回传的推送名）：主表列「渠道名称」
	// 展示它们，标识（label）退为次行。
	Names []string `json:"names"`
	Type  int      `json:"type"`
	// GroupID/MultiKeyMode/Proxy/Rpm*/Extra 是修改弹窗的回填源（提交时的
	// 表单原样，密钥不落库所以没有密钥可回填）；extra 对供应商剥掉
	// base_url——渠道上游地址与渠道列表同一条防线，只留服务端。
	GroupID        int             `json:"group_id"`
	Models         string          `json:"models"`
	Mode           string          `json:"mode"`
	MultiKeyMode   string          `json:"multi_key_mode,omitempty"`
	Proxy          string          `json:"proxy,omitempty"`
	RpmLimit       int             `json:"rpm_limit"`
	RpmRampMinutes int             `json:"rpm_ramp_minutes"`
	Extra          json.RawMessage `json:"extra,omitempty"`
	Status         int             `json:"status"` // 批次意向状态：1 启用 / 2 停用（主表先改，子表级联）
	KeyCount       int             `json:"key_count"`
	Channels       int64           `json:"channels"`
	Used           float64         `json:"used"`
	Settled        float64         `json:"settlement"`
	Pending        float64         `json:"pending"`
	CreatedAt      int64           `json:"created_time"`
	Owner          *OwnerView      `json:"owner,omitempty"`
}

// ListSupplies answers one page of the caller's 上传主表 rows with their
// 子表汇总. Scope mirrors the channel list's (Caller.Scope): a supplier sees
// its family's or own submissions, a scoped admin the ones on their chain,
// AllData everything — the supply row carries the same owner/admin pair the
// channel rows do, copied at submission time.
func (s Service) ListSupplies(ctx context.Context, c Caller, q SuppliesQuery) ([]SupplyRow, int64, error) {
	orm := runtime.Orm()
	scope := c.Scope()
	// 供应商也能按人收窄（供应商管理页「渠道管理」弹窗的工作台对应面），但
	// 只能在自己的可见集里挑——越界直接拒绝而非静默放宽，与渠道列表同尺。
	if c.Supplier && q.UserID > 0 && !c.coversUser(q.UserID) {
		return nil, 0, errf(http.StatusBadRequest, "user_id %d 不在可见范围", q.UserID)
	}
	build := func() *gorm.DB {
		db := orm.WithContext(ctx).Model(&models.Supply{})
		switch {
		case len(scope.UserIDs) > 0:
			db = db.Where("owner_user_id IN ?", scope.UserIDs)
		case scope.UserID > 0:
			db = db.Where("owner_user_id = ?", scope.UserID)
		case scope.AdminID > 0:
			db = db.Where("admin_id = ?", scope.AdminID)
		}
		if label := strings.TrimSpace(q.Label); label != "" {
			db = db.Where("label LIKE ?", "%"+label+"%")
		}
		if q.Type > 0 {
			db = db.Where("type = ?", q.Type)
		}
		if q.Status > 0 {
			db = db.Where("status = ?", q.Status)
		}
		if q.UserID > 0 {
			// 管理员：总代按家族取（自己+名下子供应商），其余按本人；供应商
			// 已过 coversUser，按本人。与 scope 的 AND 交集即最终可见集。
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
		if q.LostOnly {
			// 失联批次：存在未收敛子表渠道的批次（对账口径见 lostChannelCond）。
			// 外层表不带别名，主表状态用全表名引用。
			db = db.Where("EXISTS (SELECT 1 FROM nasub_channel c WHERE c.supply_id = nasub_supply.id AND c.deleted_at = 0 AND " +
				fmt.Sprintf(lostChannelCond, "nasub_supply.status") + ")")
		}
		return db
	}
	var count int64
	if err := build().Count(&count).Error; err != nil {
		return nil, 0, err
	}
	if count == 0 {
		return []SupplyRow{}, 0, nil
	}
	page := build().Order("id DESC")
	if q.PageSize > 0 {
		page = page.Limit(q.PageSize)
		if q.PageIndex > 1 {
			page = page.Offset((q.PageIndex - 1) * q.PageSize)
		}
	}
	var rows []models.Supply
	if err := page.Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	ids := make([]int, len(rows))
	ownerIDs := make(map[int]struct{}, len(rows))
	for i, sp := range rows {
		ids[i] = sp.Id
		ownerIDs[sp.OwnerUserId], ownerIDs[sp.AdminId] = struct{}{}, struct{}{}
	}
	used, counts, err := supplyAggregates(ctx, orm, ids)
	if err != nil {
		// 汇总失败该行金额按 0 展示并留痕（列表不能因一个统计列挂掉），
		// 与 usage summary 的 stale 同一哲学。
		logf("supply aggregates: %v", err)
	}
	// 子表渠道实际名称（站点回传的推送名）：主表「渠道名称」列的数据源。
	var nameRows []struct {
		SupplyID int
		Name     string
	}
	if err := orm.WithContext(ctx).Model(&models.Channel{}).
		Select("supply_id, name").Where("supply_id IN ? AND deleted_at = 0", ids).
		Order("supply_id, id").Scan(&nameRows).Error; err != nil {
		logf("supply channel names: %v", err)
	}
	childNames := map[int][]string{}
	for _, r := range nameRows {
		childNames[r.SupplyID] = append(childNames[r.SupplyID], r.Name)
	}
	names := supplyOwnerNames(ctx, orm, ownerIDs)
	pools := runtime.Pools()
	settled := supplySettled(ctx, orm, ids)
	out := make([]SupplyRow, len(rows))
	for i, sp := range rows {
		usedUsd := snapshotDollar(pools, used[sp.Id])
		pending := usedUsd - settled[sp.Id]
		if pending < 0 { // 列表口径：预付结余不显示为负待结
			pending = 0
		}
		out[i] = SupplyRow{ID: sp.Id, Label: sp.Label, Names: childNames[sp.Id],
			Type: sp.Type, GroupID: sp.GroupID, Models: sp.Models,
			Mode: sp.Mode, MultiKeyMode: sp.MultiKeyMode, Proxy: sp.Proxy,
			RpmLimit: sp.RpmLimit, RpmRampMinutes: sp.RpmRampMinutes,
			Extra:  supplyExtraFor(c.Supplier, sp.Extra),
			Status: sp.Status, KeyCount: sp.KeyCount, Channels: counts[sp.Id],
			Used: usedUsd, Settled: settled[sp.Id], Pending: pending,
			CreatedAt: sp.CreatedAt.Unix(),
			Owner: &OwnerView{UserID: int64(sp.OwnerUserId), Username: names[sp.OwnerUserId],
				AdminID: int64(sp.AdminId), AdminUsername: names[sp.AdminId]}}
	}
	return out, count, nil
}

// supplyOwnerNames looks up the display names of owners and admins in one
// query, best effort（用户被删显示空名，与 fillNames 同规则）.
func supplyOwnerNames(ctx context.Context, orm *gorm.DB, ids map[int]struct{}) map[int]string {
	out := map[int]string{}
	if len(ids) == 0 {
		return out
	}
	idList := make([]int, 0, len(ids))
	for id := range ids {
		if id > 0 {
			idList = append(idList, id)
		}
	}
	if len(idList) == 0 {
		return out
	}
	var rows []struct {
		UserID   int
		Username string
	}
	if err := orm.WithContext(ctx).Table("sys_user").
		Select("user_id, username").Where("user_id IN ?", idList).Scan(&rows).Error; err != nil {
		logf("supply owner names: %v", err)
		return out
	}
	for _, r := range rows {
		out[r.UserID] = r.Username
	}
	return out
}

// SetSupplyStatus 批次级启停：主表意图先行（CommitSupplyStatus 同事务级联
// 子表 want_status 与投放脏标志），推送随后由 worker 收敛——批次含几十条
// 渠道时逐个内联推送会把请求拖成串行站点 IO，异步收敛才是 CAP 的正确用法
// （单渠道 SetStatus 保留 fast path，是它的规模不同）。返回受影响渠道数。
func (s Service) SetSupplyStatus(ctx context.Context, c Caller, supplyID, status int, by int, byName string) (int, error) {
	if status != 1 && status != 2 {
		return 0, errf(http.StatusBadRequest, "status 只能为 1 或 2")
	}
	orm := runtime.Orm()
	// 可见范围与列表同尺：批次行按 owner/admin 划定，越界即 404（不确认存在性）
	scope := c.Scope()
	q := orm.WithContext(ctx).Model(&models.Supply{}).Where("id = ?", supplyID)
	switch {
	case len(scope.UserIDs) > 0:
		q = q.Where("owner_user_id IN ?", scope.UserIDs)
	case scope.UserID > 0:
		q = q.Where("owner_user_id = ?", scope.UserID)
	case scope.AdminID > 0:
		q = q.Where("admin_id = ?", scope.AdminID)
	}
	var cnt int64
	if err := q.Count(&cnt).Error; err != nil {
		return 0, err
	}
	if cnt == 0 {
		return 0, errf(http.StatusNotFound, "批次不存在")
	}
	n, err := CommitSupplyStatus(withoutCancel(ctx), orm, supplyID, status)
	if err != nil {
		return 0, err
	}
	s.audit(ctx, by, byName, "supply.status", supplyID, audit.Detail{"to": status, "channels": n})
	return n, nil
}

// LostChannel is one 渠道 whose 批次意图与子表/远端状态未收敛：主表 status、
// 渠道 want_status、远端实际（快照）三者任两者不一致，或推送尚未送达
// （脏标志/在途/失败）。「失联渠道」页的数据源。
type LostChannel struct {
	ChannelID    int    `json:"id"`
	Name         string `json:"name"`
	Label        string `json:"label"`
	SupplyID     int    `json:"supply_id"`
	SupplyLabel  string `json:"supply_label"`
	SupplyStatus int    `json:"supply_status"`
	WantStatus   int    `json:"want_status"`
	RemoteStatus int    `json:"remote_status"` // 远端实际（快照优先，意图兜底）
	PushState    string `json:"push_state"`
	PoolNames    string `json:"pool_names"` // 投放站点名（逗号分隔）
	Attempts     int    `json:"attempts"`
	LastError    string `json:"last_error"`
	UpdatedTime  int64  `json:"updated_time"` // Unix 秒：datetime 不能直扫 int64，SQL 里 UNIX_TIMESTAMP 转换
}

// remoteStatusExpr 把远端快照状态归一到意图的语义（1 启用 / 2 停用）：
// new-api 的 3 = 自动禁用（上游测试不通过）——渠道列表的口径里 2/3 都是
// 「关」（Filter.Status 同款），不能把 want=2 + cached=3 当失联。
const remoteStatusExpr = `CASE
	WHEN COALESCE(c.cached_status, 0) = 0 THEN c.want_status
	WHEN c.cached_status IN (2, 3) THEN 2
	ELSE c.cached_status END`

// lostChannelCond 是「一条子表渠道未收敛」的对账条件（c = 子表渠道别名）：
// 主表(批次)状态、渠道意图与远端快照三者任两者不一致，或存在未送达/在途/
// 失败的投放。%s 是主表状态列的引用——逐渠道对账（LostChannels，主表
// 别名 s）传 "s.status"；批次过滤（ListSupplies 的 EXISTS，外层表不带
// 别名）传 "nasub_supply.status"。逐渠道用（LostChannels 的 JOIN）与
// 批次 EXISTS（ListSupplies.LostOnly）共用同一把尺子。
const lostChannelCond = `%s <> c.want_status
	OR (` + remoteStatusExpr + `) <> c.want_status
	OR EXISTS (SELECT 1 FROM nasub_channel_placement p
		WHERE p.channel_id = c.id AND p.deleted_at = 0
		  AND (p.status_dirty = 1 OR p.config_dirty = 1 OR p.keys_dirty = 1
		    OR p.state IN ('pending', 'pushing', 'failed')))`

// LostChannels answers the 渠道 in the caller's scope whose 批次意图、渠道
// 意图与远端实际没有对齐：批次 status ≠ 渠道 want、远端快照 ≠ 渠道 want、
// 或存在未送达（脏标志）/在途/失败的投放。这是推送收敛管道的对账页——
// 一切正常时它应该是空的。limit 封顶返回行数（大事故时数千条失联不该把
// 页面和 DB 一次打满），truncated 标记「还有更多未展示」。
func (s Service) LostChannels(ctx context.Context, c Caller, limit int) (list []LostChannel, truncated bool, err error) {
	if limit <= 0 {
		limit = 200
	}
	orm := runtime.Orm()
	scope := c.Scope()
	base := orm.WithContext(ctx).Table("nasub_supply s").
		Where("s.deleted_at = 0")
	switch {
	case len(scope.UserIDs) > 0:
		base = base.Where("s.owner_user_id IN ?", scope.UserIDs)
	case scope.UserID > 0:
		base = base.Where("s.owner_user_id = ?", scope.UserID)
	case scope.AdminID > 0:
		base = base.Where("s.admin_id = ?", scope.AdminID)
	}
	// 中间行：updated_at 扫 time.Time 再转 Unix——UNIX_TIMESTAMP/CAST 这类
	// 方言函数会让 sqlite 单测失聪，时间换算留在 Go 侧。
	type lostRow struct {
		ChannelID    int
		Name         string
		Label        string
		WantStatus   int
		RemoteStatus int
		UpdatedAt    time.Time
		SupplyID     int
		SupplyLabel  string
		SupplyStatus int
	}
	var rawRows []lostRow
	if err := base.
		Select(`c.id AS channel_id, c.name AS name, c.label AS label, c.want_status AS want_status,
			` + remoteStatusExpr + ` AS remote_status,
			c.updated_at AS updated_time,
			s.id AS supply_id, s.label AS supply_label, s.status AS supply_status`).
		Joins("JOIN nasub_channel c ON c.supply_id = s.id AND c.deleted_at = 0").
		Where(fmt.Sprintf(lostChannelCond, "s.status")).
		Order("c.id DESC").Limit(limit + 1).Scan(&rawRows).Error; err != nil {
		logf("lost channels query: %v", err)
		return nil, false, err
	}
	truncated = len(rawRows) > limit
	if truncated {
		rawRows = rawRows[:limit]
	}
	rows := make([]LostChannel, len(rawRows))
	for i, r := range rawRows {
		rows[i] = LostChannel{ChannelID: r.ChannelID, Name: r.Name, Label: r.Label,
			WantStatus: r.WantStatus, RemoteStatus: r.RemoteStatus,
			SupplyID: r.SupplyID, SupplyLabel: r.SupplyLabel, SupplyStatus: r.SupplyStatus,
			UpdatedTime: r.UpdatedAt.Unix()}
	}
	if len(rows) == 0 {
		return []LostChannel{}, false, nil
	}
	// 投放详情（站点名/退避次数/失败原因）与推送态汇总：失联的原因要能
	// 在页面上直接读出来。
	ids := make([]int, len(rows))
	for i, r := range rows {
		ids[i] = r.ChannelID
	}
	var ps []models.ChannelPlacement
	if err := orm.WithContext(ctx).
		Where("channel_id IN ? AND deleted_at = 0", ids).
		Order("channel_id, seq, pool_id").Find(&ps).Error; err != nil {
		logf("lost channels placements: %v", err)
		return nil, false, err
	}
	pools := runtime.Pools()
	byCh := map[int][]models.ChannelPlacement{}
	for _, p := range ps {
		byCh[p.ChannelId] = append(byCh[p.ChannelId], p)
	}
	for i := range rows {
		pl := byCh[rows[i].ChannelID]
		rows[i].PushState = pushStateOfPlacements(pl)
		names := make([]string, 0, len(pl))
		for _, p := range pl {
			if pools != nil {
				if pool := pools.Get(p.PoolId); pool != nil {
					names = append(names, pool.Name)
					continue
				}
			}
			names = append(names, fmt.Sprintf("#%d", p.PoolId))
		}
		rows[i].PoolNames = strings.Join(names, ", ")
		for _, p := range pl { // 失败痕迹取最刺眼的一份
			if p.Attempts > rows[i].Attempts {
				rows[i].Attempts = p.Attempts
			}
			if rows[i].LastError == "" {
				rows[i].LastError = p.LastError
			}
		}
	}
	return rows, truncated, nil
}

// pushStateOfPlacements sums the placements' push states into the coarse
// label the pages show（与 pushState(Mapping) 同口径，按投放行直接算）.
func pushStateOfPlacements(ps []models.ChannelPlacement) string {
	switch {
	case len(ps) == 0:
		return "gone"
	case slices.ContainsFunc(ps, func(p models.ChannelPlacement) bool { return p.State == "failed" }):
		return "failed"
	case slices.ContainsFunc(ps, func(p models.ChannelPlacement) bool {
		return p.State == "pending" || p.State == "pushing"
	}):
		return "pushing"
	case slices.ContainsFunc(ps, func(p models.ChannelPlacement) bool {
		return p.StatusDirty || p.ConfigDirty || p.KeysDirty
	}):
		return "partial"
	}
	return "done"
}

// supplyExtraFor 是主表 extra 的下发口径：供应商剥掉 base_url（上游地址与
// 渠道列表同一条防线），其余字段（类型动态配置 + 模型映射）原样回填修改
// 弹窗；管理员全量。extra 为空或不是对象时原样返回。
func supplyExtraFor(supplier bool, extra json.RawMessage) json.RawMessage {
	if !supplier || len(extra) == 0 {
		return extra
	}
	var m map[string]any
	if err := json.Unmarshal(extra, &m); err != nil {
		return extra
	}
	delete(m, "base_url")
	out, err := json.Marshal(m)
	if err != nil {
		return extra
	}
	return out
}
