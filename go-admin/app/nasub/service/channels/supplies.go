package channels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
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

// updateShape 是 UpdateSupply 校验通过后的定型输入：请求按上号同一把尺子
// 归一后的形态（与 UpdateRequest 的差异只在归一，不再携带原始文本）。
type updateShape struct {
	label     string
	key       string // 空串 = 保持各站点现有密钥
	mode      string // "" 沿用原模式，再退 single
	mkm       string // 聚合策略：留空沿用原值
	want      []string
	proxyLine string // 空串 = 更新渠道保持现出口、新增渠道由代理池分配
	reqExtra  newapi.Extra
}

// shapeUpdateRequest 把批次修改的请求体归一并校验——上号（createMatched）与
// 修改两条入口共用同一套规则（validLabel / checkMatchMode / checkMode /
// ParseExtra / 代理单行），漂移会被这里挡住。old 是主表现值：标识留空沿用
// 原标识；密钥留空时模式与聚合策略必须原样（密钥是模式的载体，改模式必须
// 连同新密钥提交）。
func shapeUpdateRequest(req UpdateRequest, old models.Supply) (updateShape, error) {
	sh := updateShape{}
	label, err := validLabel(req.Label)
	if err != nil {
		return sh, err
	}
	if label == "" {
		label = old.Label // 留空沿用原标识
	}
	key := CleanKey(req.Key)
	if len(key) > maxKeyBytes {
		return sh, errf(http.StatusBadRequest, "密钥过长（最多 64KB）")
	}
	mode := req.Mode
	if mode == "" {
		mode = old.Mode // 留空沿用原模式（无模式记录的旧行退 single）
	}
	if mode == "" {
		mode = "single"
	}
	req.Mode = mode // 归一写回：checkMode/shapeMatched 读的是 asCreate() 的字段
	mkm := req.MultiKeyMode
	if mkm == "" {
		mkm = old.MultiKeyMode // 策略留空沿用原值
	}
	if err := checkMatchMode(req.asCreate()); err != nil {
		return sh, err
	}
	// 密钥留空 = 只改配置不改密钥：模式与聚合策略必须原样（密钥是模式的
	// 载体——系统不保存密钥，改模式无法只换口径不换钥匙）。
	if key == "" && mode != old.Mode {
		return sh, errf(http.StatusBadRequest, "修改密钥模式必须同时填写新密钥（系统不保存密钥，无法只改模式）")
	}
	if key == "" && mode == "multi_to_single" && req.MultiKeyMode != "" && req.MultiKeyMode != old.MultiKeyMode {
		return sh, errf(http.StatusBadRequest, "修改聚合策略必须同时填写新密钥（系统不保存密钥，无法只改策略）")
	}
	if key != "" {
		if err := checkMode(req.asCreate(), key); err != nil {
			return sh, err
		}
	}
	want := ModelList(req.Models)
	if len(want) == 0 {
		return sh, errf(http.StatusBadRequest, "至少选择一个模型")
	}
	// 代理：匹配口径只有一行（与上号同尺）；留空的语义在执行侧——更新渠道
	// 保持现出口（可能是代理池分配的），新增渠道由代理池分配。
	proxyLines := splitProxyLines(req.Proxy)
	if len(proxyLines) > 1 {
		return sh, errf(http.StatusBadRequest, "批次修改的代理只支持填一行（全部渠道共用），留空则各渠道保持现有出口")
	}
	if len(proxyLines) == 1 {
		if err := validRelayProxy(proxyLines[0]); err != nil {
			return sh, err
		}
	}
	reqExtra, err := newapi.ParseExtra(req.Extra)
	if err != nil {
		return sh, errf(http.StatusBadRequest, "%s", err) // 客户端的 extra 问题，按 400 报
	}
	if reqExtra.Setting != "" {
		return sh, errf(http.StatusBadRequest, "出口代理与 RPM 保护请用编辑表单的专用字段（proxy / rpm），不接受 extra.setting")
	}
	return updateShape{label: label, key: key, mode: mode, mkm: mkm, want: want,
		proxyLine: strings.Join(proxyLines, ""), reqExtra: reqExtra}, nil
}

// UpdateResult is what a 批次修改 produced: the three sync counts（仍匹配
// 原位改 / 不再匹配停用 / 新命中新增）, the per-template outcomes and the
// pools the fast path did not reach (worker converges them).
type UpdateResult struct {
	Updated      int            `json:"updated"`
	Disabled     int            `json:"disabled"`
	Added        int            `json:"added"`
	Matches      []MatchOutcome `json:"matches"`
	PendingPools []int64        `json:"pending_pools,omitempty"`
}

// updatePlan is one re-match hit ready to execute: the template, its channel
// shape (请求覆盖、模板补缺) and relay policy, and the 子表渠道 it lands on —
// nil child = 新命中（新建），non-nil = 仍匹配（原位改）。
type updatePlan struct {
	tpl    Template
	ch     newapi.ChannelInput
	policy relayPolicy
	child  *models.Channel
	mi     int // 该计划在回执 matches 里的下标
}

// UpdateSupply 批次修改：改主表（表单原样的配置）+ 按所选分组重跑交集匹配
// + 子表渠道三态同步——
//   - 仍匹配（子表已有该模板的渠道）：原位改。spec 按新口径整支重算，远端
//     fast path（SetKey：新密钥可选、模型交集、extra、出口 setting）随请求
//     下发，未送达站点标 config_dirty 由 worker 按 spec 补推；
//   - 不再匹配（模板停用/换组/模型改小/换分类）：停用。意图先行
//     （CommitWantStatus 同事务落 want_status 与投放脏标志），远端由 worker
//     收敛——批次启停同一套 CAP 顺序；
//   - 新命中：新建并同步推送（密钥只随请求飞行；批次处于停用意图时随主表
//     落 want_status=2，推送后由 worker 收敛到位）。
//
// 主表更新与新增子表同事务；事务失败补偿删除已推送的站点渠道。可见范围与
// SetSupplyStatus 同尺（owner/admin 链，越界 404 不确认存在性）。
func (s Service) UpdateSupply(ctx context.Context, c Caller, supplyID int, req UpdateRequest, by int, byName string) (UpdateResult, error) {
	orm := runtime.Orm()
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
	var supply models.Supply
	if err := q.First(&supply).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return UpdateResult{}, errf(http.StatusNotFound, "批次不存在")
		}
		return UpdateResult{}, err
	}
	sh, err := shapeUpdateRequest(req, supply)
	if err != nil {
		return UpdateResult{}, err
	}
	// 分组限定（与 createMatched 同尺）：分组必选、须属于该分类且启用，且
	// 分组下有启用的模板可匹配。
	if req.GroupID <= 0 {
		return UpdateResult{}, errf(http.StatusBadRequest, "请选择渠道分组")
	}
	var group models.ChannelGroup
	if err := orm.WithContext(ctx).First(&group, "id = ? AND enabled = ?", req.GroupID, true).Error; err != nil {
		return UpdateResult{}, errf(http.StatusBadRequest, "所选渠道分组不存在或已停用，请重新选择")
	}
	if group.ChannelType != req.Type {
		return UpdateResult{}, errf(http.StatusBadRequest, "渠道分组 %s 不属于所选分类，请重新选择", group.Name)
	}
	enabled, err := EnabledTemplates(ctx, orm, req.Type)
	if err != nil {
		return UpdateResult{}, err
	}
	if len(enabled) == 0 {
		return UpdateResult{}, errf(http.StatusBadRequest, "该分类未开放")
	}
	enabled = templatesOfGroup(enabled, req.GroupID)
	if len(enabled) == 0 {
		return UpdateResult{}, errf(http.StatusBadRequest, "渠道分组 %s 下没有启用的模板，请联系管理员", group.Name)
	}

	// 子表现状与投放行：仍匹配/不再匹配的划分依据，更新路径的推送目标。
	var children []models.Channel
	if err := orm.WithContext(ctx).
		Where("supply_id = ? AND deleted_at = 0", supply.Id).Order("id").Find(&children).Error; err != nil {
		return UpdateResult{}, err
	}
	childIDs := make([]int, 0, len(children))
	byTpl := map[int]*models.Channel{}
	for i := range children {
		childIDs = append(childIDs, children[i].Id)
		if children[i].TemplateId != nil {
			byTpl[*children[i].TemplateId] = &children[i]
		} else {
			logf("supply %d channel %d has no template; left untouched", supply.Id, children[i].Id)
		}
	}
	plsByCh := map[int][]models.ChannelPlacement{}
	if len(childIDs) > 0 {
		var pls []models.ChannelPlacement
		if err := orm.WithContext(ctx).
			Where("channel_id IN ? AND deleted_at = 0", childIDs).
			Order("channel_id, seq, pool_id").Find(&pls).Error; err != nil {
			return UpdateResult{}, err
		}
		for _, p := range pls {
			plsByCh[p.ChannelId] = append(plsByCh[p.ChannelId], p)
		}
	}

	// 第一遍逐命中定型（含新增命中的站点可达性），全部完成后才开始动手：
	// 仍匹配的定型失败 = 新配置本身不合法，整单拒绝（不落半截状态）；新增
	// 命中的定型/可达失败 = 该模板跳过（与上号逐命中容错同口径）。
	pools := runtime.Pools()
	matches := make([]MatchOutcome, 0, len(enabled))
	var plans []updatePlan
	hitTpl := map[int]bool{}
	for _, tpl := range enabled {
		inter := intersectModels(tpl.Models, sh.want)
		if inter == "" { // 无交集：既非命中也非失败
			continue
		}
		child := byTpl[int(tpl.ID)]
		action := "add"
		if child != nil {
			action = "update"
		}
		matches = append(matches, MatchOutcome{TemplateID: tpl.ID, TemplateName: tpl.Name,
			PoolID: tpl.PoolID, Models: inter, Action: action})
		mi := len(matches) - 1
		ch, policy, err := shapeMatched(req.asCreate(), tpl, sh.reqExtra, sh.want)
		if err != nil {
			if child != nil {
				return UpdateResult{}, errf(http.StatusBadRequest, "模板 %s 的新配置不合法：%v", tpl.Name, err)
			}
			matches[mi].Msg = err.Error()
			continue
		}
		if child == nil { // 新增：站点可达性与 accept_new 与上号同尺（定型阶段不碰站点）
			pool := pools.Get(tpl.PoolID)
			if pool == nil || pool.Reason != "" {
				matches[mi].Msg = "站点暂时不可用，请稍后再试"
				continue
			}
			var takesNew int64
			if err := orm.WithContext(ctx).Model(&models.Pool{}).
				Where("id = ? AND accept_new = ?", tpl.PoolID, true).Count(&takesNew).Error; err != nil {
				return UpdateResult{}, err
			}
			if takesNew == 0 {
				matches[mi].Msg = "该模板的站点已停止接收新渠道，请联系管理员"
				continue
			}
		}
		plans = append(plans, updatePlan{tpl: tpl, ch: ch, policy: policy, child: child, mi: mi})
		hitTpl[int(tpl.ID)] = true
	}
	if len(matches) == 0 {
		return UpdateResult{}, errf(http.StatusBadRequest, "所选模型与该分组的启用模板无交集")
	}
	var updates, adds []updatePlan
	for _, p := range plans {
		if p.child == nil {
			adds = append(adds, p)
		} else {
			updates = append(updates, p)
		}
	}
	// 新增必须有密钥（随请求飞行；系统不落存储，无法事后补）
	if sh.key == "" && len(adds) > 0 {
		return UpdateResult{}, errf(http.StatusBadRequest,
			"本次修改将新增 %d 条渠道（%s 等），请填写密钥后再提交", len(adds), adds[0].tpl.Name)
	}
	// 停用集：模板已不在匹配集里的子表渠道（模板停用/换组/模型改小/换分类）
	var toDisable []*models.Channel
	for i := range children {
		if children[i].TemplateId != nil && !hitTpl[*children[i].TemplateId] {
			toDisable = append(toDisable, &children[i])
		}
	}

	wctx := withoutCancel(ctx)
	res := UpdateResult{Matches: matches}
	pending := map[int64]bool{}

	// ---- 停用：意图先行（want_status + status_dirty 同事务），远端由 worker 收敛 ----
	for _, ch := range toDisable {
		if err := CommitWantStatus(wctx, orm, ch.Id, 2); err != nil {
			return res, err
		}
		res.Disabled++
	}

	// ---- 仍匹配：原位改。远端 fast path 与 SetKey 同序（先推后落 spec），
	// 未送达站点标 config_dirty 由 worker 按 spec 补推；密钥留空 = patch 不带
	// key 字段，站点保留现有凭据（方案 B）。 ----
	for _, p := range updates {
		child := p.child
		old := parseSpec(child.Spec)
		keepProxy := sh.proxyLine
		if keepProxy == "" { // 留空保持该渠道现出口（可能是代理池分配的）
			keepProxy = parseSettingPublic(old.Extra.Setting).Proxy
		}
		sp := Spec{ChannelInput: p.ch, Mode: sh.mode, ProxySealed: p.tpl.ProxySealed}
		if sh.mode == "multi_to_single" {
			sp.MultiKeyMode = sh.mkm
		}
		sp.Extra.Setting = composeSetting(keepProxy, p.policy.rpmLimit, p.policy.rpmRampMinutes)
		raw, err := json.Marshal(sp)
		if err != nil {
			return res, err
		}
		var missPools []int64
		for _, pl := range plsByCh[child.Id] {
			if pl.State != models.PlacementCreated || pl.NewapiChannelId == nil || *pl.NewapiChannelId <= 0 {
				continue
			}
			pool := pools.Get(pl.PoolId)
			if pool == nil || pool.Reason != "" {
				missPools = append(missPools, pl.PoolId)
				continue
			}
			if err := pool.API.SetKey(wctx, *pl.NewapiChannelId, sh.key, child.Name, sp.Models, sp.Extra); err != nil {
				logf("supply %d channel %d in pool %d: %v", supply.Id, child.Id, pl.PoolId, err)
				missPools = append(missPools, pl.PoolId)
			}
		}
		if err := UpdateChannelEdit(wctx, orm, child.Id, raw, by); err != nil {
			if errors.Is(err, ErrNotFound) { // 与软删赛跑输了的渠道：跳过不计数
				continue
			}
			return res, err
		}
		if len(missPools) > 0 {
			if err := MarkDirty(wctx, orm, child.Id, missPools, false, true, false); err != nil {
				logf("supply %d channel %d: mark config_dirty for %v: %v", supply.Id, child.Id, missPools, err)
			}
			for _, id := range missPools {
				pending[id] = true
			}
		}
		res.Updated++
		matches[p.mi].OK, matches[p.mi].ChannelID = true, child.Id
	}

	// ---- 新增：与上号同一条推送路径（密钥只随请求飞行），落库与主表更新
	// 同事务；逐命中容错——一个命中失败只跳过它自己，兄弟照常落库。 ----
	type addedRow struct {
		pool *connection.Pool
		mi   int
		nc   NewChannel
	}
	var done []addedRow
	for _, p := range adds {
		proxyFor := sh.proxyLine
		if proxyFor == "" { // 留空 = 平台从代理池按最少分配优先分配（池空直连）
			proxyFor = assignPoolProxy(wctx, orm)
		}
		sp := Spec{ChannelInput: p.ch, Mode: sh.mode, ProxySealed: p.tpl.ProxySealed}
		if sh.mode == "multi_to_single" {
			sp.MultiKeyMode = sh.mkm
		}
		sp.Extra.Setting = composeSetting(proxyFor, p.policy.rpmLimit, p.policy.rpmRampMinutes)
		raw, err := json.Marshal(sp)
		if err != nil {
			return res, err
		}
		remark := newRemark(int64(supply.OwnerUserId), int64(supply.AdminId))
		chIn := sp.ChannelInput
		chIn.Name, chIn.Key, chIn.Remark, chIn.Status = PushName(sh.label), sh.key, remark, 1
		pool := pools.Get(p.tpl.PoolID)
		newIDs, err := pool.API.CreateChannel(wctx, newapi.CreateRequest{Mode: sp.Mode,
			MultiKeyMode: sp.MultiKeyMode, Channel: chIn})
		if err != nil || len(newIDs) != 1 {
			if err == nil {
				err = errors.New("new-api 响应缺少渠道 id")
			}
			matches[p.mi].Msg = UpstreamErr(err).Error()
			continue
		}
		matches[p.mi].OK, matches[p.mi].NewAPIID = true, newIDs[0]
		done = append(done, addedRow{pool: pool, mi: p.mi, nc: NewChannel{
			OwnerUserID: int64(supply.OwnerUserId), AdminID: int64(supply.AdminId),
			TemplateID: p.tpl.ID, Label: sh.label, Name: chIn.Name, Spec: raw,
			PoolID: p.tpl.PoolID, NewAPIID: newIDs[0], Remark: remark,
			WantStatus: supply.Status}})
	}

	// ---- 落库：主表更新（表单原样的配置）+ 新增子表同事务；事务失败补偿
	// 删除已推送的站点渠道，重试不产生重复。 ----
	nch := make([]NewChannel, len(done))
	for i, d := range done {
		nch[i] = d.nc
	}
	upd := map[string]any{
		"label": sh.label, "type": req.Type, "group_id": req.GroupID,
		"models": strings.Join(sh.want, ","), "mode": sh.mode, "multi_key_mode": sh.mkm,
		"proxy": sh.proxyLine, "rpm_limit": req.RpmLimit, "rpm_ramp_minutes": req.RpmRampMinutes,
		"update_by": by,
	}
	var mmOf struct {
		ModelMapping string `json:"model_mapping"`
	}
	_ = json.Unmarshal(req.Extra, &mmOf) // 非 JSON 已被 ParseExtra 拒过；映射显式落主表列
	upd["model_mapping"] = mmOf.ModelMapping
	upd["extra"] = []byte(req.Extra)
	if sh.key != "" { // 密钥留空沿用原 KeyCount（本次没换密钥，行数没变）
		if sh.mode == "multi_to_single" {
			upd["key_count"] = len(strings.Split(sh.key, "\n"))
		} else {
			upd["key_count"] = 1
		}
	}
	var ids []int
	err = orm.WithContext(wctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.Supply{}).Where("id = ?", supply.Id).Updates(upd).Error; err != nil {
			return err
		}
		if len(nch) == 0 {
			return nil
		}
		supplyRef := &models.Supply{}
		supplyRef.Id = supply.Id // 已存在的主表行：createChannels 只挂链不建行
		var terr error
		ids, terr = createChannels(wctx, tx, nch, supplyRef)
		return terr
	})
	if err != nil {
		for _, d := range done {
			if derr := d.pool.API.DeleteChannel(wctx, d.nc.NewAPIID); derr != nil {
				logf("compensate: delete new-api channel %d after failed supply update: %v", d.nc.NewAPIID, derr)
			}
		}
		return res, err
	}
	for k := range ids {
		matches[done[k].mi].ChannelID = ids[k]
	}
	res.Added = len(ids)
	// 新增渠道立刻回填缓存（与上号同款）：worker 的定时快照几分钟才跑一趟，
	// 没有这份 state_json，紧跟着的第一次修改/启停会把渠道当成「站点不可读」。
	byPool := map[int64][]int{}
	for k, d := range done {
		byPool[d.pool.ID] = append(byPool[d.pool.ID], k)
	}
	for poolID, ks := range byPool {
		newIDs := make([]int, 0, len(ks))
		localIDs := make([]int, 0, len(ks))
		for _, k := range ks {
			newIDs = append(newIDs, done[k].nc.NewAPIID)
			localIDs = append(localIDs, ids[k])
		}
		backfillFreshCache(wctx, orm, pools.Get(poolID), newIDs, localIDs)
	}

	for id := range pending {
		res.PendingPools = append(res.PendingPools, id)
	}
	slices.Sort(res.PendingPools)
	s.audit(ctx, by, byName, "supply.update", supply.Id, audit.Detail{
		"label": sh.label, "updated": res.Updated, "disabled": res.Disabled,
		"added": res.Added, "pending_pools": len(res.PendingPools)})
	return res, nil
}
