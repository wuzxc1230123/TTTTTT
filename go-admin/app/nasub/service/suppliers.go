package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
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

// workspaceMenuIDs are the「供应商工作台」directories the menu seeds plant;
// the union of the subtrees under them is what a supplier's roles may hold.
// 1807000000000 把工作台的细化分组拆成顶层目录（渠道管理 9600、消费与
// 结算 9630、总览与账户 9631），工作台自此不是一个子树而是这组根。
var workspaceMenuIDs = []int{9600, 9630, 9631}

// ── 供应商家族：层级与结算归属 ─────────────────────────────────────
//
// 供应商分三级（models.Level*）：管理员创建供应商与总代，总代在工作台
// 创建子供应商——子供应商的 sys_user.create_by 即其总代，所有权链的那
// 一列在这里兼任父子链。结算归属：管理员只与供应商/总代结算，子供应商
// 的用量归结到其总代——结账行仍记在总代名下、明细是勾选的批次账单（冻结
// 的批次增量），变的只是读取口径（账单按谁的名下找）。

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
// its family up: 名下渠道 covers itself and its sub-suppliers — the same
// breadth its settle dialog prices. 名下渠道 is the 渠道主表 (nasub_supply)
// 的批次口径：只数活行，与 /nasub/admin/channels 主表视图一行一批完全对应。
// 金额三列（已用/已结/待结）不随行下发，读侧结账弹窗与对账单现算。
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
		// 状态筛选："2" 正常 / "1" 停用；空 = 全部（页面默认只看正常账号）。
		if q.Status != "" {
			db = db.Where("u.status = ?", q.Status)
		}
		if u := strings.TrimSpace(q.Username); u != "" {
			db = db.Where("u.username LIKE ? ESCAPE '\\'", "%"+channels.EscapeLike(u)+"%")
		}
		if n := strings.TrimSpace(q.NickName); n != "" {
			db = db.Where("u.nick_name LIKE ? ESCAPE '\\'", "%"+channels.EscapeLike(n)+"%")
		}
		return db
	}
	if err := base().Count(count).Error; err != nil {
		return err
	}
	// 时间列直接扫 time.Time 再转 Unix 秒：UNIX_TIMESTAMP/CAST 是 MySQL 专有
	// 写法，会把 service 层的 sqlite 测试基座排除在外。
	var rows []struct {
		UserId   int
		Username string
		NickName string
		Status   string
		CreateBy int
		Level    int
		MadeAt   time.Time
		Channels int64
	}
	if err := base().
		Select("u.user_id AS user_id, u.username, u.nick_name, u.status, u.create_by, " +
			"COALESCE(p.level, 1) AS level, " +
			"p.created_at AS made_at, " +
			"(SELECT COUNT(*) FROM nasub_supply sp WHERE sp.owner_user_id = u.user_id AND sp.deleted_at = 0) AS channels").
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
			CreateBy: r.CreateBy, Level: r.Level, MadeAt: r.MadeAt.Unix(), Channels: r.Channels,
		})
	}
	// 总代行 = 家族合计：名下渠道（批次数）与总消耗把名下子供应商加总。
	if len(*list) > 0 {
		ids := make([]int, len(*list))
		for i, r := range *list {
			ids[i] = r.UserId
		}
		// 计数要连子供应商一起查：本页账号自己的批次数里取不到子供应商的数。
		children := familyChildrenOf(ctx, e.Orm, ids)
		counted := append([]int(nil), ids...)
		for _, kids := range children {
			counted = append(counted, kids...)
		}
		counts := batchCountsOf(ctx, e.Orm, counted)
		quotas := usedQuotaOf(ctx, e.Orm, counted)
		unit := homeUnitUsd()
		for parent, kids := range children {
			for i := range *list {
				if (*list)[i].UserId != parent {
					continue
				}
				for _, cid := range kids {
					(*list)[i].Channels += counts[cid]
				}
			}
		}
		for i := range *list {
			sum := quotas[(*list)[i].UserId]
			for _, cid := range children[(*list)[i].UserId] {
				sum += quotas[cid]
			}
			(*list)[i].UsedUsd = sum * unit
		}
	}
	return nil
}

// ListSubSuppliers answers one page of the caller's sub-suppliers (the
// create_by chain at tier 3); 名下渠道 counts each child's own batch rows —
// money columns are not carried on the rows (settlement is read through the
// master's settle dialog, whose bills agree by construction).
func (e *Suppliers) ListSubSuppliers(ctx context.Context, caller int64, q dto.SubSuppliersGetPageReq, list *[]dto.SupplierView, count *int64) error {
	if profileLevelOf(ctx, e.Orm, caller) != models.LevelMaster {
		return ValidationError{errors.New("仅总供应商可以管理子供应商")}
	}
	base := func() *gorm.DB {
		db := e.Orm.Table("sys_user u").
			Joins("JOIN nasub_portal_profile p ON p.user_id = u.user_id AND p.level = ?", models.LevelSub).
			Where("u.create_by = ?", caller)
		// 状态筛选（页面默认只看正常账号）；空 = 全部。
		if q.Status != "" {
			db = db.Where("u.status = ?", q.Status)
		}
		if u := strings.TrimSpace(q.Username); u != "" {
			db = db.Where("u.username LIKE ? ESCAPE '\\'", "%"+channels.EscapeLike(u)+"%")
		}
		if n := strings.TrimSpace(q.NickName); n != "" {
			db = db.Where("u.nick_name LIKE ? ESCAPE '\\'", "%"+channels.EscapeLike(n)+"%")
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
		Select("u.user_id AS user_id, u.username, u.nick_name, u.status AS status, u.create_by, " +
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
	// 批次数（名下渠道列口径）与总消耗（子供应商自己的用量读数，家族归属
	// 其总代，不在这里展开）。
	if len(*list) > 0 {
		ids := make([]int, len(*list))
		for i, r := range *list {
			ids[i] = r.UserId
		}
		counts := batchCountsOf(ctx, e.Orm, ids)
		quotas := usedQuotaOf(ctx, e.Orm, ids)
		unit := homeUnitUsd()
		for i := range *list {
			(*list)[i].Channels = counts[(*list)[i].UserId]
			(*list)[i].UsedUsd = quotas[(*list)[i].UserId] * unit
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

// batchCountsOf answers each owner's 名下渠道 count (the 渠道主表 nasub_supply's
// live batch rows — the same口径 the 主表视图 shows, one row per submission)
// for a whole page of owners in ONE query.
func batchCountsOf(ctx context.Context, orm *gorm.DB, userIDs []int) map[int]int64 {
	out := map[int]int64{}
	if len(userIDs) == 0 {
		return out
	}
	var cntRows []struct {
		Owner int
		N     int64
	}
	_ = orm.WithContext(ctx).Raw("SELECT owner_user_id AS owner, COUNT(*) AS n FROM nasub_supply "+
		"WHERE owner_user_id IN ? AND deleted_at = 0 GROUP BY owner_user_id", userIDs).Scan(&cntRows).Error
	for _, r := range cntRows {
		out[r.Owner] = r.N
	}
	return out
}

// usedQuotaOf answers each owner's cached usage quota in RAW quota units for a
// whole page of owners in ONE query — the same column reconciliationOf reads
// for its 全周期已用; callers turn it into dollars with homeUnitUsd() (0 =
// unknown unit, the figure stays 0 rather than lie). Soft-deleted channels
// stay in: their usage still owes, exactly like the statement's 全周期已用.
func usedQuotaOf(ctx context.Context, orm *gorm.DB, userIDs []int) map[int]float64 {
	out := map[int]float64{}
	if len(userIDs) == 0 {
		return out
	}
	var rows []struct {
		Owner int
		Quota float64
	}
	_ = orm.WithContext(ctx).Unscoped().Model(&models.Channel{}).
		Where("owner_user_id IN ?", userIDs).
		Select("owner_user_id AS owner, COALESCE(SUM(cached_used_quota), 0) AS quota").
		Group("owner_user_id").Scan(&rows).Error
	for _, r := range rows {
		out[r.Owner] = r.Quota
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

// ── 每日账单：结算的面额从这里来 ────────────────────────────────────
//
// worker 每天 UTC 00:05 给有增量的上传批次落前一天的账单（FreezeDailyBills，
// bills.go）：批次主行的出账水位是节点，每条账单的期初读数 = 上一次出账的
// 期末读数。待结 = 未结算账单的应付合计；已结 = 已结算账单的面额合计。旧
// 口径的渠道级水位只在口径切换的迁移里读过一次（初始化批次水位），运行时
// 不再需要。

// 流水明细的分页粒度：对账单（Statement）与结账明细（reconciliationOf）
// 同一套。只定单页大小，不定总量——id 游标翻到空页必停，行数就是窗口的
// 真实流水数，任何一行都不许被 Limit 静默丢掉。
var statementPaymentPage = 500

// gateSupplier is the creator-chain gate the per-supplier reads share: the
// account must be a supplier, and a non-allData caller may only read the ones
// they created.
func (e *Suppliers) gateSupplier(ctx context.Context, c channels.Caller, userID int) error {
	return gateSupplierAt(ctx, e.Orm, c, userID)
}

// gateSupplierAt 是 gateSupplier 的包级形态：折扣直调（rateapplies 的
// Grant / Revoke / UserGroups）与供应商读共用同一条可达性规则——目标是
// 供应商，非 allData 调用者只能动自己创建的账号。
func gateSupplierAt(ctx context.Context, orm *gorm.DB, c channels.Caller, userID int) error {
	var target struct {
		Profile  int64
		CreateBy int
	}
	if err := orm.WithContext(ctx).Raw(`SELECT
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

// Reachable is the creator-chain gate of the supplier-management writes (设为
// 供应商 / 修改 / 取消): a caller without all-data reach may act only on the
// accounts they created — exactly the ones their supplier list answers (List
// scopes by sys_user.create_by). Any other id reads like a missing account.
// The writes themselves take the actor by id, so the API layer asks this
// first; it is the same reach the per-supplier reads (gateSupplier) enforce,
// which the writes used to go without.
func (e *Suppliers) Reachable(ctx context.Context, c channels.Caller, userID int) error {
	if c.AllData {
		return nil
	}
	var row struct{ CreateBy int }
	if err := e.Orm.WithContext(ctx).Raw(`SELECT create_by FROM sys_user WHERE user_id = ?`, userID).Scan(&row).Error; err != nil {
		return err
	}
	if int64(row.CreateBy) != c.UserID {
		return ValidationError{errors.New("用户不存在")}
	}
	return nil
}

// Statement answers one supplier's period bill: the reconciliation figures
// (used from the channel snapshots, settled/pending from the daily bills),
// the payments whose period falls in [start, end) (reversals included), and
// each batch's usage over that window aggregated from the bills the period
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

	// 流水分页读完（statementPaymentPage 一页，id 游标翻到空页为止）：期间
	// 已结 = 页内实付合计，Limit 的静默截断会让长流水供应商的合计永远差一
	// 截且无人知道。不设总量上限——游标在主键上必停，行数就是窗口的真实
	// 流水数；单页内存有界，累计结果集随真实量级走。
	var pays []models.Settlement
	lastID := 0
	for {
		var page []models.Settlement
		q := e.Orm.WithContext(ctx).Where("user_id = ?", userID).
			Where("COALESCE(paid_at, created_at) >= ?", time.Unix(start, 0)).
			Where("COALESCE(paid_at, created_at) < ?", time.Unix(end, 0))
		if lastID > 0 {
			q = q.Where("id < ?", lastID)
		}
		if err := q.Order("id DESC").Limit(statementPaymentPage).Find(&page).Error; err != nil {
			return err
		}
		if len(page) == 0 {
			break
		}
		pays = append(pays, page...)
		lastID = page[len(page)-1].Id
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

	// 期间批次消耗：期间内的账单按批次聚合（面额合计、应付合计，折扣 = 应付/
	// 面额）。渠道按家族展开——总代的对账单覆盖名下子供应商的账单，与头部的
	// 三数口径一致。存量渠道口径的账单经渠道回链归到它所在的批次。名称用
	// 批次的标识（软删仍可回溯）。已结转的旧行不计：它们的金额已经并进了
	// 期初批次账单，再算一遍就是重复计数。
	family := familyUserIDs(ctx, e.Orm, int64(userID))
	var rows []struct {
		SupplyId int
		Name     string
		Type     int
		GroupId  int64
		N        int64
		Face     float64
		Payable  float64
	}
	if err := e.Orm.WithContext(ctx).Raw(`SELECT COALESCE(NULLIF(b.supply_id, 0), c.supply_id) AS supply_id,
			COALESCE(MAX(s.label), MAX(b.supply_label), MAX(b.channel_name)) AS name,
			MAX(COALESCE(NULLIF(b.type, 0), s.type)) AS type,
			MAX(COALESCE(NULLIF(b.group_id, 0), s.group_id)) AS group_id,
			COUNT(*) AS n,
			COALESCE(SUM(b.face_usd), 0) AS face, COALESCE(SUM(b.payable_usd), 0) AS payable
		FROM nasub_settle_bill b
		LEFT JOIN nasub_channel c ON c.id = b.channel_id
		LEFT JOIN nasub_supply s ON s.id = COALESCE(NULLIF(b.supply_id, 0), c.supply_id)
		WHERE b.owner_user_id IN ? AND b.window_end >= ? AND b.window_end < ? AND b.status <> ?
		GROUP BY COALESCE(NULLIF(b.supply_id, 0), c.supply_id)`, family, start, end, models.BillRolled).
		Scan(&rows).Error; err != nil {
		return err
	}
	names := map[int64]string{}
	for _, r := range rows {
		names[r.GroupId] = ""
	}
	if len(names) > 0 {
		groupIDs := make([]int64, 0, len(names))
		for id := range names {
			groupIDs = append(groupIDs, id)
		}
		var groups []models.ChannelGroup
		if err := e.Orm.WithContext(ctx).Where("id IN ?", groupIDs).Find(&groups).Error; err != nil {
			return err
		}
		for _, g := range groups {
			names[int64(g.Id)] = g.Name
		}
	}
	out.Supplies = []dto.StatementSupply{}
	for _, r := range rows {
		if r.Face <= 0 && r.Payable <= 0 {
			continue
		}
		rate := 0.0
		if r.Face > 0 {
			rate = r.Payable / r.Face
		}
		out.Supplies = append(out.Supplies, dto.StatementSupply{SupplyId: r.SupplyId, Label: r.Name,
			Type: r.Type, Group: names[r.GroupId], Bills: int(r.N), UsedUsd: r.Face, Rate: rate, PayableUsd: r.Payable})
		out.PeriodUsedUsd += r.Face
		out.PeriodPayableUsd += r.Payable
	}
	return nil
}

// SettleItems answers the settle dialog's rows: the family's UNSETTLED batch
// bills — each one a frozen batch increment priced at its record-time
// effective rate. 总代的弹窗列出家族账单（自己+名下子供应商），归结到总代
// 结算。Filtered by batch label / channel type / channel group and paged; the
// totals cover the whole filtered set (not just the page).
func (e *Suppliers) SettleItems(ctx context.Context, c channels.Caller, userID int, q dto.SettleItemsReq, out *dto.SettleBillsResp) error {
	if err := e.gateSupplier(ctx, c, userID); err != nil {
		return err
	}
	family := familyUserIDs(ctx, e.Orm, int64(userID))
	base := func() *gorm.DB {
		db := e.Orm.WithContext(ctx).Model(&models.SettleBill{}).
			Where("supply_id > 0 AND owner_user_id IN ? AND status = ?", family, models.BillUnsettled)
		if label := strings.TrimSpace(q.Label); label != "" {
			db = db.Where("supply_label LIKE ? ESCAPE '\\'", "%"+channels.EscapeLike(label)+"%")
		}
		if q.Type > 0 {
			db = db.Where("type = ?", q.Type)
		}
		if q.GroupId > 0 {
			db = db.Where("group_id = ?", q.GroupId)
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
	if err := base().Order("bill_date DESC, supply_id"). // 最新账单在最前，同日按批次归拢
								Limit(q.GetPageSize()).
								Offset((q.GetPageIndex() - 1) * q.GetPageSize()).
								Find(&rows).Error; err != nil {
		return err
	}
	out.PageIndex, out.PageSize = q.GetPageIndex(), q.GetPageSize()
	out.Bills = make([]dto.SettleBillRow, 0, len(rows))
	for _, b := range rows {
		out.Bills = append(out.Bills, billRow(b))
	}
	return nil
}

// billRow is one batch bill as the settle dialog and the payment trail show it.
func billRow(b models.SettleBill) dto.SettleBillRow {
	return dto.SettleBillRow{BillId: b.Id, BillDate: b.BillDate, SupplyId: b.SupplyId,
		Label: b.SupplyLabel, Type: b.Type, GroupId: b.GroupId, Group: b.GroupName,
		FaceUsd: b.FaceUsd, Rate: b.Rate, PayableUsd: b.PayableUsd, RatePending: b.RatePending}
}

// SettleBillChannels answers one bill's per-channel consumption rows (the
// settle dialog's 账单日 drill-down): gate the supplier as the settle items
// do, then require the bill itself to belong to the caller's family — any
// status answers, a settled bill's trail stays readable. Rate and payable
// follow the bill's frozen discount, so the rows' payable sums to the bill's.
func (e *Suppliers) SettleBillChannels(ctx context.Context, c channels.Caller, userID, billID int,
	out *[]dto.SettleBillChannelRow,
) error {
	if err := e.gateSupplier(ctx, c, userID); err != nil {
		return err
	}
	family := familyUserIDs(ctx, e.Orm, int64(userID))
	var bill models.SettleBill
	if err := e.Orm.WithContext(ctx).Where("id = ? AND supply_id > 0 AND owner_user_id IN ?",
		billID, family).First(&bill).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("账单不存在") // 404-shaped: nothing about the bill is confirmed
		}
		return err
	}
	var rows []dto.SettleBillChannelRow
	if err := e.Orm.WithContext(ctx).Model(&models.SettleBillChannel{}).
		Where("bill_id = ?", billID).
		Order("face_usd DESC, channel_id").Scan(&rows).Error; err != nil {
		return err
	}
	// 折扣与结算金额随账单冻结。各行应付 = 行面额 × 折扣，先各自量化到存储
	// 网格，残差并进面额最大的行——Σ(行应付) = 账单应付逐位成立，弹窗里逐
	// 行核对不再差出分位以下的零头。
	payables := make([]float64, len(rows))
	for i := range rows {
		rows[i].Rate = bill.Rate
		rows[i].PayableUsd = quantize6(rows[i].FaceUsd * bill.Rate)
		payables[i] = rows[i].PayableUsd
	}
	absorbResidual(payables, bill.PayableUsd)
	for i := range rows {
		rows[i].PayableUsd = payables[i]
	}
	*out = rows
	return nil
}

// ErrWorkspaceTree says the workspace directory is not there to check
// against, so nothing can be marked a supplier until it is planted.
var ErrWorkspaceTree = errors.New("供应商工作台菜单尚未配置，无法设为供应商")

// workspaceSubtree is every menu id at or under the workspace directories,
// empty when any of them does not exist (yet).
func (e *Suppliers) workspaceSubtree() (map[int]bool, error) {
	var dirs int64
	if err := e.Orm.Table("sys_menu").Where("menu_id IN ?", workspaceMenuIDs).
		Where("menu_type = 'M'").Count(&dirs).Error; err != nil {
		return nil, err
	}
	if dirs < int64(len(workspaceMenuIDs)) {
		return nil, ErrWorkspaceTree
	}
	// sys_menu.paths holds the materialized path ("/0/9600/..."), so one
	// LIKE per root walks its subtree without recursion.
	query := e.Orm.Table("sys_menu").Where("menu_id IN ?", workspaceMenuIDs)
	for _, id := range workspaceMenuIDs {
		query = query.Or("paths LIKE ?", fmt.Sprintf("/0/%d/%%", id))
	}
	var ids []int
	if err := query.Pluck("menu_id", &ids).Error; err != nil {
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
		return 0, ValidationError{errors.New("类型只能是供应商或总供应商（子供应商由总供应商创建）")}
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
	roleKey := models.RoleKeyPortal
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
		return 0, ValidationError{errors.New("仅总供应商可以创建子供应商")}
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
	// 子供应商穿专用角色（nasub_portal_sub）：工作台只留 添加供货/我的渠道
	// ——看不到结账记录、操作记录、折扣申请与子供应商管理。
	roleID, extra, err := e.workspaceRoleID(ctx, models.RoleKeyPortalSub)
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
		return ValidationError{errors.New("仅总供应商可以修改子供应商")}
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
			roleKey := models.RoleKeyPortal
			if req.Level == models.LevelMaster {
				roleKey = models.RoleKeyPortalMaster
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
			return ValidationError{errors.New("类型只能是供应商或总供应商（子供应商由总供应商创建）")}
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

// UnmakeSupplier drops the mark (A3's precondition) and the workspace role
// with it: only an account with no channel of its own — soft-deleted ones
// included, their records still reconcile — no live upload batch (渠道主表),
// no settlement and no sub-supplier may stop being a supplier (a master agent
// with children would orphan the family's settlement path).
func (e *Suppliers) UnmakeSupplier(ctx context.Context, id int, by int, byName string) error {
	var account struct {
		Profile    int64
		Channels   int64
		Supplies   int64
		Settlement int64
		Subs       int64
	}
	if err := e.Orm.Raw(`SELECT
		(SELECT COUNT(*) FROM nasub_portal_profile p WHERE p.user_id = ?) AS profile,
		(SELECT COUNT(*) FROM nasub_channel ch WHERE ch.owner_user_id = ?) AS channels,
		(SELECT COUNT(*) FROM nasub_supply sp WHERE sp.owner_user_id = ? AND sp.deleted_at = 0) AS supplies,
		(SELECT COUNT(*) FROM nasub_settlement s WHERE s.user_id = ?) AS settlement,
		(SELECT COUNT(*) FROM nasub_portal_profile p JOIN sys_user u2 ON u2.user_id = p.user_id
			WHERE p.level = ? AND u2.create_by = ?) AS subs`, id, id, id, id, models.LevelSub, id).
		Scan(&account).Error; err != nil {
		return err
	}
	if account.Profile == 0 {
		return ValidationError{errors.New("该用户不是供应商")}
	}
	switch {
	case account.Subs > 0:
		return ValidationError{errors.New("该总代名下还有子供应商，先移除子供应商再取消供应商身份")}
	case account.Supplies > 0:
		return ValidationError{errors.New("该供应商名下还有上传批次（渠道主表），不能取消供应商身份")}
	case account.Channels > 0:
		return ValidationError{errors.New("该供应商名下还有渠道（含已删除的），不能取消供应商身份")}
	case account.Settlement > 0:
		return ValidationError{errors.New("该供应商已有结账记录，不能取消供应商身份")}
	}
	// 摘身份与摘角色同一事务。只删档案会留下一个「能登录工作台、能过
	// Casbin 的上号白名单、却没有档案」的账号：resolveOwner 对无档案的账号
	// 按管理员自带号处理，它上出的渠道永远不出账。工作台角色置 0，与
	// 1805000000000 下线角色时同一口径——等待管理员重新分配角色；账号若已
	// 改穿别的角色，那不是工作台的角色，不动。
	err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&models.PortalProfile{}, "user_id = ?", id).Error; err != nil {
			return err
		}
		return tx.Exec("UPDATE sys_user SET role_id = 0 WHERE user_id = ? AND role_id IN "+
			"(SELECT role_id FROM sys_role WHERE role_key IN ?)", id, models.WorkbenchRoleKeys()).Error
	})
	if err != nil {
		return err
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "user.unsupplier",
		Target: "user", TargetID: fmt.Sprint(id), Success: true,
		Detail: audit.Detail{"workspace_role": "cleared"}})
	return nil
}

// RecordSettlement appends one payment against a supplier of the caller's
// chain: append-only, no update or delete path exists (design doc §4.2).
// AmountUsd is THAT payment's amount (增量口径) — 已结 reads as the rows' SUM,
// so a correction is another row, never a rewrite. A reversal row (ReversesId
// > 0) undoes an earlier row: its amount is negative, the target must be a
// normal row of the same supplier, and the reversals may never take the
// original below zero. Reversed in full, the original takes its bills back
// to unsettled（reopenSettledBills）；a partial reversal leaves them settled.
func (e *Suppliers) RecordSettlement(ctx context.Context, c channels.Caller, req dto.SettlementReq, by int, byName string) error {
	if req.AmountUsd > 1e12 || req.AmountUsd < -1e12 {
		return ValidationError{errors.New("金额须在 -10^12 至 10^12 之间")}
	}
	// 汇率随流水冻结，是自动支付金额的换算依据：量级上的手滑会把折算永久
	// 带歪且无法修正。0 = 未填（沿用旧口径），其余限 0.1–100——美元兑人民
	// 币的现实区间留足波动余地。
	if req.ExchangeRate != 0 && (req.ExchangeRate < 0.1 || req.ExchangeRate > 100) {
		return ValidationError{errors.New("汇率须在 0.1 至 100 之间（0 表示未填）")}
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
	if !c.AllData && int64(target.CreateBy) != c.UserID {
		return errors.New("用户不存在") // 404-shaped: nothing about scope is confirmed
	}
	// 结账行记在总代名下：从子供应商的行发起也一样——流水落到其总代账上，
	// 勾选的账单仍按家族校验（子行自己的弹窗只列自己名下的账单，总代行的
	// 弹窗列整个家族的，两处登记进的是同一本账）。
	settleUserId := int64(req.Id)
	if target.Level == models.LevelSub {
		settleUserId = settleOwnerOf(ctx, e.Orm, settleUserId)
	}
	// 冲销的目标、归属与可冲余额挪到事务里、锁内复核（reversalTarget）：校验
	// 留在事务外时，两个管理员（或一次双击）同时冲销同一笔都读到「已冲 0」、
	// 都过校验，原记录被冲成负数。
	var row models.Settlement
	var orig *models.Settlement
	var reopened []int
	// 勾选账单时的冻结值合计（审计与偏差守卫用）：面额、应付都由服务端从
	// 账单算出，实付金额（req.AmountUsd）是管理员录入的另一回事——两者的
	// 差有多少，这里必须留下可对账的数字。
	var billFace, billPayable float64
	err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 并发结账串行化：锁住该供应商的用户行，两个管理员同时登记时
		// 不会把同一批账单结算两次。SQLite（测试基座）无 FOR UPDATE，
		// 单写连接天然串行。
		if tx.Dialector.Name() != "sqlite" {
			var locked int
			if rerr := tx.Raw("SELECT user_id FROM sys_user WHERE user_id = ? FOR UPDATE", settleUserId).Scan(&locked).Error; rerr != nil {
				return rerr
			}
		}
		if req.ReversesId > 0 {
			target, rerr := reversalTarget(tx, req.ReversesId, settleUserId, req.AmountUsd)
			if rerr != nil {
				return rerr
			}
			orig = target
		}
		// 勾选的批次账单：必须整个属于该家族且仍是未结算（给总代结账时，名下
		// 子供应商的账单一并勾选），全有或全无——少一条就整笔拒绝，不做部分
		// 结算。本笔的消耗与面额由服务端从这些账单的冻结值算出，前端不传。
		used, face := 0.0, 0.0
		if len(req.BillIds) > 0 {
			if req.ReversesId > 0 {
				return ValidationError{errors.New("冲销不能同时勾选账单")}
			}
			billIds := uniqueIDs(req.BillIds)
			family := familyUserIDs(ctx, tx, settleUserId)
			var sums struct {
				N       int64
				Face    float64
				Payable float64
			}
			if serr := tx.WithContext(ctx).Model(&models.SettleBill{}).
				Where("id IN ? AND supply_id > 0 AND owner_user_id IN ? AND status = ?",
					billIds, family, models.BillUnsettled).
				Select("COUNT(*) AS n, COALESCE(SUM(face_usd), 0) AS face, COALESCE(SUM(payable_usd), 0) AS payable").
				Scan(&sums).Error; serr != nil {
				return serr
			}
			if int(sums.N) != len(billIds) {
				return ValidationError{errors.New("勾选的账单不存在、不属于该供应商或已结算")}
			}
			used, face = quantize6(sums.Face), quantize6(sums.Payable)
			billFace, billPayable = used, face
			req.BillIds = billIds
		} else {
			req.BillIds = nil
		}
		row = models.Settlement{UserId: int(settleUserId), AmountUsd: quantize6(req.AmountUsd),
			UsedUsd: used, SettleUsd: face, ExchangeRate: req.ExchangeRate,
			Note: strings.TrimSpace(req.Note), PaidAt: paidAt, ReversesId: req.ReversesId}
		row.CreateBy = by
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		if len(req.BillIds) > 0 {
			// 带状态条件的批量更新：仍是未结算的才翻，影响行数必须等于勾选数
			// ——被别处抢先结算一条就整笔回滚。
			q := tx.Model(&models.SettleBill{}).Where("id IN ? AND status = ?", req.BillIds, models.BillUnsettled).
				Updates(map[string]any{"status": models.BillSettled,
					"settlement_id": row.Id, "settled_at": time.Now().Unix()})
			if q.Error != nil {
				return q.Error
			}
			if q.RowsAffected != int64(len(req.BillIds)) {
				return ValidationError{errors.New("勾选的账单已被结算，请刷新后重试")}
			}
		}
		if orig != nil {
			// 全额冲销的原记录结清过哪些账单，哪些就回到未结算（部分冲销不动）
			ids, rerr := reopenSettledBills(tx, orig)
			if rerr != nil {
				return rerr
			}
			reopened = ids
		}
		return nil
	})
	if err != nil {
		return err
	}
	detail := audit.Detail{"user_id": req.Id, "settle_user_id": settleUserId, "amount_usd": req.AmountUsd,
		"paid_at": req.PaidAt, "reverses_id": req.ReversesId, "bills": req.BillIds}
	// 偏差守卫（软）：实付金额是录入值，与勾选账单的冻结应付可能差出录入
	// 误差或折扣调整，超过 1% + 1 分就在服务端日志里留下标记——审计行里有
	// 账单面额与应付，事后可对；不拒绝登记（实付与面额本就可以不同）。
	if len(req.BillIds) > 0 {
		detail["bill_face"] = billFace
		detail["bill_payable"] = billPayable
		if dev := math.Abs(req.AmountUsd - billPayable); dev > 0.01*math.Abs(billPayable)+0.01 {
			log.Printf("WARN nasub settlement: amount %.6f deviates from the bills' payable %.6f by %.6f (user %d, by %d)",
				req.AmountUsd, billPayable, dev, settleUserId, by)
		}
	}
	if len(reopened) > 0 {
		detail["reopened_bills"] = reopened
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "settlement.create",
		Target: "settlement", TargetID: fmt.Sprint(row.Id), Success: true, Detail: detail})
	return nil
}

// reversalTarget checks the row a reversal undoes, on the tx that holds the
// supplier's lock: the amount must be negative, the target a normal row of
// that supplier (a reversal is never reversed — undo the original), and with
// this reversal the reversed total may not pass the original. 在锁内读：并发
// 的两次冲销串行过这里，后到的看得到先到的那一行。
func reversalTarget(tx *gorm.DB, reversesID int, settleUserID int64, amount float64) (*models.Settlement, error) {
	if amount >= 0 {
		return nil, ValidationError{errors.New("冲销金额须为负数")}
	}
	var orig models.Settlement
	if err := tx.First(&orig, "id = ?", reversesID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ValidationError{errors.New("被冲销的记录不存在")}
		}
		return nil, err
	}
	if orig.UserId != int(settleUserID) {
		return nil, ValidationError{errors.New("被冲销的记录不属于该供应商")}
	}
	if orig.ReversesId != 0 {
		return nil, ValidationError{errors.New("冲销记录不能再被冲销，请冲销原记录")}
	}
	var reversed float64
	if err := tx.Model(&models.Settlement{}).
		Where("reverses_id = ?", reversesID).
		Select("COALESCE(SUM(amount_usd), 0)").Scan(&reversed).Error; err != nil {
		return nil, err
	}
	// 全额冲销必须精确可行：req 的金额经 JSON 浮点、remaining 经 DECIMAL
	// 读回，两条路径的同一十进制值可能差一个 ulp，严格 > 会把全额冲销误判
	// 为超额。容差按相对尺度取（reopenSettledBills 同款）：固定 1e-9 在
	// 10^12 量级连一个 ulp 都盖不住，大额全额冲销会被"超过可冲销余额"误拒。
	if remaining := orig.AmountUsd + reversed; -amount > remaining+1e-9*math.Max(1, math.Abs(orig.AmountUsd)) {
		return nil, ValidationError{fmt.Errorf("冲销金额超过原记录可冲销余额（剩 %.2f）", remaining)}
	}
	return &orig, nil
}

// reopenSettledBills puts the batch bills a settlement settled back to
// unsettled — once that settlement is reversed in full. 冲正一笔结账，被它
// 结清的账单就重新欠着：此前只有「未结→已结」一个方向，全额冲销后账单仍
// 挂在原流水上算已结算——待结被低估，这些账单也没法再被勾选。部分冲销
// （折让调整）不动账单：消耗仍算已结，只是钱少了。存量渠道口径的账单
// （supply_id = 0）勾选框里不列、结算不回它们，保持为那笔流水的只读痕迹。
// 调用时本次冲销行已落库：净额归零即全额。Answers the bill ids reopened.
func reopenSettledBills(tx *gorm.DB, orig *models.Settlement) ([]int, error) {
	var reversed float64
	if err := tx.Model(&models.Settlement{}).
		Where("reverses_id = ?", orig.Id).
		Select("COALESCE(SUM(amount_usd), 0)").Scan(&reversed).Error; err != nil {
		return nil, err
	}
	// 「归零」按相对容差判：金额到 10^12 时浮点的表示误差已超过固定的 1e-9。
	if remaining := orig.AmountUsd + reversed; math.Abs(remaining) > 1e-9*math.Max(1, math.Abs(orig.AmountUsd)) {
		return nil, nil
	}
	var ids []int
	if err := tx.Model(&models.SettleBill{}).
		Where("settlement_id = ? AND status = ? AND supply_id > 0", orig.Id, models.BillSettled).
		Order("id").Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	q := tx.Model(&models.SettleBill{}).
		Where("id IN ? AND status = ?", ids, models.BillSettled).
		Updates(map[string]any{"status": models.BillUnsettled, "settlement_id": 0, "settled_at": nil})
	if q.Error != nil {
		return nil, q.Error
	}
	if q.RowsAffected != int64(len(ids)) {
		return nil, ValidationError{errors.New("账单状态已变更，请刷新后重试")}
	}
	return ids, nil
}

// uniqueIDs answers ids without duplicates and without non-positive values:
// the bill count the settle transaction checks against must be the count of
// distinct rows it can flip.
func uniqueIDs(ids []int) []int {
	out := make([]int, 0, len(ids))
	seen := make(map[int]bool, len(ids))
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// ── 供应商/子供应商账号启停 ────────────────────────────────────────
//
// 状态落在 sys_user.status（"2" 启用 / "1" 停用）：框架登录按
// status = '2' 取账号（common/middleware/handler/login.go），停用即登录被
// 拒；已签发的 JWT 由工作台路由上的 ActiveGuard 每请求复核（JWT 无吊销，
// 滑续期会让旧令牌一直活着）。只翻账号状态：角色、档案、账单与结算一律
// 不动——启停是入场券，不是账务操作。停用供应商不级联子供应商（各自独立
// 管理），停用子供应商不动总代。

// SetSupplierStatus 管理员启停一个供应商/总代账号（创建链可达 + AllData 调
// 用者不得停自己）。
func (e *Suppliers) SetSupplierStatus(ctx context.Context, c channels.Caller, userID int, enabled bool, by int, byName string) error {
	if err := e.gateSupplier(ctx, c, userID); err != nil {
		return err
	}
	if userID == int(c.UserID) {
		return ValidationError{errors.New("不能停用当前登录账号")}
	}
	return setAccountStatus(ctx, e.Orm, userID, enabled, by, byName, "supplier.status")
}

// SetSubSupplierStatus 总代启停一名名下子供应商（层级 + create_by 双校验，
// 与 CreateSubSupplier 的可达口径一致）。
func (e *Suppliers) SetSubSupplierStatus(ctx context.Context, caller int64, userID int, enabled bool, byName string) error {
	if profileLevelOf(ctx, e.Orm, caller) != models.LevelMaster {
		return ValidationError{errors.New("仅总供应商可以管理子供应商")}
	}
	var row struct {
		N int64
	}
	if err := e.Orm.Raw(`SELECT COUNT(*) AS n FROM nasub_portal_profile p
		JOIN sys_user u2 ON u2.user_id = p.user_id
		WHERE p.user_id = ? AND p.level = ? AND u2.create_by = ?`,
		userID, models.LevelSub, caller).Scan(&row).Error; err != nil {
		return err
	}
	if row.N == 0 {
		return ValidationError{errors.New("子供应商不存在或不归属本总代")}
	}
	return setAccountStatus(ctx, e.Orm, userID, enabled, int(caller), byName, "sub.supplier_status")
}

// setAccountStatus 翻 sys_user.status 一行并审计。先读后写：MySQL 的
// UPDATE 对同值行置 RowsAffected=0，直接写会把「幂等重放」（开关双击/前端
// 重试）误判成「用户不存在」——sqlite 恰好相反，测试基座抓不到这个分叉。
// 状态已等于目标即幂等成功；真正翻转才落审计。
func setAccountStatus(ctx context.Context, orm *gorm.DB, userID int, enabled bool, by int, byName, action string) error {
	status := "1"
	if enabled {
		status = "2"
	}
	var n int64
	if err := orm.WithContext(ctx).Raw(`SELECT COUNT(*) FROM sys_user WHERE user_id = ?`, userID).Scan(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return ValidationError{errors.New("用户不存在")}
	}
	var cur struct {
		Status string
	}
	if err := orm.WithContext(ctx).Raw(`SELECT status FROM sys_user WHERE user_id = ?`, userID).Scan(&cur).Error; err != nil {
		return err
	}
	if cur.Status == status {
		return nil
	}
	if res := orm.WithContext(ctx).Model(&adminmodels.SysUser{}).
		Where("user_id = ?", userID).Update("status", status); res.Error != nil {
		return res.Error
	}
	_ = audit.Write(ctx, orm, audit.Record{ActorID: by, ActorName: byName, Action: action,
		Target: "user", TargetID: fmt.Sprint(userID), Success: true,
		Detail: audit.Detail{"enabled": enabled}})
	return nil
}

// ListSettlements answers one page of a supplier's payments, newest first,
// filtered by an optional [start, end) window in Unix seconds (the dialog's
// date filter).

// itemsBySettlement loads the frozen lines of the given settlements, grouped
// by settlement id — the payment list's trail. Three kinds ride along, each
// marked by Kind: the batch bills the settlement cleared, the channel-grain
// bills of the pre-batch era, and the older frozen settlement_item rows.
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
		out[it.SettlementId] = append(out[it.SettlementId], dto.SettlementItemRow{Kind: "item",
			ChannelId: it.ChannelId, Name: it.ChannelName, Template: it.TemplateName, Pool: it.PoolName,
			FaceUsd: it.FaceUsd, Rate: it.Rate, PayableUsd: it.PayableUsd,
			WindowStart: it.WindowStart, WindowEnd: it.WindowEnd})
	}
	var bills []models.SettleBill
	if err := orm.WithContext(ctx).Where("settlement_id IN ?", ids).
		Order("bill_date DESC, id").Find(&bills).Error; err != nil {
		return out
	}
	for _, b := range bills {
		it := dto.SettlementItemRow{Kind: "channel", BillId: b.Id, BillDate: b.BillDate,
			ChannelId: b.ChannelId, Name: b.ChannelName, Template: b.TemplateName, Pool: b.PoolName,
			FaceUsd: b.FaceUsd, Rate: b.Rate, PayableUsd: b.PayableUsd,
			WindowStart: b.WindowStart, WindowEnd: b.WindowEnd}
		if b.SupplyId > 0 {
			it = dto.SettlementItemRow{Kind: "supply", BillId: b.Id, BillDate: b.BillDate,
				SupplyId: b.SupplyId, Name: b.SupplyLabel, Type: b.Type, Group: b.GroupName,
				ChannelCount: b.ChannelCount,
				FaceUsd:      b.FaceUsd, Rate: b.Rate, PayableUsd: b.PayableUsd,
				WindowStart: b.WindowStart, WindowEnd: b.WindowEnd}
		}
		out[b.SettlementId] = append(out[b.SettlementId], it)
	}
	return out
}

func (e *Suppliers) ListSettlements(ctx context.Context, c channels.Caller, userID int, q dto.SettlementsGetPageReq, list *[]dto.SettlementRow, count *int64) (sumUsd float64, err error) {
	var target struct {
		Profile  int64
		CreateBy int
		Level    int
	}
	if err := e.Orm.Raw(`SELECT
		(SELECT COUNT(*) FROM nasub_portal_profile p WHERE p.user_id = ?) AS profile,
		u.create_by, COALESCE(p2.level, 1) AS level
		FROM sys_user u LEFT JOIN nasub_portal_profile p2 ON p2.user_id = u.user_id
		WHERE u.user_id = ?`, userID, userID).Scan(&target).Error; err != nil {
		return 0, err
	}
	if target.Profile == 0 {
		return 0, errors.New("所选用户不是供应商")
	}
	if !c.AllData && int64(target.CreateBy) != c.UserID {
		return 0, errors.New("用户不存在")
	}
	// 子供应商的结账记录读的是同一本家族账：结算行记在总代名下，从子行
	// 打开的记录与登记走同一条河（读其总代的流水），口径与登记结账一致。
	readUserId := int64(userID)
	if target.Level == models.LevelSub {
		readUserId = settleOwnerOf(ctx, e.Orm, readUserId)
	}
	base := func() *gorm.DB {
		db := e.Orm.WithContext(ctx).Where("user_id = ?", readUserId)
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
	revs := reversalSums(ctx, e.Orm, readUserId)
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
// created otherwise; a supplier caller gets the family's rows -- itself plus
// its sub-suppliers, the same breadth its channels page shows), filtered by
// account/nickname fuzz and a [start, end) window in Unix seconds, newest
// first. sumUsd is the window's net total (all filtered rows, reversals
// deducted). 登记人（by）只下发给后台：结账由平台登记，登记账号是内部面。
func (e *Suppliers) ListAllSettlements(ctx context.Context, c channels.Caller, q dto.SettlementsAllGetPageReq, list *[]dto.SettlementAllRow, count *int64) (sumUsd float64, err error) {
	base := func() *gorm.DB {
		db := e.Orm.Table("nasub_settlement s").
			Joins("JOIN sys_user u ON u.user_id = s.user_id")
		if c.Supplier {
			// 家族口径：总代的视野覆盖名下子供应商（与渠道页 Caller.Scope 同宽）；
			// FamilyOf 恒含本人，空数组只可能是未带家族信息的调用方，退回仅本人。
			if len(c.FamilyUserIDs) > 0 {
				db = db.Where("s.user_id IN ?", c.FamilyUserIDs)
			} else {
				db = db.Where("s.user_id = ?", c.UserID)
			}
		} else if !c.AllData {
			db = db.Where("s.create_by = ?", c.UserID)
		}
		if u := strings.TrimSpace(q.Username); u != "" {
			db = db.Where("u.username LIKE ? ESCAPE '\\'", "%"+channels.EscapeLike(u)+"%")
		}
		if n := strings.TrimSpace(q.NickName); n != "" {
			db = db.Where("u.nick_name LIKE ? ESCAPE '\\'", "%"+channels.EscapeLike(n)+"%")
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
	// paid_at/made_at 拿裸列、COALESCE 在 Go 里做——表达式列在 sqlite 里是
	// 字符串，扫不进 time.Time（测试库跑不了这条查询）。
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
		PaidAt       *time.Time
		By           string
	}
	if err = base().
		Select("s.id, s.user_id, u.username, u.nick_name, s.amount_usd, " +
			// 消耗列沿用历史列名 face_usd：别名成 used_usd 才能对上扫描字段
			"s.face_usd AS used_usd, s.settle_usd, s.exchange_rate, s.note, s.reverses_id, " +
			// reversed：该行已被冲销的额度（正数；冲销行为负，取反即抵扣额）。
			// 净额 = amount − reversed，原行自身带标记，避免 +X 与 -X 被当两笔加总
			"(SELECT COALESCE(-SUM(s2.amount_usd), 0) FROM nasub_settlement s2 WHERE s2.reverses_id = s.id) AS reversed, " +
			"s.created_at AS created_at, s.paid_at AS paid_at, " +
			"COALESCE((SELECT su.username FROM sys_user su WHERE su.user_id = s.create_by), '') AS `by`").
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
		// by（登记人）是平台侧账号：供应商调用不下发（工作台旧页本就无此列）
		by := r.By
		if c.Supplier {
			by = ""
		}
		// made_at 为期间口径：补记的款显示它自己的期间时间
		madeAt := r.CreatedAt
		if r.PaidAt != nil {
			madeAt = *r.PaidAt
		}
		*list = append(*list, dto.SettlementAllRow{
			Id: r.Id, UserId: r.UserId, Username: r.Username, NickName: r.NickName,
			AmountUsd: r.AmountUsd, UsedUsd: r.UsedUsd, SettleUsd: r.SettleUsd, ExchangeRate: r.ExchangeRate,
			Note: r.Note, ReversesId: r.ReversesId, Reversed: r.Reversed,
			CreatedAt: r.CreatedAt.Unix(), By: by, MadeAt: madeAt.Unix(),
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
