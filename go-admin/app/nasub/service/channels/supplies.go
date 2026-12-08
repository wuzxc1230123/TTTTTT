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

	"go-admin/app/nasub/dbx"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/accounts"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/funds"
	"go-admin/app/nasub/service/syncinfra"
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
	Status         int             `json:"status"` // 批次状态：1 启用 / 2 停用（人工开关是 want 级联入口；同步链路按子渠道实况自动校准）
	KeyCount       int             `json:"key_count"`
	Channels       int64           `json:"channels"`
	// StatusCounts 是子表渠道按状态的计数（不含软删——状态只对在册渠道有
	// 意义，明细弹窗的行也不含软删）：键为渠道状态 1 启用 / 2 停用 /
	// 3 自动禁用，明细弹窗汇总条的「状态统计」读它。汇总失败时留 nil，
	// 前端退化不显示（列表不能因一个统计列挂掉）。
	StatusCounts map[int]int64 `json:"status_counts,omitempty"`
	Used         float64       `json:"used"`
	Settled      float64       `json:"settlement"`
	Pending      float64       `json:"pending"`
	// SyncErrors 是子表渠道的同步问题汇总（见 SupplySyncError）：每渠道一条，
	// 按 supplySyncErrorCap 封顶，SyncErrorCount 是未封顶总数（前端标签计数
	// 读它）。汇总失败留 nil——列表不能因一个统计列挂掉（与 StatusCounts 同
	// 哲学）。
	SyncErrors     []SupplySyncError `json:"sync_errors,omitempty"`
	SyncErrorCount int               `json:"sync_error_count,omitempty"`
	CreatedAt      int64             `json:"created_time"`
	Owner          *OwnerView        `json:"owner,omitempty"`
}

// supplySyncErrorCap 是一批次 sync_errors 列表的条数封顶：大事故（整批密钥
// 全失败）不该把一个主表行打成巨型 JSON；超出部分只进计数。
const supplySyncErrorCap = 20

// ResubmitKeyHint 是创建失败投放的处置提示（系统自己的文案，不是站点原话）：
// 方案 B 不存密钥，创建类投放 worker 接手时无钥可用，只能以本提示收场——
// 该做什么（重新上号）与谁能做（密钥在供应商手里）是同一批人，所以它不受
// 站点原话的供应商防线限制，sync_errors 对供应商下发。pusher 的创建失败路径
// 写投放 last_error 时引用同一常量，两处文案不漂移。
// 提示只写走得通的路：工作台没有删除入口，「修改渠道」对创建失败的投放也
// 推不出去（没有任何站点持有这条渠道，见 unreachable）——旧文案指的两条路
// 都是死路。
const ResubmitKeyHint = "系统不保存密钥，该渠道当时未能推送到站点，无法补推；请用同一把密钥重新上号，或联系管理员处理"

// StaleKeyHint 是「换密钥没送到」的处置提示（同样是我们自己的文案，对供应商
// 照发）：站点当时不可达，方案 B 又不存密钥，新密钥就再也补不上去——处置只
// 有重新提交一条；换钥若因泄露，旧密钥在这些站点上一直有效，所以这条要
// 盖过别的提示。
const StaleKeyHint = "新密钥没有送到这些站点：系统不保存密钥，无法事后补推，站点恢复后请重新提交密钥。若因泄露换钥，旧密钥在这些站点上仍然有效"

// The hints supplySyncErrors sends, by name — what a page translates by.
const (
	hintResubmitKey = "resubmit_key"
	hintStaleKey    = "stale_key"
)

// SupplySyncError 是一条子表渠道的同步问题（主表「同步错误」列的数据源），
// 与同步链路直接关联：推送状态机未收敛（push_state/error，投放行的
// state/last_error/脏标志）、同步缓存回填的上架状态（publication = 远端
// supplier_publication 原样）与自动禁用（auto_disabled/reason = 快照状态 3
// 与远端 status_reason）、仍在跑旧密钥的投放（stale_keys）。一渠道一条，
// 四项全无问题的渠道不产出条目。
type SupplySyncError struct {
	ChannelID int    `json:"channel_id"`
	Name      string `json:"name"`
	// PushState 是投放状态机的粗粒度态（pushStateOfPlacements 口径，只会是
	// failed/pushing/partial）：done（全站点已建）与 gone（无投放行）不算问题。
	PushState string `json:"push_state,omitempty"`
	// Error 是投放的最后失败报错（站点原话）。供应商不下发——与
	// placementsView 的 Error 同一条防线。
	Error string `json:"error,omitempty"`
	// Hint 是我们自己的处置提示（创建失败 = 密钥未落库，须重新提交；换钥未
	// 送达 = 旧钥仍在站点生效）：见 ResubmitKeyHint / StaleKeyHint，HintCode
	// 是它的名字（页面按名字翻译）。供应商可见——防线只拦站点原话，不拦
	// 我们教人怎么做。
	Hint     string `json:"hint,omitempty"`
	HintCode string `json:"hint_code,omitempty"`
	// Publication 是远端上架状态原样（supplier_publication 的值，state ≠
	// published 才带）：config_invalid（上架配置不完整）等的文案映射在
	// 前端渠道状态列已有，这里原样透传复用。
	Publication json.RawMessage `json:"publication,omitempty"`
	// AutoDisabled 标记站点自动禁用（快照状态 3）；Reason 是远端回填的
	// status_reason（上游报错原话，已可读）。
	AutoDisabled bool   `json:"auto_disabled,omitempty"`
	Reason       string `json:"reason,omitempty"`
	// StaleKeys 是仍在跑上一把密钥的站点数（投放的 key_stale_at：带新密钥
	// 的修改那天这个站点不可达，新钥没送到，而密钥不落库、worker 的补推
	// 又不带密钥，事后补不上去），StaleKeysSince 是其中最早一条被留下的
	// 时刻（Unix 秒）。单列出来：它是唯一同时是安全敞口、且不会自愈的
	// 同步问题。StaleStopped 是其中已被恢复轮停投的站点数（方案决策点 D3C）。
	StaleKeys      int   `json:"stale_keys,omitempty"`
	StaleKeysSince int64 `json:"stale_keys_since,omitempty"`
	StaleStopped   int   `json:"stale_stopped,omitempty"`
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
		db := inSupplyScope(orm.WithContext(ctx).Model(&models.Supply{}), scope, "")
		if label := strings.TrimSpace(q.Label); label != "" {
			db = db.Where("label LIKE ? ESCAPE '\\'", "%"+EscapeLike(label)+"%")
		}
		if q.Type > 0 {
			db = db.Where("type = ?", q.Type)
		}
		if q.Status > 0 {
			db = db.Where("status = ?", q.Status)
		}
		// 管理员：总代按家族取（自己+名下子供应商），其余按本人；供应商
		// 已过 coversUser，按本人。与 scope 的 AND 交集即最终可见集。
		db = narrowToOwner(ctx, orm, db, q.UserID, c.Supplier, "owner_user_id")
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
	page := dbx.PageScopeOpt(build().Order("id DESC"), q.PageIndex, q.PageSize)
	var rows []models.Supply
	if err := page.Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	ids := make([]int, len(rows))
	ownerIDs := make([]int64, 0, 2*len(rows)) // 归属与管理员的名字，一次读
	for i, sp := range rows {
		ids[i] = sp.Id
		ownerIDs = append(ownerIDs, int64(sp.OwnerUserId), int64(sp.AdminId))
	}
	used, counts, err := supplyAggregates(ctx, orm, ids)
	if err != nil {
		// 汇总失败该行金额按 0 展示并留痕（列表不能因一个统计列挂掉），
		// 与 usage summary 的 stale 同一哲学。
		logf("supply aggregates: %v", err)
	}
	statusCounts, err := supplyStatusCounts(ctx, orm, ids)
	if err != nil {
		logf("supply status counts: %v", err)
	}
	syncErrors, syncErrCounts, err := supplySyncErrors(ctx, orm, ids, c.Supplier)
	if err != nil {
		logf("supply sync errors: %v", err)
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
	names := accounts.Names(ctx, orm, ownerIDs)
	pools := runtime.Pools()
	settled := supplySettled(ctx, orm, ids)
	out := make([]SupplyRow, len(rows))
	for i, sp := range rows {
		usedUsd := funds.QuotaToUSD(pools, used[sp.Id])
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
			StatusCounts: statusCounts[sp.Id],
			SyncErrors:   syncErrors[sp.Id], SyncErrorCount: syncErrCounts[sp.Id],
			Used: usedUsd, Settled: settled[sp.Id], Pending: pending,
			CreatedAt: sp.CreatedAt.Unix(),
			Owner: &OwnerView{UserID: int64(sp.OwnerUserId), Username: names[int64(sp.OwnerUserId)],
				AdminID: int64(sp.AdminId), AdminUsername: names[int64(sp.AdminId)]}}
	}
	return out, count, nil
}

// supplyStatusCounts answers each supply's 子表渠道按状态计数（不含软删，
// 与明细弹窗的行同一口径——状态只对在册渠道有意义），one grouped read.
// 渠道没有裸 status 列：按实际展示状态数（快照优先，意向兜底）——
// cached_status 是 worker 刷盘的合并快照（1 启用 / 2 停用 / 3 自动禁用，
// 至多落后一个刷新轮，与金额列的 cached_used_quota 同口径），从未被读过
// （NULL/0）的渠道退回 want_status 意图。
func supplyStatusCounts(ctx context.Context, orm *gorm.DB, supplyIDs []int) (map[int]map[int]int64, error) {
	out := map[int]map[int]int64{}
	var rows []struct {
		SupplyID int
		Status   int
		N        int64
	}
	if err := orm.WithContext(ctx).Model(&models.Channel{}).
		Select("supply_id, COALESCE(NULLIF(cached_status, 0), want_status) AS status, COUNT(*) AS n").
		Where("supply_id IN ? AND deleted_at = 0", supplyIDs).
		Group("supply_id, status").Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		if out[r.SupplyID] == nil {
			out[r.SupplyID] = map[int]int64{}
		}
		out[r.SupplyID][r.Status] = r.N
	}
	return out, nil
}

// supplySyncErrors answers each supply's 子表渠道同步问题 (soft-deleted
// channels and placements left out), one entry per channel that has one:
// the push state machine off done/gone (pushStateOfPlacements), the remote
// publication off published (cached_publication as it stands, the lead site
// first — the rule merged injects by), the snapshot status 3 (auto-disabled
// by the site), and placements still running the previous key (keys_dirty).
// supplier=true strips the sites' own error text — the same line
// placementsView's Error holds. The answer is each supply's entries (capped
// at supplySyncErrorCap) and each supply's uncapped total.
func supplySyncErrors(ctx context.Context, orm *gorm.DB, supplyIDs []int, supplier bool) (map[int][]SupplySyncError, map[int]int, error) {
	out, counts := map[int][]SupplySyncError{}, map[int]int{}
	if len(supplyIDs) == 0 {
		return out, counts, nil
	}
	bySupply, err := supplyFolds(ctx, orm, supplyIDs)
	if err != nil {
		return nil, nil, err
	}
	reasonOf, err := autoDisableReasons(ctx, orm, bySupply)
	if err != nil {
		return nil, nil, err
	}
	for supplyID, byCh := range bySupply {
		issues := supplyIssuesOf(byCh, reasonOf, supplier)
		if len(issues) == 0 {
			continue
		}
		counts[supplyID] = len(issues)
		out[supplyID] = issues[:min(len(issues), supplySyncErrorCap)]
	}
	return out, counts, nil
}

// supplyFold is one channel folded out of its placement rows.
type supplyFold struct {
	name         string
	effStatus    int // shown status: the snapshot first, the intent as the fallback
	placements   []models.ChannelPlacement
	publication  string
	staleKeys    int   // placements the last key rotation did not reach
	staleSince   int64 // when the oldest of them was left behind; 0 = none
	staleStopped int   // of those, the ones the recovery round stopped (D3C)
}

// supplyFolds reads each supply's channels with their placements — one lean
// join read, no state_json (the remote row is far too fat) — and folds the
// rows per channel: the placements as minimal rows (pushStateOfPlacements
// reads only these columns), the shown status (the same rule
// supplyStatusCounts uses: snapshot first, intent as the fallback), the
// first non-empty publication (the read is ordered by seq, pool_id, so the
// lead site's), and the placements a key rotation left behind.
func supplyFolds(ctx context.Context, orm *gorm.DB, supplyIDs []int) (map[int]map[int]*supplyFold, error) {
	var rows []struct {
		SupplyID        int
		ChannelID       int
		Name            string
		WantStatus      int
		CachedStatus    *int
		PoolID          int64
		State           string
		LastError       string
		StatusDirty     bool
		ConfigDirty     bool
		KeysDirty       bool
		Publication     string // p.cached_publication: {"supplier_publication":…}
		HasRow          int    // p.state_json IS NOT NULL: the site still has the channel
		StateAt         int64  // p.state_at (0 = not read yet)
		KeyStaleAt      int64  // p.key_stale_at
		KeyStaleStopped int64  // p.key_stale_stopped (D3C)
	}
	if err := orm.WithContext(ctx).Table("nasub_channel c").
		Select("c.supply_id AS supply_id, c.id AS channel_id, c.name AS name, c.want_status AS want_status, "+
			"c.cached_status AS cached_status, p.pool_id AS pool_id, p.state AS state, p.last_error AS last_error, "+
			"p.status_dirty AS status_dirty, p.config_dirty AS config_dirty, p.keys_dirty AS keys_dirty, "+
			"p.cached_publication AS publication, (p.state_json IS NOT NULL) AS has_row, "+
			"p.state_at AS state_at, p.key_stale_at AS key_stale_at, "+
			"p.key_stale_stopped AS key_stale_stopped").
		Joins("LEFT JOIN nasub_channel_placement p ON p.channel_id = c.id AND p.deleted_at = 0").
		Where("c.supply_id IN ? AND c.deleted_at = 0", supplyIDs).
		Order("c.supply_id, c.id, p.seq, p.pool_id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	bySupply := map[int]map[int]*supplyFold{}
	for _, r := range rows {
		byCh := bySupply[r.SupplyID]
		if byCh == nil {
			byCh = map[int]*supplyFold{}
			bySupply[r.SupplyID] = byCh
		}
		f := byCh[r.ChannelID]
		if f == nil {
			eff := r.WantStatus
			if r.CachedStatus != nil && *r.CachedStatus != 0 {
				eff = *r.CachedStatus
			}
			f = &supplyFold{name: r.Name, effStatus: eff}
			byCh[r.ChannelID] = f
		}
		if r.State != "" || r.PoolID != 0 { // LEFT JOIN 未命中行：渠道仍在，无投放
			f.placements = append(f.placements, models.ChannelPlacement{State: r.State,
				StatusDirty: r.StatusDirty, ConfigDirty: r.ConfigDirty, KeysDirty: r.KeysDirty,
				LastError: r.LastError})
			if staleKeyLeft(r.State, r.HasRow != 0, r.StateAt, r.KeyStaleAt) {
				f.staleKeys++
				if r.KeyStaleStopped > 0 {
					f.staleStopped++
				}
				if f.staleSince == 0 || r.KeyStaleAt < f.staleSince {
					f.staleSince = r.KeyStaleAt
				}
			}
		}
		if f.publication == "" && r.Publication != "" {
			f.publication = r.Publication
		}
	}
	return bySupply, nil
}

// autoDisableReasons reads, for every auto-disabled channel of the folds, the
// site's reason out of its cached state_json — one pointed read for all of
// them; with several placements the first that parses wins.
func autoDisableReasons(ctx context.Context, orm *gorm.DB, bySupply map[int]map[int]*supplyFold) (map[int]string, error) {
	reasonOf := map[int]string{}
	var autoIDs []int
	for _, byCh := range bySupply {
		for chID, f := range byCh {
			if f.effStatus == 3 {
				autoIDs = append(autoIDs, chID)
			}
		}
	}
	if len(autoIDs) == 0 {
		return reasonOf, nil
	}
	var srows []struct {
		ChannelID int
		StateJson string // string 直扫：RawMessage 在 jsonv2 下不接 TEXT 列
	}
	if err := orm.WithContext(ctx).Model(&models.ChannelPlacement{}).
		Select("channel_id, state_json").Where("channel_id IN ? AND deleted_at = 0", autoIDs).
		Order("channel_id, seq, pool_id").Scan(&srows).Error; err != nil {
		return nil, err
	}
	for _, sr := range srows { // 多站点缓存任取第一份能解析出原因的
		if reasonOf[sr.ChannelID] != "" {
			continue
		}
		var row struct {
			OtherInfo string `json:"other_info"`
		}
		if json.Unmarshal([]byte(sr.StateJson), &row) != nil {
			continue
		}
		var oi struct {
			StatusReason string `json:"status_reason"`
		}
		if json.Unmarshal([]byte(row.OtherInfo), &oi) != nil {
			continue
		}
		reasonOf[sr.ChannelID] = oi.StatusReason
	}
	return reasonOf, nil
}

// supplyIssuesOf assembles one supply's entries, in channel id order: only
// channels with a problem produce one. A failed create carries the resubmit
// hint — our own text, sent to suppliers too, since resubmitting the key is
// exactly their part to play. Placements still on the previous key are
// counted and carry the stale-key hint over any other (it is the one sync
// problem that is also an exposure). Error stays admin-only.
func supplyIssuesOf(byCh map[int]*supplyFold, reasonOf map[int]string, supplier bool) []SupplySyncError {
	chIDs := make([]int, 0, len(byCh))
	for chID := range byCh {
		chIDs = append(chIDs, chID)
	}
	slices.Sort(chIDs)
	var issues []SupplySyncError
	for _, chID := range chIDs {
		f := byCh[chID]
		issue := SupplySyncError{ChannelID: chID, Name: f.name}
		if push := pushStateOfPlacements(f.placements); push != "done" && push != "gone" {
			issue.PushState = push
			if slices.ContainsFunc(f.placements, func(p models.ChannelPlacement) bool { return p.State == "failed" }) {
				issue.Hint, issue.HintCode = ResubmitKeyHint, hintResubmitKey
			}
			if !supplier { // 站点报错原文不下发供应商
				for _, p := range f.placements {
					if p.LastError != "" {
						issue.Error = p.LastError
						break
					}
				}
			}
		}
		issue.Publication = unpublishedOf(f.publication)
		if f.effStatus == 3 {
			issue.AutoDisabled = true
			issue.Reason = reasonOf[chID]
		}
		if issue.StaleKeys = f.staleKeys; issue.StaleKeys > 0 {
			issue.StaleKeysSince, issue.Hint, issue.HintCode = f.staleSince, StaleKeyHint, hintStaleKey
			issue.StaleStopped = f.staleStopped
		}
		if issue.PushState == "" && len(issue.Publication) == 0 && !issue.AutoDisabled && issue.StaleKeys == 0 {
			continue // 四项全无问题：不产出条目
		}
		issues = append(issues, issue)
	}
	return issues
}

// staleKeyLeft is staleKeyCond over one placement's columns: hasRow is the
// site's cached row being there, stateAt when it was read (0 = never).
func staleKeyLeft(state string, hasRow bool, stateAt, keyStaleAt int64) bool {
	return keyStaleAt > 0 && state == "created" && (hasRow || stateAt == 0)
}

// staleKeysOf sums up a channel's placements a key rotation left behind: how
// many, and since when the oldest of them was left (Unix seconds; 0 = none).
func staleKeysOf(ps []models.ChannelPlacement) (n int, since int64, stopped int) {
	for _, p := range ps {
		hasRow := len(p.StateJson) > 0 && string(p.StateJson) != "null" // cached(): 无行 = 站点已删
		if !staleKeyLeft(p.State, hasRow, p.StateAt, p.KeyStaleAt) {
			continue
		}
		n++
		if p.KeyStaleStopped > 0 {
			stopped++
		}
		if since == 0 || p.KeyStaleAt < since {
			since = p.KeyStaleAt
		}
	}
	return n, since, stopped
}

// unpublishedOf answers the publication's supplier_publication object as it
// stands while its state is set and not published; nil otherwise.
func unpublishedOf(publication string) json.RawMessage {
	if publication == "" {
		return nil
	}
	var wrap struct {
		Publication json.RawMessage `json:"supplier_publication"`
	}
	if json.Unmarshal([]byte(publication), &wrap) != nil || len(wrap.Publication) == 0 {
		return nil
	}
	var peek struct {
		State string `json:"state"`
	}
	if json.Unmarshal(wrap.Publication, &peek) != nil || peek.State == "" || peek.State == "published" {
		return nil
	}
	return wrap.Publication
}

// SetSupplyStatus 批次级启停（人工意图入口）：主表先行（CommitSupplyStatus
// 同事务级联子表 want_status 与投放脏标志），推送随后由 worker 收敛——批次
// 含几十条渠道时逐个内联推送会把请求拖成串行站点 IO，异步收敛才是 CAP 的
// 正确用法（单渠道 SetStatus 保留 fast path，是它的规模不同）。批次行随后
// 也会被同步链路按子渠道实况自动校准（SyncSupplyStatuses：全关→2、有一条
// want=1 的启用→1），人工开关仍以 want 级联表达意图。返回受影响渠道数。
func (s Service) SetSupplyStatus(ctx context.Context, c Caller, supplyID, status int, by int, byName string) (int, error) {
	if status != 1 && status != 2 {
		return 0, errf(http.StatusBadRequest, "status 只能为 1 或 2")
	}
	orm := runtime.Orm()
	// 可见范围与列表同尺：批次行按 owner/admin 划定，越界即 404（不确认存在性）
	q := inSupplyScope(orm.WithContext(ctx).Model(&models.Supply{}).Where("id = ?", supplyID), c.Scope(), "")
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

// SyncSupplyStatuses 按子渠道实况自动回写批次主表状态——同步链路的派生步，
// 与 SetSupplyStatus 的人工意图互补：站点自动禁用（快照 3）、带外改动、采纳
// 站点这类「实况赢了」的变化落进快照后，批次行在这里跟上。它只覆盖同步链路
// 读到的渠道；已定型（快照超 BillWatchWindow）不再补读的停用/消失渠道由
// SyncAllSupplyStatuses 的周期兜底接手。判定基准与渠道列表同口径
// （remoteStatusExpr：快照优先、意图兜底，2/3 都算「关」），两个方向非对称，
// 各有一把护栏：
//   - 全关（批次下有渠道且合并状态全为关）→ 批次 2，但**投递未收口不判**：
//     批次下任一渠道还有未送达/在途的推送（placement 脏标志或 pending/pushing
//     态）时，旧快照的「关」可能是人工启用收敛在途的残影——此刻翻转会把人工
//     启用打回去（站点宕机时永远翻不回来）。failed 不算在途：创建失败是终态
//     （方案 B 无钥可重试），永远不会把启用送达——「远端已删/创建失败」批次
//     的全关实况（快照已被 DemoteGoneStatuses 降成停用）由此能落成停用；事后
//     若真推成功，on_intent 规则把批次翻回来。护栏让停用方向也和启用方向一样
//     「意图先行、实况收口后才认」：站点自动禁用/带外改动发生在上次投递之后
//     （投放干净），护栏不挡。
//   - 有一条「启用」且 want=1 → 批次 1。want=1 是人工停批次的护栏——收敛
//     完成前未刷新渠道的旧快照仍是「启用」，没有这把尺子过渡窗内会把人工
//     停用翻回去；而自动禁用的恢复路径（站点重开、单渠道重开）want 从未
//     变过，护栏不挡。「启用」全来自 want=2 渠道的带外改动时不回写：那是
//     失联页该裁决的冲突，不是状态派生的输入。
//
// 只改主表行本身——CommitSupplyStatus 的 want 级联绝不走，否则会把带外实况
// 反向放大成全量补推。WHERE 带状态比较让同值重复执行成为 no-op，影响行数
// 1 才写审计（并发轮由此天然去重），操作人记 system（audit 包的 worker 约定）。
// 空批次（无未删渠道）不判：没有渠道就没有「实况」。best-effort：失败只记
// 日志，下一轮刷新自然重试。
func SyncSupplyStatuses(ctx context.Context, orm *gorm.DB, supplyIDs []int) {
	if orm == nil || len(supplyIDs) == 0 {
		return
	}
	ids := make([]int, 0, len(supplyIDs))
	for _, id := range supplyIDs {
		if id > 0 && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return
	}
	syncSupplyStatusRollup(ctx, orm, ` AND s.id IN (?)`, []any{ids})
}

// SyncAllSupplyStatuses 是批次状态派生的周期兜底：与 SyncSupplyStatuses 同一
// 套派生规则，但不挑批次——全量对一遍。必须有它，因为派生的常规入口
// （applyRows）只覆盖同步链路**读到**的渠道，而已定型的停用/消失渠道被
// StaleDisabledIDs 刻意挡在补读之外（快照落地满 BillWatchWindow 即不再重读，
// 免得对死渠道空转）：这类批次——子渠道全关正是一例——若只靠链路派生，
// 批次行会永远停在旧状态。查询只碰本库两张表，无站点 IO；幂等（同值
// no-op），best-effort，失败等下一轮。worker 的兜底轮按分钟级调用。
func SyncAllSupplyStatuses(ctx context.Context, orm *gorm.DB) {
	if orm == nil {
		return
	}
	syncSupplyStatusRollup(ctx, orm, ``, nil)
}

// createdCarrying 是「一个已建投放的站点上还有这条渠道」的判据，p 是投放
// 别名（嵌在别的查询里时换一个，免得与外层的撞）：缓存行在（state_json
// 非空），或刚推完还没读过（state_at=0）。读过之后 state_json 落空 = 点读
// 确认站点已无此行。
func createdCarrying(p string) string {
	return `(` + p + `.state = 'created' AND (` + p + `.state_json IS NOT NULL OR COALESCE(` + p + `.state_at, 0) = 0))`
}

var createdCarryingCond = createdCarrying("p")

// livePlacementCond 是「一个投放仍承载着渠道」的判据（p = 投放别名）：
// 在途创建（pending/pushing）、已建且站点还有行（createdCarryingCond）、
// 带未落地的改动（脏标志）。已建但点读确认站点已
// 无此行（读过之后 state_json 落空）与创建失败（方案 B 不存密钥，重试无钥
// 可用，终态——ResubmitKeyHint 的口径）都不承载任何东西：渠道在这些站点
// 上已不存在。停泊放弃（abandoned=1）的投放其脏标志是"与站点不一致"的
// 历史事实而非在途投递——不排除它，一个停泊渠道就永远撑住「仍承载」，
// 批次状态与快照双双卡死（模型层 Abandoned 注释）。
//
// abandoned 读 COALESCE：1807600 是裸补列，迁移前就有的投放行在库里是 NULL
// 而非 0（Go 结构体扫描读成 false，SQL 的 `= 0` 却判假）；1807700 已把存量
// 归零，这里再兜一层——承载判据判错的代价是快照被误降级。
var livePlacementCond = `(p.state IN ('pending', 'pushing')
	OR ` + createdCarryingCond + `
	OR ((p.status_dirty = 1 OR p.config_dirty = 1 OR p.keys_dirty = 1) AND ` + notAbandonedCond + `))`

// notAbandonedCond：投放没被补推放弃（NULL 读作未放弃，见 livePlacementCond）。
const notAbandonedCond = `COALESCE(p.abandoned, 0) = 0`

// staleKeyCond 是「一个投放仍在跑渠道上一把密钥」的判据（p = 投放别名，
// staleKeyLeft 是它的 Go 面）：带换钥未送达的标记（key_stale_at），且站点
// 上还有这条渠道。创建失败、或点读确认已被站点删除的投放不再承载任何
// 密钥——渠道没了，旧钥随之失效，不算敞口。
var staleKeyCond = `(p.key_stale_at > 0 AND ` + createdCarryingCond + `)`

// DemoteGoneStatuses 把「幽灵启用」的渠道快照按实况降为停用：渠道的远端
// 归属全部落空（有投放，但没有任何一个投放仍承载渠道——站点已删或创建
// 失败）而快照语义还读「启用」（cached=1，或 cached 从未落过回退 want=1）
// 时，把快照写成 2。快照不降，明细汇总条、已启用筛选与批次状态派生就都
// 被死渠道撑住——批次永远翻不回停用，这正是「本地在册、远端已删」批次
// 自动禁用的第一半；第二半是 syncSupplyStatusRollup 的在途守卫不再把
// failed 当在途。
//
// 与 WriteSnapshots 的 0-保留不冲突：0-保留防的是「轻量读没带 status」误杀
// 启用渠道，这里动手的恰恰是有「站点已无行」明确事实的渠道——确认缺席与
// 创建失败都是终态，事后渠道真被重建/重推成功时，recache/快照轮会把实况
// 写回来。无投放行的老渠道不判（没有站点归属可言）；pending/pushing/脏
// 投放、未读的 created 投放（刚推完）都算仍在承载，不动。
//
// 只写渠道快照两列，不动 want——意图仍是人工的领地，失联页的对账与裁决
// 照常（远端已删的渠道以 remote_expr ≠ want 进失联页）。幂等（同值
// no-op），best-effort，失败等下一轮。随批次状态兜底轮分钟级调用。fence 是
// 写者的围栏租约：降级写者迟到时这一轮整条放弃，下一轮自然重来（nil = 无
// 租约的调用方，同旧行为）。
func DemoteGoneStatuses(ctx context.Context, orm *gorm.DB, fence *syncinfra.LeaseGuard) {
	if orm == nil {
		return
	}
	run := func(db *gorm.DB) error {
		return db.Exec(`UPDATE nasub_channel
			SET cached_status = 2, cached_updated_at = ?
			WHERE deleted_at = 0
			  AND (CASE WHEN COALESCE(cached_status, 0) = 0 THEN want_status
				WHEN cached_status IN (2, 3) THEN 2
				ELSE cached_status END) = 1
			  AND EXISTS (SELECT 1 FROM nasub_channel_placement p
				WHERE p.channel_id = nasub_channel.id AND p.deleted_at = 0)
			  AND NOT EXISTS (SELECT 1 FROM nasub_channel_placement p
				WHERE p.channel_id = nasub_channel.id AND p.deleted_at = 0 AND `+livePlacementCond+`)`,
			time.Now().Unix()).Error
	}
	// 目标表只有 nasub_channel；子查询只碰投放表，MySQL 的 1093 不沾边。
	// CASE 与 remoteStatusExpr 同尺（快照优先、意图兜底），只是 UPDATE 目标
	// 表的列在两种方言下都得裸写（带别名 sqlite 不认）。
	var err error
	if fence == nil {
		err = run(orm.WithContext(ctx))
	} else {
		err = orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			// 续约是事务的第一条语句：围栏丢失即整条不落。
			if !fence.FenceOn(ctx, tx) {
				return syncinfra.ErrLeaseLost
			}
			return run(tx)
		})
	}
	if err != nil && !errors.Is(err, syncinfra.ErrLeaseLost) {
		logf("demote gone statuses: %v", err)
	}
}

// syncSupplyStatusRollup 跑派生 SQL 并落地翻转；extra 是追加在批次过滤后的
// WHERE 片段（IN 命中或空=全量），args 是它的绑定参数。两处调用共用同一份
// 判定与审计，规则漂移只可能发生在这一处。
func syncSupplyStatusRollup(ctx context.Context, orm *gorm.DB, extra string, args []any) {
	var rows []struct {
		SupplyID  int
		CurStatus int
		Total     int64
		OnCnt     int64
		OnIntent  int64
		Inflight  int64
	}
	// LEFT JOIN 让无渠道的批次也回行（total=0 跳过）；GROUP BY 带上 s.status
	// 过 ONLY_FULL_GROUP_BY。合并状态沿用 remoteStatusExpr（别名同为 c）；
	// inflight 是投递收口判据，EXISTS 走 placement 的 channel_id 主键前缀
	// 索引。failed 不算在途：创建失败是终态（方案 B 无钥可重试），它永远
	// 不会把人工启用送达——挡在守卫外，「远端已删/创建失败」批次的全关实况
	// 才能落成停用（DemoteGoneStatuses 已把这类渠道的快照降成 2；万一事后
	// 真推成功了，on_intent 规则自然把批次翻回来，翻转是自愈的）。
	q := `SELECT s.id AS supply_id, s.status AS cur_status,
		COUNT(c.id) AS total,
		COALESCE(SUM(CASE WHEN (` + remoteStatusExpr + `) = 1 THEN 1 ELSE 0 END), 0) AS on_cnt,
		COALESCE(SUM(CASE WHEN (` + remoteStatusExpr + `) = 1 AND c.want_status = 1 THEN 1 ELSE 0 END), 0) AS on_intent,
		COALESCE(MAX(CASE WHEN EXISTS (SELECT 1 FROM nasub_channel_placement p
			WHERE p.channel_id = c.id AND p.deleted_at = 0
			  AND ((p.status_dirty = 1 AND ` + notAbandonedCond + `) OR p.state IN ('pending', 'pushing')))
			THEN 1 ELSE 0 END), 0) AS inflight
		FROM nasub_supply s
		LEFT JOIN nasub_channel c ON c.supply_id = s.id AND c.deleted_at = 0
		WHERE s.deleted_at = 0` + extra + `
		GROUP BY s.id, s.status`
	if err := orm.WithContext(ctx).Raw(q, args...).Scan(&rows).Error; err != nil {
		logf("supply auto status: read rollup: %v", err)
		return
	}
	for _, r := range rows {
		if r.Total == 0 || (r.OnCnt > 0 && r.OnIntent == 0) {
			continue
		}
		target := 2
		if r.OnIntent > 0 {
			target = 1
		}
		if target == r.CurStatus {
			continue
		}
		if target == 2 && r.Inflight > 0 {
			continue // 投递未收口：旧快照的「关」可能是人工启用在途的残影
		}
		db := orm.WithContext(ctx).Exec(`UPDATE nasub_supply SET status = ?, updated_at = CURRENT_TIMESTAMP
			WHERE id = ? AND status <> ?`, target, r.SupplyID, target)
		if db.Error != nil {
			logf("supply auto status: write %d: %v", r.SupplyID, db.Error)
			continue
		}
		if db.RowsAffected == 0 {
			continue // 输给了并发的人工/自动写入：同值 no-op，不重复归因
		}
		if err := audit.Write(ctx, orm, audit.Record{ActorName: "system", Action: "supply.auto_status",
			Target: "channel", TargetID: itoa(r.SupplyID), Success: true,
			Detail: audit.Detail{"from": r.CurStatus, "to": target, "on": r.OnCnt, "total": r.Total}}); err != nil {
			logf("supply auto status: audit %d: %v", r.SupplyID, err)
		}
	}
}

// LostChannel is one 渠道 whose 批次意图与子表/远端状态未收敛：主表 status、
// 渠道 want_status、远端实际（快照）三者任两者不一致，推送尚未送达
// （脏标志/在途/失败），或换钥未送达（仍有站点跑着上一把密钥）。「失联
// 渠道」页的数据源。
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
	// 失联来源（来源列）：push_pending=我方推送未送达；external=站点带外
	// 改动（附操作人/动作/时间）；auto_disabled=站点自动禁用（上游测试
	// 失败）；batch_diverged=批次与渠道意图分歧（如单渠道启停）；key_stale=
	// 换钥未送达（仍在跑上一把密钥的站点在）；unknown=无审计归因的站点或
	// 翻回等。
	LostSource   string `json:"lost_source"`
	ExternalBy   string `json:"external_by,omitempty"`
	ExternalWhat string `json:"external_what,omitempty"`
	ExternalAt   int64  `json:"external_at,omitempty"`
	// StaleKeys 是仍在跑上一把密钥的站点数，StaleKeysSince 是其中最早一条
	// 被留下的时刻（Unix 秒）——换钥未送达不会自愈（补推不带密钥），来源列
	// 的胶囊读它；处置是重新提交密钥（StaleKeyHint）。StaleStopped 是其中
	// 已被恢复轮停投的站点数（方案决策点 D3C）。
	StaleKeys      int   `json:"stale_keys,omitempty"`
	StaleKeysSince int64 `json:"stale_keys_since,omitempty"`
	StaleStopped   int   `json:"stale_stopped,omitempty"`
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
// 失败的投放，或仍有站点跑着上一把密钥（它不会自愈：补推不带密钥，只有
// 重新提交才收得了口）。%s 是主表状态列的引用——逐渠道对账（LostChannels，
// 主表别名 s）传 "s.status"；批次过滤（ListSupplies 的 EXISTS，外层表不带
// 别名）传 "nasub_supply.status"。逐渠道用（LostChannels 的 JOIN）与
// 批次 EXISTS（ListSupplies.LostOnly）共用同一把尺子。
//
// 整体必须带括号：EXISTS 里它与 `c.supply_id = … AND c.deleted_at = 0` 用
// AND 相连，裸的 OR 优先级低于 AND，分支会逃出渠道关联行——库内任何一处
// 漂移都会把所有批次判成失联（ListSupplies.LostOnly 曾经的真 bug）。
var lostChannelCond = `(%s <> c.want_status
	OR (` + remoteStatusExpr + `) <> c.want_status
	OR EXISTS (SELECT 1 FROM nasub_channel_placement p
		WHERE p.channel_id = c.id AND p.deleted_at = 0
		  AND (` + staleKeyCond + `
		    OR p.status_dirty = 1 OR p.config_dirty = 1 OR p.keys_dirty = 1
		    OR p.state IN ('pending', 'pushing', 'failed'))))`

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
	base := inSupplyScope(orm.WithContext(ctx).Table("nasub_supply s").
		Where("s.deleted_at = 0"), c.Scope(), "s")
	// 中间行：updated_at 扫 time.Time 再转 Unix——UNIX_TIMESTAMP/CAST 这类
	// 方言函数会让 sqlite 单测失聪，时间换算留在 Go 侧。
	type lostRow struct {
		ChannelID    int
		Name         string
		Label        string
		WantStatus   int
		RemoteStatus int
		CachedStatus *int // 原始快照：3 = 站点自动禁用（来源列要区分于人工停用）
		UpdatedAt    time.Time
		SupplyID     int
		SupplyLabel  string
		SupplyStatus int
	}
	var rawRows []lostRow
	if err := base.
		Select(`c.id AS channel_id, c.name AS name, c.label AS label, c.want_status AS want_status,
			` + remoteStatusExpr + ` AS remote_status, c.cached_status AS cached_status,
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
	cachedOf := make([]*int, len(rawRows)) // 原始快照随行携带，来源推导在投放明细循环里做
	for i, r := range rawRows {
		rows[i] = LostChannel{ChannelID: r.ChannelID, Name: r.Name, Label: r.Label,
			WantStatus: r.WantStatus, RemoteStatus: r.RemoteStatus,
			SupplyID: r.SupplyID, SupplyLabel: r.SupplyLabel, SupplyStatus: r.SupplyStatus,
			UpdatedTime: r.UpdatedAt.Unix()}
		cachedOf[i] = r.CachedStatus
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
		rows[i].StaleKeys, rows[i].StaleKeysSince, rows[i].StaleStopped = staleKeysOf(pl)
		rows[i].LostSource, rows[i].ExternalBy, rows[i].ExternalWhat, rows[i].ExternalAt =
			lostSourceOf(pl, cachedOf[i], rows[i].SupplyStatus, rows[i].WantStatus)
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

// lostSourceOf 推导一条失联行的「来源」列，判据按优先级取第一个命中：
// 我方推送未送达（推送态非 done）→ 站点带外改动（投放上有外部归因）→
// 站点自动禁用（原始快照 = 3）→ 批次意图分歧（主表 ≠ 渠道 want，如单渠道
// 启停的合法分叉）→ 换钥未送达（其余全收敛，只剩仍在跑旧钥的站点）→
// 来源不明（无审计归因的站点、翻回等）。返回操作人/动作/时间供来源列展示。
// 换钥未送达排在既有判据之后：它只接住原本会落到「来源不明」的行，已有
// 来源的行分类不变（站点数与时刻另由 StaleKeys 随行下发，胶囊不靠来源）。
func lostSourceOf(ps []models.ChannelPlacement, cachedRaw *int, supplyStatus, wantStatus int) (source, by, what string, at int64) {
	switch pushStateOfPlacements(ps) {
	case "failed", "pushing", "partial":
		return "push_pending", "", "", 0
	}
	// "gone"（无投放行）不是推送问题，继续走归因判据。
	var newest models.ChannelPlacement
	for _, p := range ps {
		if p.ExternalNote == "" {
			continue
		}
		if newest.ExternalNote == "" || externalNoteAt(p.ExternalNote) > externalNoteAt(newest.ExternalNote) {
			newest = p
		}
	}
	if newest.ExternalNote != "" {
		actor, action, ts := parseExternalNote(newest.ExternalNote)
		if actor != "" {
			return "external", actor, action, ts
		}
	}
	if cachedRaw != nil && *cachedRaw == 3 {
		return "auto_disabled", "", "", 0
	}
	if supplyStatus != wantStatus {
		return "batch_diverged", "", "", 0
	}
	if n, _, _ := staleKeysOf(ps); n > 0 {
		return "key_stale", "", "", 0
	}
	return "unknown", "", "", 0
}

// parseExternalNote/externalNoteAt read the attribution JSON the audit poll
// wrote ({"actor","action","at"}); a malformed note reads as empty — a lost
// attribution degrades the row to 来源不明, never an error.
func parseExternalNote(note string) (actor, action string, at int64) {
	var m struct {
		Actor  string `json:"actor"`
		Action string `json:"action"`
		At     int64  `json:"at"`
	}
	if err := json.Unmarshal([]byte(note), &m); err != nil {
		return "", "", 0
	}
	return m.Actor, m.Action, m.At
}

func externalNoteAt(note string) int64 {
	_, _, at := parseExternalNote(note)
	return at
}

// adoptTarget 把快照实值归一成可落库的 want（1/2）：3（站点自动禁用）就是
// 站点在说「关」，落成 2。快照缺失（nil 或 0=未探测）不可采纳——没有事实
// 可采纳，宁可拒绝也不猜。
func adoptTarget(cached *int) (int, bool) {
	if cached == nil {
		return 0, false
	}
	switch *cached {
	case 1, 2:
		return *cached, true
	case 3:
		return 2, true
	}
	return 0, false
}

// AdoptRemote 采纳站点现状（失联渠道页「以站点为准」）：渠道 want_status
// 改为远端快照的实际状态，状态旗与外部归因一并撤下——站点现状成为新意图，
// worker 不会再把它改回去。快照不可读（从未探测）时拒绝：没有事实可采纳。
// 快照 3（站点自动禁用）归一化为 2：want 的语义只有 1/2，自动禁用就是站点
// 在说「关」——不归一化的话自动禁用的渠道永远无法被采纳，只能 reassert
// （把站点刚判死的渠道重新推开，回头又被禁）。采纳后按子渠道实况校准批次
// 主表（SyncSupplyStatuses）：逐渠道采纳到与批次意图一致时，batch_diverged
// 的失联行随之消掉，对账页回到「一切正常应为空」。
func (s Service) AdoptRemote(ctx context.Context, c Caller, channelID int, by int, byName string) error {
	orm := runtime.Orm()
	t, err := s.operable(ctx, orm, c, channelID)
	if err != nil {
		return err
	}
	var row models.Channel
	if err := orm.WithContext(ctx).Select("id", "cached_status").First(&row, "id = ?", t.m.ChannelID).Error; err != nil {
		return err
	}
	target, ok := adoptTarget(row.CachedStatus)
	if !ok {
		return errf(http.StatusConflict, "站点状态尚不可读（无快照），无法采纳")
	}
	if err := AdoptRemoteStatus(withoutCancel(ctx), orm, t.m.ChannelID, target); err != nil {
		return err
	}
	SyncSupplyStatuses(withoutCancel(ctx), orm, []int{t.m.SupplyID})
	s.audit(ctx, by, byName, "channel.adopt_remote", t.m.ChannelID, audit.Detail{"to": target})
	return nil
}

// ReassertStatus 以本系统为准（失联渠道页）：want 不动，把已建投放重新置
// 脏并立即唤醒，worker 把站点拉回意图。
func (s Service) ReassertStatus(ctx context.Context, c Caller, channelID int, by int, byName string) error {
	orm := runtime.Orm()
	t, err := s.operable(ctx, orm, c, channelID)
	if err != nil {
		return err
	}
	if err := ReassertWantStatus(withoutCancel(ctx), orm, t.m.ChannelID); err != nil {
		return err
	}
	s.audit(ctx, by, byName, "channel.reassert", t.m.ChannelID, audit.Detail{})
	return nil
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
