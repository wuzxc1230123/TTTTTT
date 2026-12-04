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
	"go-admin/app/nasub/service/dto"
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

// ── 供应商家族：层级与结算归属 ─────────────────────────────────────
//
// 供应商分三级（models.Level*）：管理员创建供应商与总代，总代在工作台
// 创建子供应商——子供应商的 sys_user.create_by 即其总代，所有权链的那
// 一列在这里兼任父子链。结算归属：管理员只与供应商/总代结算，子供应商
// 的用量归结到其总代——结账行仍记在总代名下、明细仍按渠道冻结水位，
// 变的只是读取口径（水位找谁名下的结账行）。

// profileLevelOf answers the account's portal tier: 0 when it is not a
// supplier at all, otherwise 1/2/3 (legacy rows read as plain suppliers).
func profileLevelOf(ctx context.Context, orm *gorm.DB, userID int64) int {
	var lvl int
	if err := orm.WithContext(ctx).Raw(`SELECT COALESCE(p.level, ?) FROM nasub_portal_profile p
		WHERE p.user_id = ?`, models.LevelSupplier, userID).Scan(&lvl).Error; err != nil {
		return 0
	}
	return lvl
}

// settleOwnerOf answers whose settlement rows carry this account's
// watermarks: the master agent for a sub-supplier (its usage is settled
// through the family), the account itself otherwise.
func settleOwnerOf(ctx context.Context, orm *gorm.DB, userID int64) int64 {
	var row struct {
		Level    int
		CreateBy int
	}
	if err := orm.WithContext(ctx).Raw(`SELECT COALESCE(p.level, ?) AS level, COALESCE(u.create_by, 0) AS create_by
		FROM sys_user u LEFT JOIN nasub_portal_profile p ON p.user_id = u.user_id
		WHERE u.user_id = ?`, models.LevelSupplier, userID).Scan(&row).Error; err != nil {
		return userID
	}
	if row.Level == models.LevelSub && row.CreateBy > 0 {
		return int64(row.CreateBy)
	}
	return userID
}

// familyUserIDs answers the account plus its sub-suppliers: one supplier's
// channels, or a master agent's whole family. Sub-suppliers are the tier-3
// profiles whose sys_user.create_by is the account.
func familyUserIDs(ctx context.Context, orm *gorm.DB, userID int64) []int64 {
	out := []int64{userID}
	var ids []int
	if err := orm.WithContext(ctx).Raw(`SELECT u.user_id FROM sys_user u
		JOIN nasub_portal_profile p ON p.user_id = u.user_id
		WHERE p.level = ? AND u.create_by = ?`, models.LevelSub, userID).Scan(&ids).Error; err != nil {
		return out
	}
	for _, id := range ids {
		out = append(out, int64(id))
	}
	return out
}

// ProfileLevel answers the account's supplier tier for the apis layer's
// caller construction (0 = not a supplier).
func ProfileLevel(ctx context.Context, orm *gorm.DB, userID int64) int {
	return profileLevelOf(ctx, orm, userID)
}

// FamilyOf answers the account's family owner set for the apis layer (a
// master agent's = itself plus its sub-suppliers; otherwise [self]).
func FamilyOf(ctx context.Context, orm *gorm.DB, userID int64) []int64 {
	return familyUserIDs(ctx, orm, userID)
}

// familyChildrenOf answers, for each master agent among userIDs, the user ids
// of their sub-suppliers — the admin list's family rollup reads this once per
// page instead of once per row.
func familyChildrenOf(ctx context.Context, orm *gorm.DB, userIDs []int) map[int][]int {
	out := make(map[int][]int, len(userIDs))
	if len(userIDs) == 0 {
		return out
	}
	var rows []struct {
		Id     int
		Parent int
	}
	if err := orm.WithContext(ctx).Raw(`SELECT u.user_id AS id, u.create_by AS parent FROM sys_user u
		JOIN nasub_portal_profile p ON p.user_id = u.user_id
		WHERE p.level = ? AND u.create_by IN ?`, models.LevelSub, userIDs).Scan(&rows).Error; err != nil {
		return out
	}
	for _, r := range rows {
		out[r.Parent] = append(out[r.Parent], r.Id)
	}
	return out
}

// List answers one page of the caller's suppliers, filtered by account,
// nickname (both fuzzy) and tier, with the total count: all of them on data
// scope 1, the ones the caller created otherwise (design doc §4.4's resolver,
// one query for the rows and one for the count). A master agent's row rolls
// its family up: 渠道数/已用/已结/待结 cover itself and its sub-suppliers —
// the same breadth its settle dialog prices.
func (e *Suppliers) List(ctx context.Context, c channels.Caller, q dto.SuppliersGetPageReq, list *[]dto.SupplierView, count *int64) error {
	base := func() *gorm.DB {
		db := e.Orm.Table("sys_user u").
			Joins("JOIN nasub_portal_profile p ON p.user_id = u.user_id")
		if !c.AllData {
			db = db.Where("u.create_by = ?", c.UserID)
		}
		if q.Level > 0 {
			db = db.Where("p.level = ?", q.Level)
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
		Level      int
		MadeAt     time.Time
		Channels   int64
		Settlement float64
	}
	if err := base().
		Select("u.user_id AS user_id, u.username, u.nick_name, u.status, u.create_by, " +
			"COALESCE(p.level, 1) AS level, " +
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
			CreateBy: r.CreateBy, Level: r.Level, MadeAt: r.MadeAt.Unix(), Channels: r.Channels, Settlement: r.Settlement,
		})
	}
	// 已用/已结按行补齐（面额口径，含软删渠道）；待结按折后口径 = Σ各渠道
	// 剩余消耗×当前折扣——与登记结账弹窗的「剩余结款合计」同一个数。
	// 一条聚合查询补齐整页（原来每行三组查询，50 行/页 ≈ 150 条）。
	// 子供应商行的已结/待结按其总代的结账水位读（归结到总代结算）；
	// 总代行再在下面把家族加总。
	if len(*list) > 0 {
		ids := make([]int, len(*list))
		for i, r := range *list {
			ids[i] = r.UserId
		}
		sums := settleSumsOf(ctx, e.Orm, ids)
		for i := range *list {
			(*list)[i].Used = sums[(*list)[i].UserId].used
			(*list)[i].Settlement = sums[(*list)[i].UserId].settled
			(*list)[i].Pending = sums[(*list)[i].UserId].pending
		}
		// 总代行 = 家族合计：渠道数与三列金额把名下子供应商加总。
		for parent, children := range familyChildrenOf(ctx, e.Orm, ids) {
			for _, cid := range children {
				for i := range *list {
					if (*list)[i].UserId != parent {
						continue
					}
					(*list)[i].Channels += sums[cid].channels
					(*list)[i].Used += sums[cid].used
					(*list)[i].Settlement += sums[cid].settled
					(*list)[i].Pending += sums[cid].pending
				}
			}
		}
	}
	return nil
}

// ListSubSuppliers answers one page of the caller's sub-suppliers (the
// create_by chain at tier 3) with the money columns the master manages:
// usage is each child's own snapshot sum; settled/pending read the CALLER's
// settlement rows (every child is settled through its master), so each row
// agrees with the master's settle dialog.
func (e *Suppliers) ListSubSuppliers(ctx context.Context, caller int64, q dto.SubSuppliersGetPageReq, list *[]dto.SupplierView, count *int64) error {
	if profileLevelOf(ctx, e.Orm, caller) != models.LevelMaster {
		return ValidationError{errors.New("仅供应商总代可以管理子供应商")}
	}
	base := func() *gorm.DB {
		db := e.Orm.Table("sys_user u").
			Joins("JOIN nasub_portal_profile p ON p.user_id = u.user_id AND p.level = ?", models.LevelSub).
			Where("u.create_by = ?", caller)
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
	// 时间列扫 time.Time 再转 Unix 秒（同 List，MySQL 专有写法排除在外）。
	var rows []struct {
		UserId   int
		Username string
		NickName string
		Status   string
		CreateBy int
		MadeAt   time.Time
	}
	if err := base().
		Select("u.user_id AS user_id, u.username, u.nick_name, u.status, u.create_by, " +
			"p.created_at AS made_at").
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
			CreateBy: r.CreateBy, Level: models.LevelSub, MadeAt: r.MadeAt.Unix(),
		})
	}
	// 三列金额 + 渠道数：水位固定按调用者（总代）的结账行读。
	if len(*list) > 0 {
		ids := make([]int, len(*list))
		for i, r := range *list {
			ids[i] = r.UserId
		}
		sums := settleSumsOf(ctx, e.Orm, ids)
		for i := range *list {
			(*list)[i].Channels = sums[(*list)[i].UserId].channels
			(*list)[i].Used = sums[(*list)[i].UserId].used
			(*list)[i].Settlement = sums[(*list)[i].UserId].settled
			(*list)[i].Pending = sums[(*list)[i].UserId].pending
		}
	}
	return nil
}

// homeUnitOverride is the test seam for the unit: tests run without the
// runtime's pool registry, where homeUnitUsd would answer 0 and zero every
// money figure the tests want to price. Production leaves it 0 and the
// runtime answer wins.
var homeUnitOverride float64

// homeUnitUsd turns home-pool quota into dollars (0 when the unit is unknown
// — then the figures stay 0 rather than lie).
func homeUnitUsd() float64 {
	if homeUnitOverride > 0 {
		return homeUnitOverride
	}
	if pools := runtime.Pools(); pools != nil {
		if home := pools.Home(); home != nil && home.QuotaPerUnit > 0 {
			return 1 / home.QuotaPerUnit
		}
	}
	return 0
}

// ownerSums is one owner's list-page figures: the channel count (soft-deleted
// included, the list subselect's口径) and the three money columns in dollars.
type ownerSums struct {
	channels int64
	used     float64
	settled  float64
	pending  float64
}

// settleSumsOf answers those figures for a whole page of owners in ONE round
// of queries. 已用 reads the channel snapshots; 已结/待结 read the daily
// settle bills each owner owns — the bill chain IS the settlement state, so
// a master agent's family rollup and a sub-supplier's own row agree by
// construction (every bill carries its owner).
func settleSumsOf(ctx context.Context, orm *gorm.DB, userIDs []int) map[int]ownerSums {
	out := make(map[int]ownerSums, len(userIDs))
	if len(userIDs) == 0 {
		return out
	}
	unit := homeUnitUsd()
	// 渠道数：一条 GROUP BY（含软删，与列表子查询口径一致）
	var cntRows []struct {
		Owner int
		N     int64
	}
	_ = orm.WithContext(ctx).Raw("SELECT owner_user_id AS owner, COUNT(*) AS n FROM nasub_channel "+
		"WHERE owner_user_id IN ? GROUP BY owner_user_id", userIDs).Scan(&cntRows).Error
	for _, r := range cntRows {
		out[r.Owner] = ownerSums{channels: r.N}
	}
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
		v := out[r.Owner]
		v.used = r.Sum * unit
		out[r.Owner] = v
	}
	// 已结 + 待结：账单按 owner 一条 GROUP BY。已结 = 已结算账单的面额合计
	// （已结算覆盖的消耗累计）；待结 = 已用 − 已结（纯差值，含当日未出账
	// 尾差）——口径恒等式：待结 + 已结 = 累计消耗。
	var billRows []struct {
		Owner  int
		Status int
		Face   float64
	}
	_ = orm.WithContext(ctx).Model(&models.SettleBill{}).
		Where("owner_user_id IN ?", userIDs).
		Select("owner_user_id AS owner, status, COALESCE(SUM(face_usd), 0) AS face").
		Group("owner_user_id, status").Scan(&billRows).Error
	for _, r := range billRows {
		if r.Status == models.BillSettled {
			v := out[r.Owner]
			v.settled += r.Face
			out[r.Owner] = v
		}
	}
	for id, v := range out {
		v.pending = v.used - v.settled
		if v.pending < 0 {
			v.pending = 0 // 冲销/修正后的负残差不上屏
		}
		out[id] = v
	}
	return out
}

// settledOf answers the family's 已结（美元）: the face sum of the family's
// settled daily bills — 已结算覆盖的消耗累计（面额口径），NOT the payments'
// money sum. What was actually paid stays visible in the payment rows.
func settledOf(ctx context.Context, orm *gorm.DB, ownerIDs []int64) (usd float64) {
	var sum float64
	_ = orm.WithContext(ctx).Model(&models.SettleBill{}).
		Where("owner_user_id IN ? AND status = ?", ownerIDs, models.BillSettled).
		Select("COALESCE(SUM(face_usd), 0)").Scan(&sum).Error
	return sum
}

// pendingOf answers the family's 待结（美元，面额口径）: 累计消耗 − 已结，
// 含当日尚未出账的尾差——口径恒等式：待结 + 已结 = 累计消耗。结算弹窗按
// 账单的冻结折扣出「应付」，折扣 ≠ 1 时弹窗合计低于这里的面额待结。
func pendingOf(ctx context.Context, orm *gorm.DB, ownerIDs []int64) (usd float64) {
	var used float64
	if err := orm.WithContext(ctx).Unscoped().Model(&models.Channel{}).
		Where("owner_user_id IN ?", ownerIDs).
		Select("COALESCE(SUM(cached_used_quota), 0)").Scan(&used).Error; err != nil {
		return 0
	}
	return used*homeUnitUsd() - settledOf(ctx, orm, ownerIDs)
}

// ── 每日账单：结算的按渠道面额从这里来 ────────────────────────────
//
// worker 每天 UTC 00:05 冻结前一天的渠道增量（FreezeDailyBills，bills.go），
// 账单链就是水位：每条记录的期初读数 = 上一条记录的期末读数，节点按记录
// 推进。待结 = 未结算账单的应付合计；已结 = 已结算账单的面额合计。渠道级
// 的历史水位（channelWatermarks）只余一个用途：账单上线日的存量切换起点。

// watermark is a channel's newest settlement cover under the pre-bill 口径:
// the window end and the counter reading frozen there. Reversed settlements
// do not cover — their window re-opens — but their frozen readings stay valid
// observations. Legacy: only the daily bill job's cutover reads this.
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
func channelWatermarks(ctx context.Context, orm *gorm.DB, settleUserID int64) map[int]watermark {
	var rows []models.SettlementItem
	if err := orm.WithContext(ctx).Raw(`
		SELECT i.* FROM nasub_settlement_item i
		JOIN nasub_settlement s ON s.id = i.settlement_id
		WHERE s.user_id = ? AND s.reverses_id = 0 AND s.deleted_at = 0
		  AND EXISTS (SELECT 1 FROM nasub_settlement_item i2 WHERE i2.settlement_id = s.id)
		  AND (COALESCE((SELECT SUM(r.amount_usd) FROM nasub_settlement r
		                WHERE r.reverses_id = s.id), 0) + s.amount_usd) > -0.000000001
		ORDER BY i.channel_id, i.window_end, i.id`, settleUserID).Scan(&rows).Error; err != nil {
		return map[int]watermark{}
	}
	out := make(map[int]watermark, len(rows))
	for _, r := range rows { // last per channel wins: ordered by window_end, id
		out[r.ChannelId] = watermark{End: r.WindowEnd, Base: r.UsedQuota}
	}
	return out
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
// (used from the channel snapshots, settled/pending from the daily bills),
// the payments whose period falls in [start, end) (reversals included), and
// each channel's usage over that window aggregated from the bills the period
// contains — every figure is frozen at record time, the bill says so rather
// than recompute.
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

	// 期间渠道消耗：期间内的每日账单按渠道聚合（面额合计、应付合计，
	// 折扣 = 应付/面额）。渠道按家族展开——总代的对账单覆盖名下子供应商
	// 的账单，与头部的三数口径一致。名称用账单冻结的标签（软删仍可回溯）。
	family := familyUserIDs(ctx, e.Orm, int64(userID))
	var rows []struct {
		ChannelId int
		Name      string
		Template  string
		Pool      string
		Face      float64
		Payable   float64
	}
	if err := e.Orm.WithContext(ctx).Model(&models.SettleBill{}).
		Where("owner_user_id IN ? AND window_end >= ? AND window_end < ?", family, start, end).
		Select("channel_id, MAX(channel_name) AS name, MAX(template_name) AS template, MAX(pool_name) AS pool, " +
			"COALESCE(SUM(face_usd), 0) AS face, COALESCE(SUM(payable_usd), 0) AS payable").
		Group("channel_id").Scan(&rows).Error; err != nil {
		return err
	}
	out.Channels = []dto.StatementChannel{}
	for _, r := range rows {
		if r.Face <= 0 && r.Payable <= 0 {
			continue
		}
		rate := 0.0
		if r.Face > 0 {
			rate = r.Payable / r.Face
		}
		out.Channels = append(out.Channels, dto.StatementChannel{ChannelId: r.ChannelId, Name: r.Name,
			Template: r.Template, Pool: r.Pool, UsedUsd: r.Face, Rate: rate, PayableUsd: r.Payable})
		out.PeriodUsedUsd += r.Face
		out.PeriodPayableUsd += r.Payable
	}
	return nil
}

// SettleItems answers the settle dialog's rows: the family's UNSETTLED daily
// bills — each one a frozen per-channel increment priced at its record-time
// effective rate. 总代的弹窗列出家族账单（自己+名下子供应商），归结到总代
// 结算。Filtered by name/pool/template and paged; the totals cover the whole
// filtered set (not just the page).
func (e *Suppliers) SettleItems(ctx context.Context, c channels.Caller, userID int, q dto.SettleItemsReq, out *dto.SettleBillsResp) error {
	if err := e.gateSupplier(ctx, c, userID); err != nil {
		return err
	}
	family := familyUserIDs(ctx, e.Orm, int64(userID))
	base := func() *gorm.DB {
		db := e.Orm.WithContext(ctx).Model(&models.SettleBill{}).
			Where("owner_user_id IN ? AND status = ?", family, models.BillUnsettled)
		if name := strings.TrimSpace(q.Name); name != "" {
			db = db.Where("channel_name LIKE ?", "%"+name+"%")
		}
		if q.PoolId > 0 {
			db = db.Where("pool_id = ?", q.PoolId)
		}
		if q.TemplateId > 0 {
			db = db.Where("template_id = ?", q.TemplateId)
		}
		return db
	}
	var count int64
	if err := base().Count(&count).Error; err != nil {
		return err
	}
	out.Count = int(count)
	var totals struct {
		Face    float64
		Payable float64
	}
	if err := base().Select("COALESCE(SUM(face_usd), 0) AS face, COALESCE(SUM(payable_usd), 0) AS payable").
		Scan(&totals).Error; err != nil {
		return err
	}
	out.FaceTotal, out.PayableTotal = totals.Face, totals.Payable
	var rows []models.SettleBill
	if err := base().Order("bill_date DESC, channel_id"). // 最新账单在最前，同日按渠道归拢
								Limit(q.GetPageSize()).
								Offset((q.GetPageIndex() - 1) * q.GetPageSize()).
								Find(&rows).Error; err != nil {
		return err
	}
	out.PageIndex, out.PageSize = q.GetPageIndex(), q.GetPageSize()
	out.Bills = make([]dto.SettleBillRow, 0, len(rows))
	for _, b := range rows {
		out.Bills = append(out.Bills, dto.SettleBillRow{BillId: b.Id, BillDate: b.BillDate,
			ChannelId: b.ChannelId, Name: b.ChannelName, Template: b.TemplateName, Pool: b.PoolName,
			FaceUsd: b.FaceUsd, Rate: b.Rate, PayableUsd: b.PayableUsd})
	}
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

// supplierFormChecks is the create form's shared validation: the account
// name, its password and its nickname.
func supplierFormChecks(username, password, nickName string) error {
	switch {
	case len(username) < 3 || len(username) > 64:
		return ValidationError{errors.New("用户名须为 3–64 个字符")}
	case len(password) < 6 || len(password) > 128:
		return ValidationError{errors.New("密码须为 6–128 个字符")}
	case nickName == "" || len([]rune(nickName)) > 128:
		return ValidationError{errors.New("昵称必填且不超过 128 个字符")}
	}
	return nil
}

// workspaceRoleID answers the workspace role's id by key plus whether it
// holds any menus (the ids are not constants — the seeds plant them).
func (e *Suppliers) workspaceRoleID(ctx context.Context, roleKey string) (int, int64, error) {
	var role struct {
		ID    int
		Extra int64
	}
	if err := e.Orm.WithContext(ctx).Raw(`SELECT role_id AS id,
		(SELECT COUNT(*) FROM sys_role_menu rm WHERE rm.role_id = sys_role.role_id) AS extra
		FROM sys_role WHERE role_key = ?`, roleKey).Scan(&role).Error; err != nil {
		return 0, 0, err
	}
	return role.ID, role.Extra, nil
}

// createSupplierAccount is the one transaction every supplier-flavoured
// account creation runs: a sys_user wearing roleID (created by createBy —
// for a sub-supplier that column IS the parent link) plus its portal profile.
func (e *Suppliers) createSupplierAccount(ctx context.Context, username, password, nickName string, roleID, level, createBy int) (int, error) {
	id := 0
	err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		u := adminmodels.SysUser{
			Username: username, Password: password, NickName: nickName,
			RoleId: roleID, Status: "2",
		}
		u.CreateBy = createBy
		if err := tx.Create(&u).Error; err != nil {
			return err
		}
		if err := tx.Create(&models.PortalProfile{UserId: u.UserId, CreatedAt: time.Now(), Level: level}).Error; err != nil {
			return err
		}
		id = u.UserId
		return nil
	})
	return id, err
}

// CreateSupplier creates the account itself and marks it a supplier in one
// step: a sys_user wearing the workspace role (so the structural check
// MakeSupplier enforces holds by construction) plus its portal profile.
// Level picks the tier — 供应商 (1, the default) or 总代 (2, wearing the
// master role with the sub-supplier page); a sub-supplier is never created
// here, that is the master agent's own workspace action. What used to be two
// steps over in sys-user (A4) becomes one form here.
func (e *Suppliers) CreateSupplier(ctx context.Context, req dto.SupplierCreateReq, by int, byName string) (int, error) {
	level := req.Level
	if level == 0 {
		level = models.LevelSupplier
	}
	switch level {
	case models.LevelSupplier, models.LevelMaster:
	default:
		return 0, ValidationError{errors.New("类型只能是供应商或供应商总代（子供应商由总代创建）")}
	}
	username := strings.TrimSpace(req.Username)
	nickName := strings.TrimSpace(req.NickName)
	if err := supplierFormChecks(username, req.Password, nickName); err != nil {
		return 0, err
	}
	var taken int64
	if err := e.Orm.Table("sys_user").Where("username = ?", username).Count(&taken).Error; err != nil {
		return 0, err
	}
	if taken > 0 {
		return 0, ValidationError{errors.New("用户名已存在")}
	}
	roleKey := "nasub_portal"
	if level == models.LevelMaster {
		roleKey = "nasub_portal_master"
	}
	roleID, extra, err := e.workspaceRoleID(ctx, roleKey)
	if err != nil {
		return 0, err
	}
	if roleID == 0 {
		return 0, ValidationError{errors.New("供应商角色未配置，请先执行菜单初始化")}
	}
	if extra == 0 {
		return 0, ValidationError{errors.New("供应商角色还没有任何菜单授权，请先配置")}
	}
	id, err := e.createSupplierAccount(ctx, username, req.Password, nickName, roleID, level, by)
	if err != nil {
		return 0, err
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "user.create_supplier",
		Target: "user", TargetID: fmt.Sprint(id), Success: true,
		Detail: audit.Detail{"username": username, "role_id": roleID, "level": level}})
	return id, nil
}

// CreateSubSupplier lets a master agent (总代) onboard a sub-supplier from its
// own workspace in one step: the account wears the plain workspace role, the
// profile is tier 3 and sys_user.create_by is the master — the ownership
// column that doubles as the parent link. The caller must be a supplier with
// the master tier; a scoped admin or a plain supplier is turned away with the
// same text (nothing about the caller's reach is confirmed).
func (e *Suppliers) CreateSubSupplier(ctx context.Context, caller int64, req dto.SubCreateReq, byName string) (int, error) {
	if profileLevelOf(ctx, e.Orm, caller) != models.LevelMaster {
		return 0, ValidationError{errors.New("仅供应商总代可以创建子供应商")}
	}
	username := strings.TrimSpace(req.Username)
	nickName := strings.TrimSpace(req.NickName)
	if err := supplierFormChecks(username, req.Password, nickName); err != nil {
		return 0, err
	}
	var taken int64
	if err := e.Orm.Table("sys_user").Where("username = ?", username).Count(&taken).Error; err != nil {
		return 0, err
	}
	if taken > 0 {
		return 0, ValidationError{errors.New("用户名已存在")}
	}
	// 子供应商穿专用角色（nasub_portal_sub）：工作台只留 添加供货/我的渠道/
	// 实时账单——看不到结账记录、操作记录、折扣申请与子供应商管理。
	roleID, extra, err := e.workspaceRoleID(ctx, "nasub_portal_sub")
	if err != nil {
		return 0, err
	}
	if roleID == 0 {
		return 0, ValidationError{errors.New("子供应商角色未配置，请先执行角色初始化迁移")}
	}
	if extra == 0 {
		return 0, ValidationError{errors.New("子供应商角色还没有任何菜单授权，请先执行角色初始化迁移")}
	}
	id, err := e.createSupplierAccount(ctx, username, req.Password, nickName, roleID, models.LevelSub, int(caller))
	if err != nil {
		return 0, err
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: int(caller), ActorName: byName, Action: "user.create_sub_supplier",
		Target: "user", TargetID: fmt.Sprint(id), Success: true,
		Detail: audit.Detail{"username": username, "role_id": roleID, "master": caller}})
	return id, nil
}

// UpdateSubSupplier lets a master agent rename or reset the password of one
// of ITS OWN sub-suppliers (create_by = caller AND tier 3 — the same pair
// the list reads). The tier is not editable here: the sub relation belongs
// to the profile and the ownership column, and only the admin-side edit can
// change a tier. Same caller gate as CreateSubSupplier.
func (e *Suppliers) UpdateSubSupplier(ctx context.Context, caller int64, req dto.SubUpdateReq, byName string) error {
	if profileLevelOf(ctx, e.Orm, caller) != models.LevelMaster {
		return ValidationError{errors.New("仅供应商总代可以修改子供应商")}
	}
	nickName := strings.TrimSpace(req.NickName)
	if nickName == "" || len([]rune(nickName)) > 128 {
		return ValidationError{errors.New("昵称必填且不超过 128 个字符")}
	}
	if req.Password != "" && (len(req.Password) < 6 || len(req.Password) > 128) {
		return ValidationError{errors.New("密码须为 6–128 个字符")}
	}
	var cur struct {
		N       int64
		OldName string
	}
	if err := e.Orm.Raw(`SELECT
		(SELECT COUNT(*) FROM nasub_portal_profile p
			JOIN sys_user u2 ON u2.user_id = p.user_id
			WHERE p.user_id = ? AND p.level = ? AND u2.create_by = ?) AS n,
		(SELECT u3.nick_name FROM sys_user u3 WHERE u3.user_id = ?) AS old_name`,
		req.Id, models.LevelSub, caller, req.Id).Scan(&cur).Error; err != nil {
		return err
	}
	if cur.N == 0 {
		return ValidationError{errors.New("子供应商不存在或不归属本总代")}
	}
	fields := map[string]interface{}{"nick_name": nickName}
	if req.Password != "" {
		u := adminmodels.SysUser{Password: req.Password}
		if err := u.Encrypt(); err != nil {
			return err
		}
		fields["password"] = u.Password
	}
	if err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return tx.Model(&adminmodels.SysUser{}).Where("user_id = ?", req.Id).Updates(fields).Error
	}); err != nil {
		return err
	}
	detail := audit.Detail{"nick_name": nickName, "old_nick_name": cur.OldName, "master": caller}
	if req.Password != "" {
		detail["password"] = "changed"
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: int(caller), ActorName: byName, Action: "user.update_sub_supplier",
		Target: "user", TargetID: fmt.Sprint(req.Id), Success: true, Detail: detail})
	return nil
}

// UpdateSupplier edits one supplier account: the nickname (always), the
// password (an empty value keeps the old one) and the tier (0 keeps it; a
// 供应商 may be promoted 总代 or demoted back, which swaps the workspace role
// along with the profile — the tier gate and the menus must not drift apart).
// A sub-supplier's tier is not editable here (its master owns that relation);
// its nickname and password still are. The account must already be a
// supplier — this is not the way to mark one (that is MakeSupplier).
func (e *Suppliers) UpdateSupplier(ctx context.Context, req dto.SupplierUpdateReq, by int, byName string) error {
	nickName := strings.TrimSpace(req.NickName)
	if nickName == "" || len([]rune(nickName)) > 128 {
		return ValidationError{errors.New("昵称必填且不超过 128 个字符")}
	}
	if req.Password != "" && (len(req.Password) < 6 || len(req.Password) > 128) {
		return ValidationError{errors.New("密码须为 6–128 个字符")}
	}
	var cur struct {
		N     int64
		Role  int
		Level int
	}
	if err := e.Orm.Raw(`SELECT
		(SELECT COUNT(*) FROM nasub_portal_profile p WHERE p.user_id = ?) AS n,
		(SELECT u.role_id FROM sys_user u WHERE u.user_id = ?) AS role,
		(SELECT COALESCE(p.level, 1) FROM nasub_portal_profile p WHERE p.user_id = ?) AS level`,
		req.Id, req.Id, req.Id).Scan(&cur).Error; err != nil {
		return err
	}
	if cur.N == 0 {
		return ValidationError{errors.New("该用户不是供应商")}
	}

	// 类型变更：1↔2 互转换角色（工作台菜单随之增减），3 不可转。
	roleID := cur.Role
	level := cur.Level
	if req.Level != 0 && req.Level != cur.Level {
		switch {
		case cur.Level == models.LevelSub:
			return ValidationError{errors.New("子供应商的类型不可修改（归属其总代）")}
		case req.Level == models.LevelSupplier || req.Level == models.LevelMaster:
			roleKey := "nasub_portal"
			if req.Level == models.LevelMaster {
				roleKey = "nasub_portal_master"
			}
			id, extra, err := e.workspaceRoleID(ctx, roleKey)
			if err != nil {
				return err
			}
			if id == 0 || extra == 0 {
				return ValidationError{errors.New("目标角色未配置或没有任何菜单授权，请先执行菜单初始化")}
			}
			// 总代降回供应商：名下还有子供应商时家族结算会悬空，先移除。
			if cur.Level == models.LevelMaster && req.Level == models.LevelSupplier {
				var subs int64
				if err := e.Orm.Raw(`SELECT COUNT(*) FROM nasub_portal_profile p JOIN sys_user u2 ON u2.user_id = p.user_id
					WHERE p.level = ? AND u2.create_by = ?`, models.LevelSub, req.Id).Scan(&subs).Error; err != nil {
					return err
				}
				if subs > 0 {
					return ValidationError{errors.New("该总代名下还有子供应商，先移除子供应商再改回供应商")}
				}
			}
			roleID, level = id, req.Level
		default:
			return ValidationError{errors.New("类型只能是供应商或供应商总代（子供应商由总代创建）")}
		}
	}

	fields := map[string]interface{}{"nick_name": nickName, "role_id": roleID}
	if req.Password != "" {
		u := adminmodels.SysUser{Password: req.Password}
		if err := u.Encrypt(); err != nil {
			return err
		}
		fields["password"] = u.Password
	}
	err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&adminmodels.SysUser{}).Where("user_id = ?", req.Id).Updates(fields).Error; err != nil {
			return err
		}
		if level != cur.Level {
			if err := tx.Model(&models.PortalProfile{}).Where("user_id = ?", req.Id).
				Update("level", level).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	detail := audit.Detail{"nick_name": nickName}
	if req.Password != "" {
		detail["password"] = "changed"
	}
	if level != cur.Level {
		detail["level"] = level
		detail["role_id"] = roleID
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "user.update_supplier",
		Target: "user", TargetID: fmt.Sprint(req.Id), Success: true, Detail: detail})
	return nil
}

// UnmakeSupplier drops the mark (A3's precondition): only an account with no
// channel of its own — soft-deleted ones included, their records still
// reconcile — no settlement and no sub-supplier may stop being a supplier
// (a master agent with children would orphan the family's settlement path).
func (e *Suppliers) UnmakeSupplier(ctx context.Context, id int, by int, byName string) error {
	var account struct {
		Profile    int64
		Channels   int64
		Settlement int64
		Subs       int64
	}
	if err := e.Orm.Raw(`SELECT
		(SELECT COUNT(*) FROM nasub_portal_profile p WHERE p.user_id = ?) AS profile,
		(SELECT COUNT(*) FROM nasub_channel ch WHERE ch.owner_user_id = ?) AS channels,
		(SELECT COUNT(*) FROM nasub_settlement s WHERE s.user_id = ?) AS settlement,
		(SELECT COUNT(*) FROM nasub_portal_profile p JOIN sys_user u2 ON u2.user_id = p.user_id
			WHERE p.level = ? AND u2.create_by = ?) AS subs`, id, id, id, models.LevelSub, id).
		Scan(&account).Error; err != nil {
		return err
	}
	if account.Profile == 0 {
		return ValidationError{errors.New("该用户不是供应商")}
	}
	switch {
	case account.Subs > 0:
		return ValidationError{errors.New("该总代名下还有子供应商，先移除子供应商再取消供应商身份")}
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
		Level    int
	}
	if err := e.Orm.Raw(`SELECT
		(SELECT COUNT(*) FROM nasub_portal_profile p WHERE p.user_id = ?) AS profile,
		u.create_by, COALESCE(p2.level, 1) AS level
		FROM sys_user u LEFT JOIN nasub_portal_profile p2 ON p2.user_id = u.user_id
		WHERE u.user_id = ?`, req.Id, req.Id).Scan(&target).Error; err != nil {
		return err
	}
	if target.Profile == 0 {
		return ValidationError{errors.New("所选用户不是供应商")}
	}
	if target.Level == models.LevelSub {
		return ValidationError{errors.New("子供应商由其总代统一结算，不能单独登记")}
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
		// 不会把同一批账单结算两次。SQLite（测试基座）无 FOR UPDATE，
		// 单写连接天然串行。
		if tx.Dialector.Name() != "sqlite" {
			var locked int
			if rerr := tx.Raw("SELECT user_id FROM sys_user WHERE user_id = ? FOR UPDATE", req.Id).Scan(&locked).Error; rerr != nil {
				return rerr
			}
		}
		// 勾选的每日账单：必须属于该家族且仍是未结算（给总代结账时，名下
		// 子供应商的账单一并勾选）。不在集合内的 id 静默丢弃（不泄露归属），
		// 一条都落不上就拒绝。
		billIds := make([]int, 0, len(req.BillIds))
		if len(req.BillIds) > 0 {
			family := familyUserIDs(ctx, tx, int64(req.Id))
			var valid []models.SettleBill
			if verr := tx.WithContext(ctx).Where("id IN ? AND status = ?", req.BillIds, models.BillUnsettled).
				Find(&valid).Error; verr != nil {
				return verr
			}
			fam := make(map[int64]bool, len(family))
			for _, id := range family {
				fam[id] = true
			}
			for _, b := range valid {
				if fam[int64(b.OwnerUserId)] {
					billIds = append(billIds, b.Id)
				}
			}
			if len(billIds) == 0 {
				return ValidationError{errors.New("勾选的账单不存在、不属于该供应商或已结算")}
			}
		}
		row = models.Settlement{UserId: req.Id, AmountUsd: req.AmountUsd,
			UsedUsd: req.UsedUsd, SettleUsd: req.SettleUsd, ExchangeRate: req.ExchangeRate,
			Note: strings.TrimSpace(req.Note), PaidAt: paidAt, ReversesId: req.ReversesId}
		row.CreateBy = by
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		if len(billIds) > 0 {
			if err := tx.Model(&models.SettleBill{}).Where("id IN ?", billIds).
				Updates(map[string]any{"status": models.BillSettled,
					"settlement_id": row.Id, "settled_at": time.Now().Unix()}).Error; err != nil {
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
			"reverses_id": req.ReversesId, "bills": req.BillIds}})
	return nil
}

// ListSettlements answers one page of a supplier's payments, newest first,
// filtered by an optional [start, end) window in Unix seconds (the dialog's
// date filter).

// itemsBySettlement loads the frozen lines of the given settlements, grouped
// by settlement id — the payment list's expandable trail. New settlements
// trail their daily bills (nasub_settle_bill.settlement_id); legacy ones keep
// their frozen settlement_item rows. A settlement carries either kind.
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
	var bills []models.SettleBill
	if err := orm.WithContext(ctx).Where("settlement_id IN ?", ids).
		Order("bill_date DESC, channel_id").Find(&bills).Error; err != nil {
		return out
	}
	for _, b := range bills {
		out[b.SettlementId] = append(out[b.SettlementId], dto.SettlementItemRow{ChannelId: b.ChannelId,
			ChannelName: b.ChannelName, TemplateName: b.TemplateName, PoolName: b.PoolName,
			BillDate: b.BillDate,
			FaceUsd:  b.FaceUsd, Rate: b.Rate, PayableUsd: b.PayableUsd,
			WindowStart: b.WindowStart, WindowEnd: b.WindowEnd})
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
		(*list)[i] = dto.SettlementRow{Id: p.Id, AmountUsd: p.AmountUsd,
			UsedUsd: p.UsedUsd, SettleUsd: p.SettleUsd, ExchangeRate: p.ExchangeRate, Note: p.Note,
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
		Id           int
		UserId       int
		Username     string
		NickName     string
		AmountUsd    float64
		UsedUsd      float64
		SettleUsd    float64
		ExchangeRate float64
		Note         string
		ReversesId   int
		Reversed     float64
		CreatedAt    time.Time
		By           string
		MadeAt       time.Time
	}
	if err = base().
		Select("s.id, s.user_id, u.username, u.nick_name, s.amount_usd, " +
			// 消耗列沿用历史列名 face_usd：别名成 used_usd 才能对上扫描字段
			"s.face_usd AS used_usd, s.settle_usd, s.exchange_rate, s.note, s.reverses_id, " +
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
			AmountUsd: r.AmountUsd, UsedUsd: r.UsedUsd, SettleUsd: r.SettleUsd, ExchangeRate: r.ExchangeRate,
			Note: r.Note, ReversesId: r.ReversesId, Reversed: r.Reversed,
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
