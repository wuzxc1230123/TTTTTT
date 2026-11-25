package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/dto"
	"slices"
	"sort"
)

// Suppliers is the supplier-identity half of the module's user management
// (design doc §4.4): accounts themselves belong to the framework's sys-user;
// what this service does is mark one as a supplier — after checking that
// nothing the account can reach lies outside the workspace — and record
// settlements against one.
type Suppliers struct {
	service.Service
}

// workspaceMenuID is the「供应商工作台」directory the menu seed (P2e) plants;
// the subtree under it is what a supplier's roles may hold.
const workspaceMenuID = 9600

// List answers one page of the caller's suppliers, filtered by account and
// nickname (both fuzzy), with the total count: all of them on data scope 1,
// the ones the caller created otherwise (design doc §4.4's resolver, one
// query for the rows and one for the count).
func (e *Suppliers) List(ctx context.Context, c channels.Caller, q dto.SuppliersGetPageReq, list *[]dto.SupplierView, count *int64) error {
	base := func() *gorm.DB {
		db := e.Orm.Table("sys_user u").
			Joins("JOIN nasub_portal_profile p ON p.user_id = u.user_id")
		if !c.AllData {
			db = db.Where("u.create_by = ?", c.UserID)
		}
		if u := strings.TrimSpace(q.Username); u != "" {
			db = db.Where("u.username LIKE ?", "%"+u+"%")
		}
		if n := strings.TrimSpace(q.NickName); n != "" {
			db = db.Where("u.nick_name LIKE ?", "%"+n+"%")
		}
		return db
	}
	if err := base().Count(count).Error; err != nil {
		return err
	}
	// 时间列直接扫 time.Time 再转 Unix 秒：UNIX_TIMESTAMP/CAST 是 MySQL 专有
	// 写法，会把 service 层的 sqlite 测试基座排除在外。
	var rows []struct {
		UserId     int
		Username   string
		NickName   string
		Status     string
		CreateBy   int
		MadeAt     time.Time
		Channels   int64
		Settlement float64
	}
	if err := base().
		Select("u.user_id AS user_id, u.username, u.nick_name, u.status, u.create_by, " +
			"p.created_at AS made_at, " +
			"(SELECT COUNT(*) FROM nasub_channel ch WHERE ch.owner_user_id = u.user_id) AS channels").
		Order("u.user_id").
		Limit(q.GetPageSize()).
		Offset((q.GetPageIndex() - 1) * q.GetPageSize()).
		Scan(&rows).Error; err != nil {
		return err
	}
	*list = make([]dto.SupplierView, 0, len(rows))
	for _, r := range rows {
		*list = append(*list, dto.SupplierView{
			UserId: r.UserId, Username: r.Username, NickName: r.NickName, Status: r.Status,
			CreateBy: r.CreateBy, MadeAt: r.MadeAt.Unix(), Channels: r.Channels, Settlement: r.Settlement,
		})
	}
	// 已用/已结按行补齐（面额口径，含软删渠道）；待结按折后口径 = Σ各渠道
	// 剩余消耗×当前折扣——与登记结账弹窗的「剩余结款合计」同一个数。
	// 一条聚合查询补齐整页（原来每行三组查询，50 行/页 ≈ 150 条）。
	if len(*list) > 0 {
		ids := make([]int, len(*list))
		for i, r := range *list {
			ids[i] = r.UserId
		}
		sums := usageSumsOf(ctx, e.Orm, ids)
		for i := range *list {
			(*list)[i].Used = sums[(*list)[i].UserId].used
			(*list)[i].Settlement = sums[(*list)[i].UserId].settled
			(*list)[i].Pending = sums[(*list)[i].UserId].pending
		}
	}
	return nil
}

// homeUnitUsd turns home-pool quota into dollars (0 when the unit is unknown
// — then the figures stay 0 rather than lie).
func homeUnitUsd() float64 {
	if pools := runtime.Pools(); pools != nil {
		if home := pools.Home(); home != nil && home.QuotaPerUnit > 0 {
			return 1 / home.QuotaPerUnit
		}
	}
	return 0
}

// usageOf answers one supplier's 已用（美元）on the reconciliation 口径 —
// the snapshot columns whole, soft-deleted channels included — without the
// payment rows: the list page's lighter read.
func usageOf(ctx context.Context, orm *gorm.DB, userID int) (usd float64) {
	var sum float64
	if err := orm.WithContext(ctx).Unscoped().Model(&models.Channel{}).
		Where("owner_user_id = ?", userID).
		Select("COALESCE(SUM(cached_used_quota), 0)").Scan(&sum).Error; err != nil {
		return 0
	}
	return sum * homeUnitUsd()
}

// usageSumsOf answers the list page three money columns for a whole page
// of suppliers in ONE round of queries: usage (sum of snapshot columns per
// owner), settled (sum of watermark bases per owner), pending (sum of each
// channel unsettled increment at its current rate per owner). The per-row
// helpers (usageOf/settledOf/pendingOf) remain for one-off reads.
func usageSumsOf(ctx context.Context, orm *gorm.DB, userIDs []int) map[int]struct{ used, settled, pending float64 } {
	out := make(map[int]struct{ used, settled, pending float64 }, len(userIDs))
	unit := homeUnitUsd()
	// 已用：一条 GROUP BY
	var usedRows []struct {
		Owner int
		Sum   float64
	}
	_ = orm.WithContext(ctx).Unscoped().Model(&models.Channel{}).
		Where("owner_user_id IN ?", userIDs).
		Select("owner_user_id AS owner, COALESCE(SUM(cached_used_quota), 0) AS sum").
		Group("owner_user_id").Scan(&usedRows).Error
	for _, r := range usedRows {
		out[r.Owner] = struct{ used, settled, pending float64 }{used: r.Sum * unit}
	}
	// 已结 + 待结：按渠道逐条（水位的最新覆盖行用相关子查询取，一次拉全页）
	type chRow struct {
		Owner  int
		Quota  float64
		Base   float64
		Rate   float64
	}
	var chRows []chRow
	if err := orm.WithContext(ctx).Raw(
		"SELECT c.owner_user_id AS owner, COALESCE(c.cached_used_quota, 0) AS quota, "+
			"COALESCE((SELECT i.used_quota FROM nasub_settlement_item i JOIN nasub_settlement s ON s.id = i.settlement_id "+
				"WHERE s.user_id = c.owner_user_id AND i.channel_id = c.id AND s.reverses_id = 0 AND s.deleted_at = 0 "+
				"AND EXISTS (SELECT 1 FROM nasub_settlement_item i2 WHERE i2.settlement_id = s.id) AND (COALESCE((SELECT SUM(r.amount_usd) FROM nasub_settlement r WHERE r.reverses_id = s.id), 0) + s.amount_usd) > -0.000000001 "+
				"ORDER BY i.window_end DESC, i.id DESC LIMIT 1), 0) AS base, "+
			"CASE WHEN COALESCE(NULLIF(c.settle_rate, NULL), -1) >= 0 THEN COALESCE(c.settle_rate, 1) ELSE COALESCE(t.settle_rate, 1) END AS rate "+
			"FROM nasub_channel c LEFT JOIN nasub_template t ON t.id = c.template_id "+
			"WHERE c.owner_user_id IN ? AND c.deleted_at = 0", userIDs).Scan(&chRows).Error; err == nil {
		for _, r := range chRows {
			v := out[r.Owner]
			v.settled += r.Base * unit
			face := r.Quota - r.Base
			if face < 0 {
				face = 0
			}
			v.pending += face * r.Rate * unit
			out[r.Owner] = v
		}
	}
	return out
}

// settledOf answers one supplier's 已结（美元）on the settled-consumption
// 口径: the sum of each channel's watermark base — the quota reading its
// newest still-covering settlement froze — in home units. 已结 is therefore
// 已结算覆盖的消耗累计（面额），NOT the payments' money sum. What was
// actually paid stays visible in the payment rows.
func settledOf(ctx context.Context, orm *gorm.DB, userID int) (usd float64) {
	var sum float64
	for _, w := range channelWatermarks(ctx, orm, userID) {
		sum += w.Base
	}
	return sum * homeUnitUsd()
}

// pendingOf answers one supplier's 待结（美元）on the money 口径: the sum of
// each channel's unsettled increment (snapshot − watermark) priced at its
// CURRENT rate — exactly the figure the settle dialog's 剩余结款合计 shows,
// so the list's 待结 and the dialog can never disagree. 已用/已结 stay face
// (usage coverage); 待结 is what is still owed in money terms.
func pendingOf(ctx context.Context, orm *gorm.DB, userID int) (usd float64) {
	ms, err := channels.Mappings(ctx, orm, channels.Filter{UserID: int64(userID)})
	if err != nil {
		return 0
	}
	tplRates := map[int64]float64{}
	if ts, terr := channels.ListTemplates(ctx, orm, false); terr == nil {
		for _, t := range ts {
			tplRates[t.ID] = t.SettleRate
		}
	}
	rates := currentRates(ms, tplRates)
	wm := channelWatermarks(ctx, orm, userID)
	snap := channelSnapshots(ctx, orm, userID)
	var sum float64
	for _, m := range ms {
		face := snap[m.ChannelID].Quota
		if w, ok := wm[m.ChannelID]; ok {
			face -= w.Base
		}
		if face < 0 {
			face = 0 // a site DB reset re-baselines; nothing is owed before zero
		}
		sum += face * rates[m.ChannelID]
	}
	return sum * homeUnitUsd()
}

// ── 快照水位：结算的按渠道面额从这里来 ────────────────────────────
//
// 日志同步下线后，按渠道的结算面额走快照水位：cached_used_quota 是渠道的
// 合并用量计数器（home 配额单位，跨站点换算后只增不减），结算明细把它连同
// 窗口一起冻结。剩余结款 = 当前快照 − 上次冻结读数；快照单调，这个差就是
// 水位以来的增量，与日志窗口口径同构。

// quotaPoint is one observation of a channel's merged usage counter: a
// settlement item's frozen reading, or the live snapshot.
type quotaPoint struct {
	At    int64 // Unix seconds of the reading
	Quota float64
}

// watermark is a channel's newest settlement cover: the window end and the
// counter reading frozen there. Reversed settlements do not cover — their
// window re-opens — but their frozen readings stay valid observations.
type watermark struct {
	End  int64
	Base float64
}

// channelWatermarks answers each channel's watermark from the newest
// settlement item that still covers its channel: a settlement whose
// reversals have netted it to zero no longer covers — its window reopens.
// Partial reversals keep the coverage (conservative: the channel counts as
// settled up to its watermark). A channel never settled has no entry (its
// window starts at zero).
func channelWatermarks(ctx context.Context, orm *gorm.DB, userID int) map[int]watermark {
	var rows []models.SettlementItem
	if err := orm.WithContext(ctx).Raw(`
		SELECT i.* FROM nasub_settlement_item i
		JOIN nasub_settlement s ON s.id = i.settlement_id
		WHERE s.user_id = ? AND s.reverses_id = 0 AND s.deleted_at = 0
		  AND EXISTS (SELECT 1 FROM nasub_settlement_item i2 WHERE i2.settlement_id = s.id)
		  AND (COALESCE((SELECT SUM(r.amount_usd) FROM nasub_settlement r
		                WHERE r.reverses_id = s.id), 0) + s.amount_usd) > -0.000000001
		ORDER BY i.channel_id, i.window_end, i.id`, userID).Scan(&rows).Error; err != nil {
		return map[int]watermark{}
	}
	out := make(map[int]watermark, len(rows))
	for _, r := range rows { // last per channel wins: ordered by window_end, id
		out[r.ChannelId] = watermark{End: r.WindowEnd, Base: r.UsedQuota}
	}
	return out
}

// channelSnapshots answers each owned channel's live counter reading with
// its timestamp (cached_updated_at; a zero timestamp means "no snapshot yet"
// and the channel is priced off zero).
func channelSnapshots(ctx context.Context, orm *gorm.DB, userID int) map[int]quotaPoint {
	type row struct {
		Id    int
		Quota float64
		At    *int64
	}
	var rows []row
	if err := orm.WithContext(ctx).Unscoped().Model(&models.Channel{}).
		Where("owner_user_id = ?", userID).
		Select("id AS id, COALESCE(cached_used_quota, 0) AS quota, cached_updated_at AS at").
		Scan(&rows).Error; err != nil {
		return map[int]quotaPoint{}
	}
	out := make(map[int]quotaPoint, len(rows))
	for _, r := range rows {
		at := int64(0)
		if r.At != nil {
			at = *r.At
		}
		out[r.Id] = quotaPoint{At: at, Quota: r.Quota}
	}
	return out
}

// quotaAt answers the counter's reading as of t: the newest observation at
// or before t. Zero when nothing was observed that early (the channel is
// priced off zero from the beginning).
func quotaAt(points []quotaPoint, t int64) float64 {
	best := 0.0
	for _, p := range points {
		if p.At <= t && p.Quota > best { // monotonic: newest = largest
			best = p.Quota
		}
	}
	return best
}

// observationsOf groups a channel's frozen readings (reversed included — the
// counter did read that) with the live snapshot into one series.
func observationsOf(items []models.SettlementItem, snap quotaPoint) []quotaPoint {
	pts := make([]quotaPoint, 0, len(items)+1)
	for _, it := range items {
		if it.UsedQuota > 0 || it.WindowEnd > 0 {
			pts = append(pts, quotaPoint{At: it.WindowEnd, Quota: it.UsedQuota})
		}
	}
	if snap.Quota > 0 || snap.At > 0 {
		pts = append(pts, snap)
	}
	return pts
}

// currentRates answers the effective settle rate per channel: the channel's
// own override, else its template's, else 1.
func currentRates(ms []channels.Mapping, tplRates map[int64]float64) map[int]float64 {
	rates := make(map[int]float64, len(ms))
	for _, m := range ms {
		rate := 1.0
		if m.TemplateID != nil {
			if r, ok := tplRates[*m.TemplateID]; ok && r > 0 {
				rate = r
			}
		}
		if m.SettleRate != nil && *m.SettleRate > 0 {
			rate = *m.SettleRate
		}
		rates[m.ChannelID] = rate
	}
	return rates
}

// settleLine is one channel's settle-dialog row plus the counter reading it
// was priced at — what RecordSettlement freezes as UsedQuota.
type settleLine struct {
	row      dto.SettlementItemRow
	quotaNow float64
}

// settlementLines prices the given channels (all of ms when ids is empty)
// off the snapshot watermarks: FaceAllUsd = the counter now (当前消耗),
// FaceUsd = the increment since the channel's own watermark (剩余消耗，它的
// 未结部分), PayableUsd = FaceUsd × rate (剩余结款 —— 应付不等于剩余消耗，
// 折扣只乘在未结增量上). Zero-increment channels keep their line so the
// dialog lists ALL channels; the caller decides what to skip.
func settlementLines(ctx context.Context, orm *gorm.DB, userID int64, ids []int, ms []channels.Mapping, tplRates map[int64]float64) ([]settleLine, float64, error) {
	wm := channelWatermarks(ctx, orm, int(userID))
	snap := channelSnapshots(ctx, orm, int(userID))
	rates := currentRates(ms, tplRates)
	unit := homeUnitUsd()
	now := time.Now().Unix()
	tplNames := map[int64]string{}
	if ts, terr := channels.ListTemplates(ctx, orm, false); terr == nil {
		for _, t := range ts {
			tplNames[t.ID] = t.Name
		}
	}
	var pools *connection.Pools
	if runtime.Pools() != nil {
		pools = runtime.Pools()
	}
	out := make([]settleLine, 0, len(ms))
	total := 0.0
	for _, m := range ms {
		if len(ids) > 0 && !slices.Contains(ids, m.ChannelID) {
			continue
		}
		quotaNow := snap[m.ChannelID].Quota
		base := 0.0
		start := int64(0)
		if w, ok := wm[m.ChannelID]; ok {
			base, start = w.Base, w.End
		}
		face := (quotaNow - base) * unit
		if face < 0 {
			face = 0 // a site DB reset re-baselines; the dialog prices from zero
		}
		rate := rates[m.ChannelID]
		var poolId int64
		var poolName string
		if pools != nil && len(m.Placements) > 0 {
			poolId = m.Placements[0].PoolID
			if p := pools.Get(poolId); p != nil {
				poolName = p.Name
			}
		}
		row := dto.SettlementItemRow{ChannelId: m.ChannelID, ChannelName: m.Name,
			PoolId: poolId, PoolName: poolName, FaceUsd: face, FaceAllUsd: quotaNow * unit, Rate: rate,
			PayableUsd: face * rate, WindowStart: start, WindowEnd: now, Watermark: start}
		if m.TemplateID != nil {
			row.TemplateId = *m.TemplateID
			row.TemplateName = tplNames[*m.TemplateID]
		}
		out = append(out, settleLine{row: row, quotaNow: quotaNow})
		total += row.PayableUsd
	}
	sort.Slice(out, func(i, j int) bool { return out[i].row.PayableUsd > out[j].row.PayableUsd })
	return out, total, nil
}

// gateSupplier is the creator-chain gate the per-supplier reads share: the
// account must be a supplier, and a non-allData caller may only read the ones
// they created.
func (e *Suppliers) gateSupplier(ctx context.Context, c channels.Caller, userID int) error {
	var target struct {
		Profile  int64
		CreateBy int
	}
	if err := e.Orm.WithContext(ctx).Raw(`SELECT
		(SELECT COUNT(*) FROM nasub_portal_profile p WHERE p.user_id = ?) AS profile,
		u.create_by FROM sys_user u WHERE u.user_id = ?`, userID, userID).Scan(&target).Error; err != nil {
		return err
	}
	if target.Profile == 0 {
		return ValidationError{errors.New("所选用户不是供应商")}
	}
	if !c.AllData && int64(target.CreateBy) != c.UserID {
		return errors.New("用户不存在") // 404-shaped: nothing about scope is confirmed
	}
	return nil
}

// Statement answers one supplier's period bill: the reconciliation figures
// (used from the channel snapshots, settled from the payment rows), the
// payments whose period falls in [start, end) (reversals included), and each
// channel's usage over that window on the snapshot watermark 口径 — the
// counter reading as of the period end minus the reading as of its start,
// interpolated between frozen settlement points and the live snapshot.
// Channels with no observation that early are priced off zero and named in
// Notes: the bill says so rather than lie.
func (e *Suppliers) Statement(ctx context.Context, c channels.Caller, userID int, start, end int64, out *dto.Statement) error {
	if err := e.gateSupplier(ctx, c, userID); err != nil {
		return err
	}
	var who struct{ Username, NickName string }
	if err := e.Orm.WithContext(ctx).Raw("SELECT username, nick_name AS nick_name FROM sys_user WHERE user_id = ?", userID).Scan(&who).Error; err != nil {
		return err
	}
	out.Username, out.NickName, out.Start, out.End = who.Username, who.NickName, start, end
	var rec dto.OwnSettlements
	if err := reconciliationOf(ctx, e.Orm, int64(userID), &rec); err != nil {
		return err
	}
	out.UsedUsd, out.SettledUsd, out.PendingUsd = rec.UsedUsd, rec.SettledUsd, rec.PendingUsd
	out.LastSettledAt, out.AsOf = rec.LastSettledAt, rec.AsOf

	var pays []models.Settlement
	if err := e.Orm.WithContext(ctx).Where("user_id = ?", userID).
		Where("COALESCE(paid_at, created_at) >= ?", time.Unix(start, 0)).
		Where("COALESCE(paid_at, created_at) < ?", time.Unix(end, 0)).
		Order("id DESC").Limit(1000).Find(&pays).Error; err != nil {
		return err
	}
	out.Payments = make([]dto.StatementPayment, 0, len(pays))
	for _, p := range pays {
		t := p.CreatedAt
		if p.PaidAt != nil {
			t = *p.PaidAt
		}
		out.Payments = append(out.Payments, dto.StatementPayment{Time: t.Format("2006-01-02 15:04"),
			AmountUsd: p.AmountUsd, Note: p.Note, ReversesId: p.ReversesId})
		out.PeriodSettledUsd += p.AmountUsd
	}

	// 期间渠道消耗（快照水位插值口径）。
	ms, err := channels.Mappings(ctx, e.Orm, channels.Filter{UserID: int64(userID), IncludeDeleted: true})
	if err != nil {
		return err
	}
	tplRates := map[int64]float64{}
	if ts, terr := channels.ListTemplates(ctx, e.Orm, false); terr == nil {
		for _, t := range ts {
			tplRates[t.ID] = t.SettleRate
		}
	}
	rates := currentRates(ms, tplRates)
	snap := channelSnapshots(ctx, e.Orm, userID)
	// 每渠道的观测序列：全部冻结读数（含已冲销——计数器确实到过那里）+ 当前快照。
	var items []models.SettlementItem
	if err := e.Orm.WithContext(ctx).Raw(`
		SELECT i.* FROM nasub_settlement_item i
		JOIN nasub_settlement s ON s.id = i.settlement_id
		WHERE s.user_id = ? AND s.deleted_at = 0
		ORDER BY i.channel_id, i.window_end, i.id`, userID).Scan(&items).Error; err != nil {
		return err
	}
	byChannel := map[int][]models.SettlementItem{}
	for _, it := range items {
		byChannel[it.ChannelId] = append(byChannel[it.ChannelId], it)
	}
	unit := homeUnitUsd()
	tNames := tplNames(ctx, e.Orm)
	noBaseline := 0
	out.Channels = []dto.StatementChannel{}
	for _, m := range ms {
		pts := observationsOf(byChannel[m.ChannelID], snap[m.ChannelID])
		face := (quotaAt(pts, end) - quotaAt(pts, start)) * unit
		if face < 0 {
			face = 0
		}
		if face == 0 {
			continue
		}
		if quotaAt(pts, start) == 0 && start > 0 {
			noBaseline++
		}
		rate := rates[m.ChannelID]
		row := dto.StatementChannel{ChannelId: m.ChannelID, Name: m.Name, UsedUsd: face,
			Rate: rate, PayableUsd: face * rate}
		if m.TemplateID != nil {
			row.Template = tNames[*m.TemplateID]
		}
		if len(m.Placements) > 0 {
			if pools := runtime.Pools(); pools != nil {
				if p := pools.Get(m.Placements[0].PoolID); p != nil {
					row.Pool = p.Name
				}
			}
		}
		out.Channels = append(out.Channels, row)
		out.PeriodUsedUsd += face
		out.PeriodPayableUsd += face * rate
	}
	if noBaseline > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf(
			"%d 个渠道在期间起点之前没有用量读数，其期间消耗自 0 起算", noBaseline))
	}
	return nil
}

// tplNames answers the template names in one read for the callers that
// label rows with them.
func tplNames(ctx context.Context, orm *gorm.DB) map[int64]string {
	out := map[int64]string{}
	if ts, terr := channels.ListTemplates(ctx, orm, false); terr == nil {
		for _, t := range ts {
			out[t.ID] = t.Name
		}
	}
	return out
}

// SettleItems answers the settle dialog's per-channel rows: FaceAllUsd =
// 当前消耗（快照计数器）, FaceUsd = 自该渠道上次结账水位以来的增量（其
// 未结部分）, PayableUsd = Face × 折扣。Filtered by name/pool/template and
// paged; every channel gets a line (zero increments too, so the dialog
// lists ALL channels).
func (e *Suppliers) SettleItems(ctx context.Context, c channels.Caller, userID int, q dto.SettleItemsReq, out *dto.SettleItemsResp) error {
	if err := e.gateSupplier(ctx, c, userID); err != nil {
		return err
	}
	ms, err := channels.Mappings(ctx, e.Orm, channels.Filter{UserID: int64(userID), IncludeDeleted: true})
	if err != nil {
		return err
	}
	tplRates := map[int64]float64{}
	if ts, terr := channels.ListTemplates(ctx, e.Orm, false); terr == nil {
		for _, t := range ts {
			tplRates[t.ID] = t.SettleRate
		}
	}
	lines, _, err := settlementLines(ctx, e.Orm, int64(userID), nil, ms, tplRates)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(q.Name)
	filtered := make([]dto.SettlementItemRow, 0, len(lines))
	for _, l := range lines {
		if name != "" && !strings.Contains(l.row.ChannelName, name) {
			continue
		}
		if q.PoolId > 0 && l.row.PoolId != q.PoolId {
			continue
		}
		if q.TemplateId > 0 && l.row.TemplateId != q.TemplateId {
			continue
		}
		out.FaceTotal += l.row.FaceUsd
		out.PayableTotal += l.row.PayableUsd
		filtered = append(filtered, l.row)
	}
	out.Count = len(filtered)
	out.PageIndex, out.PageSize = q.GetPageIndex(), q.GetPageSize()
	from := (q.GetPageIndex() - 1) * q.GetPageSize()
	if from > len(filtered) {
		from = len(filtered)
	}
	to := from + q.GetPageSize()
	if to > len(filtered) {
		to = len(filtered)
	}
	out.Channels = filtered[from:to]
	return nil
}

// ErrWorkspaceTree says the workspace directory is not there to check
// against, so nothing can be marked a supplier until it is planted.
var ErrWorkspaceTree = errors.New("供应商工作台菜单尚未配置，无法设为供应商")

// workspaceSubtree is every menu id at or under the workspace directory,
// empty when the directory does not exist (yet).
func (e *Suppliers) workspaceSubtree() (map[int]bool, error) {
	var dir int64
	if err := e.Orm.Table("sys_menu").Where("menu_id = ?", workspaceMenuID).
		Where("menu_type = 'M'").Count(&dir).Error; err != nil {
		return nil, err
	}
	if dir == 0 {
		return nil, ErrWorkspaceTree
	}
	// sys_menu.paths holds the materialized path ("/0/9600/..."), so one
	// LIKE over it walks the subtree without recursion.
	var ids []int
	if err := e.Orm.Table("sys_menu").
		Where("menu_id = ? OR paths LIKE ?", workspaceMenuID, fmt.Sprintf("/0/%d/%%", workspaceMenuID)).
		Pluck("menu_id", &ids).Error; err != nil {
		return nil, err
	}
	out := make(map[int]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

// roleMenus is the set of menus the account's role holds.
func (e *Suppliers) roleMenus(userID int) (map[int]bool, error) {
	var ids []int
	err := e.Orm.Raw(`
		SELECT rm.menu_id FROM sys_role_menu rm
		JOIN sys_user u ON u.role_id = rm.role_id
		WHERE u.user_id = ?`, userID).Scan(&ids).Error
	out := make(map[int]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}

// MakeSupplier marks the account a supplier (A4's one action). The structural
// check first: every menu the account's role holds must lie inside the
// workspace subtree — a role that reaches the backend cannot be worn by a
// supplier, whatever configured it (design doc §4.4 rule 2; the guard is the
// backstop, this is the gate).
func (e *Suppliers) MakeSupplier(ctx context.Context, id int, by int, byName string) error {
	tree, err := e.workspaceSubtree()
	if err != nil {
		return err
	}
	var account struct {
		N  int64
		Ex int64
	}
	if err := e.Orm.Raw(`SELECT
		(SELECT COUNT(*) FROM nasub_portal_profile p WHERE p.user_id = ?) AS n,
		(SELECT COUNT(*) FROM sys_user u WHERE u.user_id = ?) AS ex`, id, id).Scan(&account).Error; err != nil {
		return err
	}
	if account.Ex == 0 {
		return ValidationError{errors.New("用户不存在")}
	}
	if account.N > 0 {
		return ValidationError{errors.New("该用户已是供应商")}
	}
	held, err := e.roleMenus(id)
	if err != nil {
		return err
	}
	var outside []int
	for menuID := range held {
		if !tree[menuID] {
			outside = append(outside, menuID)
		}
	}
	if len(outside) > 0 {
		_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName,
			Action: "user.supplier_role_mismatch", Target: "user", TargetID: fmt.Sprint(id),
			Success: false, Detail: audit.Detail{"menus": outside}})
		return ValidationError{fmt.Errorf("该账号的角色含 %d 个工作台之外的菜单，先调整角色再设为供应商", len(outside))}
	}
	if err := e.Orm.WithContext(ctx).Create(&models.PortalProfile{UserId: id, CreatedAt: time.Now()}).Error; err != nil {
		return err
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "user.supplier",
		Target: "user", TargetID: fmt.Sprint(id), Success: true, Detail: nil})
	return nil
}

// CreateSupplier creates the account itself and marks it a supplier in one
// step: a sys_user wearing the workspace role (so the structural check
// MakeSupplier enforces holds by construction) plus its portal profile. What
// used to be two steps over in sys-user (A4) becomes one form here.
func (e *Suppliers) CreateSupplier(ctx context.Context, req dto.SupplierCreateReq, by int, byName string) (int, error) {
	username := strings.TrimSpace(req.Username)
	nickName := strings.TrimSpace(req.NickName)
	switch {
	case len(username) < 3 || len(username) > 64:
		return 0, ValidationError{errors.New("用户名须为 3–64 个字符")}
	case len(req.Password) < 6 || len(req.Password) > 128:
		return 0, ValidationError{errors.New("密码须为 6–128 个字符")}
	case nickName == "" || len([]rune(nickName)) > 128:
		return 0, ValidationError{errors.New("昵称必填且不超过 128 个字符")}
	}
	var taken int64
	if err := e.Orm.Table("sys_user").Where("username = ?", username).Count(&taken).Error; err != nil {
		return 0, err
	}
	if taken > 0 {
		return 0, ValidationError{errors.New("用户名已存在")}
	}
	var role struct {
		ID    int
		Extra int64
	}
	// the workspace role the menu seed plants; its id is not a constant
	if err := e.Orm.Raw(`SELECT role_id AS id,
		(SELECT COUNT(*) FROM sys_role_menu rm WHERE rm.role_id = sys_role.role_id) AS extra
		FROM sys_role WHERE role_key = 'nasub_portal'`).Scan(&role).Error; err != nil {
		return 0, err
	}
	if role.ID == 0 {
		return 0, ValidationError{errors.New("供应商角色未配置，请先执行菜单初始化")}
	}
	if role.Extra == 0 {
		return 0, ValidationError{errors.New("供应商角色还没有任何菜单授权，请先配置")}
	}
	id := 0
	err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		u := adminmodels.SysUser{
			Username: username, Password: req.Password, NickName: nickName,
			RoleId: role.ID, Status: "2",
		}
		u.CreateBy = by
		if err := tx.Create(&u).Error; err != nil {
			return err
		}
		if err := tx.Create(&models.PortalProfile{UserId: u.UserId, CreatedAt: time.Now()}).Error; err != nil {
			return err
		}
		id = u.UserId
		return nil
	})
	if err != nil {
		return 0, err
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "user.create_supplier",
		Target: "user", TargetID: fmt.Sprint(id), Success: true,
		Detail: audit.Detail{"username": username, "role_id": role.ID}})
	return id, nil
}

// UnmakeSupplier drops the mark (A3's precondition): only an account with no
// channel of its own — soft-deleted ones included, their records still
// reconcile — and no settlement may stop being a supplier.
func (e *Suppliers) UnmakeSupplier(ctx context.Context, id int, by int, byName string) error {
	var account struct {
		Profile    int64
		Channels   int64
		Settlement int64
	}
	if err := e.Orm.Raw(`SELECT
		(SELECT COUNT(*) FROM nasub_portal_profile p WHERE p.user_id = ?) AS profile,
		(SELECT COUNT(*) FROM nasub_channel ch WHERE ch.owner_user_id = ?) AS channels,
		(SELECT COUNT(*) FROM nasub_settlement s WHERE s.user_id = ?) AS settlement`, id, id, id).
		Scan(&account).Error; err != nil {
		return err
	}
	if account.Profile == 0 {
		return ValidationError{errors.New("该用户不是供应商")}
	}
	switch {
	case account.Channels > 0:
		return ValidationError{errors.New("该供应商名下还有渠道（含已删除的），不能取消供应商身份")}
	case account.Settlement > 0:
		return ValidationError{errors.New("该供应商已有结账记录，不能取消供应商身份")}
	}
	if err := e.Orm.WithContext(ctx).Delete(&models.PortalProfile{}, "user_id = ?", id).Error; err != nil {
		return err
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "user.unsupplier",
		Target: "user", TargetID: fmt.Sprint(id), Success: true, Detail: nil})
	return nil
}

// RecordSettlement appends one payment against a supplier of the caller's
// chain: append-only, no update or delete path exists (design doc §4.2).
// AmountUsd is THAT payment's amount (增量口径) — 已结 reads as the rows' SUM,
// so a correction is another row, never a rewrite. A reversal row (ReversesId
// > 0) undoes an earlier row: its amount is negative, the target must be a
// normal row of the same supplier, and the reversals may never take the
// original below zero.
func (e *Suppliers) RecordSettlement(ctx context.Context, c channels.Caller, req dto.SettlementReq, by int, byName string) error {
	if req.AmountUsd > 1e12 || req.AmountUsd < -1e12 {
		return ValidationError{errors.New("金额须在 -10^12 至 10^12 之间")}
	}
	if len([]rune(strings.TrimSpace(req.Note))) > 200 {
		return ValidationError{errors.New("备注不超过 200 个字符")}
	}
	if req.ReversesId == 0 && req.AmountUsd < 0 {
		return ValidationError{errors.New("金额须为非负数（负数仅用于冲销已有记录）")}
	}
	// 结算期间：可补记过去，不可预记未来（宽一天时钟差）
	var paidAt *time.Time
	if req.PaidAt > 0 {
		t := time.Unix(req.PaidAt, 0)
		if t.After(time.Now().Add(24 * time.Hour)) {
			return ValidationError{errors.New("结算期间不能晚于当前时间")}
		}
		paidAt = &t
	}
	var target struct {
		Profile  int64
		CreateBy int
	}
	if err := e.Orm.Raw(`SELECT
		(SELECT COUNT(*) FROM nasub_portal_profile p WHERE p.user_id = ?) AS profile,
		u.create_by FROM sys_user u WHERE u.user_id = ?`, req.Id, req.Id).Scan(&target).Error; err != nil {
		return err
	}
	if target.Profile == 0 {
		return ValidationError{errors.New("所选用户不是供应商")}
	}
	if !c.AllData && int64(target.CreateBy) != c.UserID {
		return errors.New("用户不存在") // 404-shaped: nothing about scope is confirmed
	}
	// 冲销：目标是同供应商的普通行，且已冲销额 + 本次不得超过原额
	if req.ReversesId > 0 {
		if req.AmountUsd >= 0 {
			return ValidationError{errors.New("冲销金额须为负数")}
		}
		var orig models.Settlement
		if err := e.Orm.WithContext(ctx).First(&orig, "id = ?", req.ReversesId).Error; err != nil {
			return ValidationError{errors.New("被冲销的记录不存在")}
		}
		if orig.UserId != req.Id {
			return ValidationError{errors.New("被冲销的记录不属于该供应商")}
		}
		if orig.ReversesId != 0 {
			return ValidationError{errors.New("冲销记录不能再被冲销，请冲销原记录")}
		}
		var reversed float64
		if err := e.Orm.WithContext(ctx).Model(&models.Settlement{}).
			Where("reverses_id = ?", req.ReversesId).
			Select("COALESCE(SUM(amount_usd), 0)").Scan(&reversed).Error; err != nil {
			return err
		}
		// 全额冲销必须精确可行：req 的金额经 JSON 浮点、remaining 经 DECIMAL
		// 读回，两条路径的同一十进制值可能差一个 ulp，严格 > 会把全额冲销误判
		// 为超额。容差 1e-9 美元（远小于任何记账单位）只吸收表示误差。
		if remaining := orig.AmountUsd + reversed; -req.AmountUsd > remaining+1e-9 {
			return ValidationError{fmt.Errorf("冲销金额超过原记录可冲销余额（剩 %.2f）", remaining)}
		}
	}
	var row models.Settlement
	err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 并发结账串行化：锁住该供应商的用户行，两个管理员同时登记时
		// 水位只被读一次，不会重复冻结同一段增量。SQLite（测试基座）无
		// FOR UPDATE，单写连接天然串行。
		if tx.Dialector.Name() != "sqlite" {
			var locked int
			if rerr := tx.Raw("SELECT user_id FROM sys_user WHERE user_id = ? FOR UPDATE", req.Id).Scan(&locked).Error; rerr != nil {
				return rerr
			}
		}
		// 渠道明细在事务内计算（与弹窗预览共用 settlementLines 一条定价
		// 路径）：按快照水位冻结，永不更新。旧版在事务外读水位，并发
		// 登记会读到相同基数、重复冻结同一段增量。
		var lines []settleLine
		if len(req.ChannelIds) > 0 {
			ms, merr := channels.Mappings(ctx, tx, channels.Filter{UserID: int64(req.Id), IncludeDeleted: true})
			if merr != nil {
				return merr
			}
			tplRates := map[int64]float64{}
			if ts, terr := channels.ListTemplates(ctx, tx, false); terr == nil {
				for _, t := range ts {
					tplRates[t.ID] = t.SettleRate
				}
			}
			all, _, lerr := settlementLines(ctx, tx, int64(req.Id), req.ChannelIds, ms, tplRates)
			if lerr != nil {
				return lerr
			}
			for _, l := range all {
				if l.row.FaceUsd > 0 {
					lines = append(lines, l)
				}
			}
			if len(lines) == 0 {
				return ValidationError{errors.New("勾选的渠道自上次结账以来没有增量，无明细可记录")}
			}
		}
		row = models.Settlement{UserId: req.Id, AmountUsd: req.AmountUsd, Note: strings.TrimSpace(req.Note), PaidAt: paidAt, ReversesId: req.ReversesId}
		row.CreateBy = by
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		for i := range lines {
			it := models.SettlementItem{SettlementId: row.Id, ChannelId: lines[i].row.ChannelId,
				ChannelName: lines[i].row.ChannelName, TemplateName: lines[i].row.TemplateName,
				PoolName: lines[i].row.PoolName, FaceUsd: lines[i].row.FaceUsd, Rate: lines[i].row.Rate,
				PayableUsd: lines[i].row.PayableUsd, WindowStart: lines[i].row.WindowStart,
				WindowEnd: lines[i].row.WindowEnd, UsedQuota: lines[i].quotaNow}
			it.CreateBy = by
			if err := tx.Create(&it).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "settlement.create",
		Target: "settlement", TargetID: fmt.Sprint(row.Id), Success: true,
		Detail: audit.Detail{"user_id": req.Id, "amount_usd": req.AmountUsd, "paid_at": req.PaidAt,
			"reverses_id": req.ReversesId, "channels": req.ChannelIds}})
	return nil
}

// ListSettlements answers one page of a supplier's payments, newest first,
// filtered by an optional [start, end) window in Unix seconds (the dialog's
// date filter).

// itemsBySettlement loads the frozen lines of the given settlements, grouped
// by settlement id — the payment list's expandable trail.
func itemsBySettlement(ctx context.Context, orm *gorm.DB, ids []int) map[int][]dto.SettlementItemRow {
	out := map[int][]dto.SettlementItemRow{}
	if len(ids) == 0 {
		return out
	}
	var rows []models.SettlementItem
	if err := orm.WithContext(ctx).Where("settlement_id IN ?", ids).Order("id").Find(&rows).Error; err != nil {
		return out
	}
	for _, it := range rows {
		out[it.SettlementId] = append(out[it.SettlementId], dto.SettlementItemRow{ChannelId: it.ChannelId,
			ChannelName: it.ChannelName, TemplateName: it.TemplateName, PoolName: it.PoolName,
			FaceUsd: it.FaceUsd, Rate: it.Rate, PayableUsd: it.PayableUsd,
			WindowStart: it.WindowStart, WindowEnd: it.WindowEnd})
	}
	return out
}

func (e *Suppliers) ListSettlements(ctx context.Context, c channels.Caller, userID int, q dto.SettlementsGetPageReq, list *[]dto.SettlementRow, count *int64) (sumUsd float64, err error) {
	var target struct {
		Profile  int64
		CreateBy int
	}
	if err := e.Orm.Raw(`SELECT
		(SELECT COUNT(*) FROM nasub_portal_profile p WHERE p.user_id = ?) AS profile,
		u.create_by FROM sys_user u WHERE u.user_id = ?`, userID, userID).Scan(&target).Error; err != nil {
		return 0, err
	}
	if target.Profile == 0 {
		return 0, errors.New("所选用户不是供应商")
	}
	if !c.AllData && int64(target.CreateBy) != c.UserID {
		return 0, errors.New("用户不存在")
	}
	base := func() *gorm.DB {
		db := e.Orm.WithContext(ctx).Where("user_id = ?", userID)
		// 期间过滤读 COALESCE(paid_at, created_at)：补记的款落回它自己的期间
		if q.Start > 0 {
			db = db.Where("COALESCE(paid_at, created_at) >= ?", time.Unix(q.Start, 0))
		}
		if q.End > 0 {
			db = db.Where("COALESCE(paid_at, created_at) < ?", time.Unix(q.End, 0))
		}
		return db
	}
	if err := base().Model(&models.Settlement{}).Count(count).Error; err != nil {
		return 0, err
	}
	// 窗口净额合计（全部筛选行，含冲销）：弹窗合计条
	if err := base().Model(&models.Settlement{}).
		Select("COALESCE(SUM(amount_usd), 0)").Scan(&sumUsd).Error; err != nil {
		return 0, err
	}
	var rows []models.Settlement
	if err := base().Order("id DESC").
		Limit(q.GetPageSize()).
		Offset((q.GetPageIndex() - 1) * q.GetPageSize()).
		Find(&rows).Error; err != nil {
		return 0, err
	}
	revs := reversalSums(ctx, e.Orm, int64(userID))
	items := itemsBySettlement(ctx, e.Orm, settlementIds(rows))
	*list = make([]dto.SettlementRow, len(rows))
	for i, p := range rows {
		var paidAt *int64
		if p.PaidAt != nil {
			t := p.PaidAt.Unix()
			paidAt = &t
		}
		(*list)[i] = dto.SettlementRow{Id: p.Id, AmountUsd: p.AmountUsd, Note: p.Note,
			PaidAt: paidAt, ReversesId: p.ReversesId, Reversed: revs[p.Id], CreatedAt: p.CreatedAt.Unix(),
			Items: items[p.Id]}
	}
	return sumUsd, nil
}

// settlementIds extracts the row ids of a page — the item loader's IN list.
func settlementIds(rows []models.Settlement) []int {
	ids := make([]int, len(rows))
	for i, r := range rows {
		ids[i] = r.Id
	}
	return ids
}

// ListAllSettlements answers one page of the settlements across every
// supplier the caller may see (all of them on data scope 1, only ones they
// created otherwise), filtered by account/nickname fuzz and a [start, end)
// window in Unix seconds, newest first. A supplier caller gets exactly their
// own rows -- the workspace's simplified view of the same page.
// supplier the caller may see (all of them on data scope 1, only ones they
// created otherwise), filtered by account/nickname fuzz and a [start, end)
// window in Unix seconds, newest first. A supplier caller gets exactly their
// own rows -- the workspace's simplified view of the same page. sumUsd is
// the window's net total (all filtered rows, reversals deducted).
func (e *Suppliers) ListAllSettlements(ctx context.Context, c channels.Caller, q dto.SettlementsAllGetPageReq, list *[]dto.SettlementAllRow, count *int64) (sumUsd float64, err error) {
	base := func() *gorm.DB {
		db := e.Orm.Table("nasub_settlement s").
			Joins("JOIN sys_user u ON u.user_id = s.user_id")
		if c.Supplier {
			db = db.Where("s.user_id = ?", c.UserID)
		} else if !c.AllData {
			db = db.Where("s.create_by = ?", c.UserID)
		}
		if !c.Supplier {
			if u := strings.TrimSpace(q.Username); u != "" {
				db = db.Where("u.username LIKE ?", "%"+u+"%")
			}
			if n := strings.TrimSpace(q.NickName); n != "" {
				db = db.Where("u.nick_name LIKE ?", "%"+n+"%")
			}
		}
		if q.Start > 0 {
			db = db.Where("COALESCE(s.paid_at, s.created_at) >= ?", time.Unix(q.Start, 0))
		}
		if q.End > 0 {
			db = db.Where("COALESCE(s.paid_at, s.created_at) < ?", time.Unix(q.End, 0))
		}
		return db
	}
	if err = base().Count(count).Error; err != nil {
		return
	}
	// 时间列扫 time.Time 再转 Unix 秒：UNIX_TIMESTAMP/CAST 为 MySQL 专有（见 List）。
	var rows []struct {
		Id         int
		UserId     int
		Username   string
		NickName   string
		AmountUsd  float64
		Note       string
		ReversesId int
		Reversed   float64
		CreatedAt  time.Time
		By         string
		MadeAt     time.Time
	}
	if err = base().
		Select("s.id, s.user_id, u.username, u.nick_name, s.amount_usd, s.note, s.reverses_id, " +
			// reversed：该行已被冲销的额度（正数；冲销行为负，取反即抵扣额）。
			// 净额 = amount − reversed，原行自身带标记，避免 +X 与 -X 被当两笔加总
			"(SELECT COALESCE(-SUM(s2.amount_usd), 0) FROM nasub_settlement s2 WHERE s2.reverses_id = s.id) AS reversed, " +
			"s.created_at AS created_at, " +
			"COALESCE((SELECT su.username FROM sys_user su WHERE su.user_id = s.create_by), '') AS `by`, " +
			// made_at 为期间口径：补记的款显示它自己的期间时间
			"COALESCE(s.paid_at, s.created_at) AS made_at").
		Order("s.id DESC").
		Limit(q.GetPageSize()).
		Offset((q.GetPageIndex() - 1) * q.GetPageSize()).
		Scan(&rows).Error; err != nil {
		return
	}
	*list = make([]dto.SettlementAllRow, 0, len(rows))
	ids := make([]int, len(rows))
	for i, r := range rows {
		ids[i] = r.Id
		*list = append(*list, dto.SettlementAllRow{
			Id: r.Id, UserId: r.UserId, Username: r.Username, NickName: r.NickName,
			AmountUsd: r.AmountUsd, Note: r.Note, ReversesId: r.ReversesId, Reversed: r.Reversed,
			CreatedAt: r.CreatedAt.Unix(), By: r.By, MadeAt: r.MadeAt.Unix(),
		})
	}
	items := itemsBySettlement(ctx, e.Orm, ids)
	for i := range *list {
		(*list)[i].Items = items[(*list)[i].Id]
	}
	// 窗口净额合计（全部筛选内行，非仅本页）：对账页的合计条
	err = base().Select("COALESCE(SUM(s.amount_usd), 0)").Scan(&sumUsd).Error
	return
}
