package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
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
	"go-admin/app/nasub/service/newapi"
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
	if err := base().
		Select("u.user_id AS user_id, u.username, u.nick_name, u.status, u.create_by, " +
			// CAST：datetime(3) 上 UNIX_TIMESTAMP 返回小数（1795012752.000），
			// 扫进 int64 会失败
			"CAST(UNIX_TIMESTAMP(p.created_at) AS SIGNED) AS made_at, " +
			"(SELECT COUNT(*) FROM nasub_channel ch WHERE ch.owner_user_id = u.user_id) AS channels, " +
			// 已结 = 流水合计（增量口径；此前取最新一条的累计语义与结账
			// 记录弹窗的求和互相矛盾——结算分析 P0①）
			"(SELECT COALESCE(SUM(s.amount_usd), 0) FROM nasub_settlement s WHERE s.user_id = u.user_id) AS settlement").
		Order("u.user_id").
		Limit(q.GetPageSize()).
		Offset((q.GetPageIndex() - 1) * q.GetPageSize()).
		Scan(list).Error; err != nil {
		return err
	}
	// 已用/待结按行补齐：与对账同口径（含软删渠道，live 优先快照兜底）。
	// 每行一次 LiveUsageOf——号池级配额缓存摊薄后，一页十来个供应商可承受。
	for i := range *list {
		used := usageOf(ctx, e.Orm, (*list)[i].UserId)
		(*list)[i].Used = used
		(*list)[i].Pending = used - (*list)[i].Settlement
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
// live log sums first, the snapshot columns whole as the fallback, soft-deleted
// channels included — without the payment rows: the list page's lighter read.
func usageOf(ctx context.Context, orm *gorm.DB, userID int) (usd float64) {
	if total, live := channels.LiveUsageOf(ctx, orm, runtime.Pools(), int64(userID)); live {
		return float64(total) * homeUnitUsd()
	}
	var sum float64
	if err := orm.WithContext(ctx).Unscoped().Model(&models.Channel{}).
		Where("owner_user_id = ?", userID).
		Select("COALESCE(SUM(cached_used_quota), 0)").Scan(&sum).Error; err != nil {
		return 0
	}
	return sum * homeUnitUsd()
}

// Reconciliation answers one supplier's settlement figures for the admin-side
// dialog: the same numbers the supplier's own page shows (reconciliationOf),
// behind the same creator-chain gate the payments read applies.
func (e *Suppliers) Reconciliation(ctx context.Context, c channels.Caller, userID int, out *dto.OwnSettlements) error {
	if err := e.gateSupplier(ctx, c, userID); err != nil {
		return err
	}
	return reconciliationOf(ctx, e.Orm, int64(userID), out)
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

// Statement answers one supplier's period bill: the reconciliation figures,
// the payments whose period falls in [start, end) (reversals included), and
// each channel's usage over that window from the log store's per-channel
// aggregation. Pools that could not answer are named in Degraded — the period
// figure is then a partial one, and the bill says so rather than lie.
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

	pays, usage, rates, degraded, ms, err := periodFigures(ctx, e.Orm, userID, start, end)
	if err != nil {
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

	out.Channels, out.PeriodUsedUsd, out.PeriodPayableUsd = channelRows(ctx, e.Orm, ms, usage, rates)
	out.Degraded = degraded
	return nil
}

// channelRows renders the per-channel bill lines (face, rate, payable) from a
// periodFigures result, payable-desc so the settle dialog's checkbox list
// leads with the big numbers. Statement renders the bill; SettleItems feeds
// the dialog's checkboxes — both must price identically, hence one helper.
func channelRows(ctx context.Context, orm *gorm.DB, ms []channels.Mapping, usage map[int]int64, rates map[int]float64) (rows []dto.StatementChannel, faceTotal, payableTotal float64) {
	unit := homeUnitUsd()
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
	for _, m := range ms {
		quota, ok := usage[m.ChannelID]
		if !ok || quota == 0 {
			continue
		}
		rate := rates[m.ChannelID]
		face := float64(quota) * unit
		row := dto.StatementChannel{ChannelId: m.ChannelID, Name: m.Name, UsedUsd: face,
			Rate: rate, PayableUsd: face * rate}
		if m.TemplateID != nil {
			row.Template = tplNames[*m.TemplateID]
		}
		if pools != nil && len(m.Placements) > 0 {
			if p := pools.Get(m.Placements[0].PoolID); p != nil {
				row.Pool = p.Name
			}
		}
		rows = append(rows, row)
		faceTotal += row.UsedUsd
		payableTotal += row.PayableUsd
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].PayableUsd > rows[j].PayableUsd })
	return rows, faceTotal, payableTotal
}

// SettleItems answers the settle dialog's per-channel lines: every channel
// (0-usage included) with its face usage since its own watermark (剩余结款
// 的面额部分), the all-time usage (当前消耗), the current rate, the payable
// and when it was last settled. Filterable by name/pool/template and paged —
// FaceTotal/PayableTotal always cover the WHOLE filtered set, so the footer
// totals stay stable across pages.
func (e *Suppliers) SettleItems(ctx context.Context, c channels.Caller, userID int, q dto.SettleItemsReq, out *dto.SettleItemsResp) error {
	if err := e.gateSupplier(ctx, c, userID); err != nil {
		return err
	}
	ms, err := channels.Mappings(ctx, e.Orm, channels.Filter{UserID: int64(userID), Lean: true, IncludeDeleted: true})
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
	wm := channelWatermarks(ctx, e.Orm, userID)
	name := strings.TrimSpace(q.Name)
	filtered := make([]dto.SettlementItemRow, 0, len(lines))
	for _, l := range lines {
		if name != "" && !strings.Contains(l.ChannelName, name) {
			continue
		}
		if q.PoolId > 0 && l.PoolId != q.PoolId {
			continue
		}
		if q.TemplateId > 0 && l.TemplateId != q.TemplateId {
			continue
		}
		if w, ok := wm[l.ChannelId]; ok {
			l.Watermark = w
		}
		out.FaceTotal += l.FaceUsd
		out.PayableTotal += l.PayableUsd
		filtered = append(filtered, l)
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

// periodFigures answers the period half of a bill: the payments whose period
// falls in [start, end) (COALESCE(paid_at, created_at), newest first), each
// channel's usage over the window (home-unit quota, reconciliation 口径 with
// soft-deleted channels in), each channel's 结算折扣 (its template's settle
// rate, 1 = face), the pools that could not answer, and the mappings the
// usage is keyed by. Statement renders it; Confirm and the settle figures
// freeze it. 应付 = 面额 × 折扣 — 面额 never changes, the rate rides along.
func periodFigures(ctx context.Context, orm *gorm.DB, userID int, start, end int64) (
	pays []models.Settlement, usage map[int]int64, rates map[int]float64, degraded []string, ms []channels.Mapping, err error) {
	if err = orm.WithContext(ctx).Where("user_id = ?", userID).
		Where("COALESCE(paid_at, created_at) >= ?", time.Unix(start, 0)).
		Where("COALESCE(paid_at, created_at) < ?", time.Unix(end, 0)).
		Order("id DESC").Limit(1000).Find(&pays).Error; err != nil {
		return
	}
	if ms, err = channels.Mappings(ctx, orm, channels.Filter{UserID: int64(userID), Lean: true, IncludeDeleted: true}); err != nil {
		return
	}
	var notices channels.Notices
	usage, notices, err = channels.ChannelUsage(ctx, newapi.Filter{Start: start, End: end}, ms)
	if err != nil {
		return
	}
	tplRates := map[int64]float64{}
	if ts, terr := channels.ListTemplates(ctx, orm, false); terr == nil {
		for _, t := range ts {
			tplRates[t.ID] = t.SettleRate
		}
	}
	// 定价查找：渠道覆盖 > 模板 > 1（每个人的每个渠道可各自定价）
	rates = make(map[int]float64, len(ms))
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
	for _, d := range notices.Degraded {
		if d.Name != "" {
			degraded = append(degraded, d.Name)
		} else {
			degraded = append(degraded, fmt.Sprintf("#%d", d.PoolID))
		}
	}
	return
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
		if remaining := orig.AmountUsd + reversed; -req.AmountUsd > remaining {
			return ValidationError{fmt.Errorf("冲销金额超过原记录可冲销余额（剩 %.2f）", remaining)}
		}
	}
	// 渠道明细先行计算（只读，与弹窗预览共用 settlementLines 一条定价路径），
	// 再与结账行同事务落库：明细由服务端按每渠道水位冻结，永不更新。
	var lines []dto.SettlementItemRow
	if len(req.ChannelIds) > 0 {
		ms, merr := channels.Mappings(ctx, e.Orm, channels.Filter{UserID: int64(req.Id), Lean: true, IncludeDeleted: true})
		if merr != nil {
			return merr
		}
		tplRates := map[int64]float64{}
		if ts, terr := channels.ListTemplates(ctx, e.Orm, false); terr == nil {
			for _, t := range ts {
				tplRates[t.ID] = t.SettleRate
			}
		}
		var lerr error
		lines, _, lerr = settlementLines(ctx, e.Orm, int64(req.Id), req.ChannelIds, ms, tplRates)
		if lerr != nil {
			return lerr
		}
		if len(lines) == 0 {
			return ValidationError{errors.New("勾选的渠道在结算窗口内没有消耗，无明细可记录")}
		}
	}
	var row models.Settlement
	err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row = models.Settlement{UserId: req.Id, AmountUsd: req.AmountUsd, Note: strings.TrimSpace(req.Note), PaidAt: paidAt, ReversesId: req.ReversesId}
		row.CreateBy = by
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		for i := range lines {
			it := models.SettlementItem{SettlementId: row.Id, ChannelId: lines[i].ChannelId,
				ChannelName: lines[i].ChannelName, TemplateName: lines[i].TemplateName,
				PoolName: lines[i].PoolName, FaceUsd: lines[i].FaceUsd, Rate: lines[i].Rate,
				PayableUsd: lines[i].PayableUsd, WindowStart: lines[i].WindowStart, WindowEnd: lines[i].WindowEnd}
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
// channelWatermarks answers each channel's settlement watermark: the window
// end of the newest settlement item whose settlement is NOT reversed — usage
// before the watermark is already covered by that payment. A channel never
// settled has no entry (its window starts at zero).
func channelWatermarks(ctx context.Context, orm *gorm.DB, userID int) map[int]int64 {
	type row struct {
		ChannelId int
		Wm        int64
	}
	var rows []row
	if err := orm.WithContext(ctx).Raw(`
		SELECT i.channel_id, MAX(i.window_end) AS wm
		FROM nasub_settlement_item i
		JOIN nasub_settlement s ON s.id = i.settlement_id
		WHERE s.user_id = ? AND s.reverses_id = 0 AND s.deleted_at = 0
		GROUP BY i.channel_id`, userID).Scan(&rows).Error; err != nil {
		return map[int]int64{}
	}
	out := make(map[int]int64, len(rows))
	for _, r := range rows {
		out[r.ChannelId] = r.Wm
	}
	return out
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

// settlementLines computes the frozen per-channel lines for the given
// channels at "now": face usage since the channel's own watermark (its last
// covered window end), the current rate, and the payable. Channels with no
// usage in their window are skipped. This is the single pricing path the
// settle dialog previews and RecordSettlement freezes — they can never
// disagree.
// settlementLines computes the per-channel settle lines for the given
// channels (all of ms when ids is empty) — the settle dialog's table. Every
// channel gets a line (includeZero keeps the zero-usage ones so the dialog
// lists ALL channels): FaceAllUsd = all-time usage (当前消耗), FaceUsd =
// usage since the channel's own watermark (the 未结部分), PayableUsd =
// Face × rate (剩余结款). total is the sum of remaining payables.
func settlementLines(ctx context.Context, orm *gorm.DB, userID int64, ids []int, ms []channels.Mapping, tplRates map[int64]float64) ([]dto.SettlementItemRow, float64, error) {
	wm := channelWatermarks(ctx, orm, int(userID))
	groups := map[int64][]channels.Mapping{}
	var starts []int64
	for _, m := range ms {
		if len(ids) > 0 && !slices.Contains(ids, m.ChannelID) {
			continue
		}
		end := wm[m.ChannelID]
		groups[end] = append(groups[end], m)
		if !slices.Contains(starts, end) {
			starts = append(starts, end)
		}
	}
	rates := currentRates(ms, tplRates)
	now := time.Now().Unix()
	unit := homeUnitUsd()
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
	out := make([]dto.SettlementItemRow, 0, len(ms))
	total := 0.0
	for _, start := range starts {
		group := groups[start]
		usage, _, err := channels.ChannelUsage(ctx, newapi.Filter{Start: start, End: now}, group)
		if err != nil {
			return nil, 0, err
		}
		usageAll, _, err := channels.ChannelUsage(ctx, newapi.Filter{Start: 0, End: now}, group)
		if err != nil {
			return nil, 0, err
		}
		for _, m := range group {
			quota, ok := usage[m.ChannelID]
			if !ok {
				quota = 0
			}
			quotaAll, okAll := usageAll[m.ChannelID]
			if !okAll {
				quotaAll = 0
			}
			rate := rates[m.ChannelID]
			face := float64(quota) * unit
			var poolId int64
			var poolName string
			if pools != nil && len(m.Placements) > 0 {
				poolId = m.Placements[0].PoolID
				if p := pools.Get(poolId); p != nil {
					poolName = p.Name
				}
			}
			row := dto.SettlementItemRow{ChannelId: m.ChannelID, ChannelName: m.Name,
				PoolId: poolId, PoolName: poolName, FaceUsd: face, FaceAllUsd: float64(quotaAll) * unit, Rate: rate,
				PayableUsd: face * rate, WindowStart: start, WindowEnd: now}
			if m.TemplateID != nil {
				row.TemplateId = *m.TemplateID
				row.TemplateName = tplNames[*m.TemplateID]
			}
			out = append(out, row)
			total += row.PayableUsd
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PayableUsd > out[j].PayableUsd })
	return out, total, nil
}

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
	if err = base().
		Select("s.id, s.user_id, u.username, u.nick_name, s.amount_usd, s.note, s.reverses_id, " +
		// reversed：该行已被冲销的额度（正数；冲销行为负，取反即抵扣额）。
		// 净额 = amount − reversed，原行自身带标记，避免 +X 与 -X 被当两笔加总
		"(SELECT COALESCE(-SUM(s2.amount_usd), 0) FROM nasub_settlement s2 WHERE s2.reverses_id = s.id) AS reversed, " +
			"CAST(UNIX_TIMESTAMP(s.created_at) AS SIGNED) AS created_at, " +
			"COALESCE((SELECT su.username FROM sys_user su WHERE su.user_id = s.create_by), '') AS `by`, " +
			// made_at 为期间口径：补记的款显示它自己的期间时间
			"CAST(UNIX_TIMESTAMP(COALESCE(s.paid_at, s.created_at)) AS SIGNED) AS made_at").
		Order("s.id DESC").
		Limit(q.GetPageSize()).
		Offset((q.GetPageIndex() - 1) * q.GetPageSize()).
		Scan(list).Error; err != nil {
		return
	}
	// 明细回溯：本页每笔结账覆盖的渠道行
	ids := make([]int, len(*list))
	for i, r := range *list {
		ids[i] = r.Id
	}
	items := itemsBySettlement(ctx, e.Orm, ids)
	for i := range *list {
		(*list)[i].Items = items[(*list)[i].Id]
	}
	// 窗口净额合计（全部筛选内行，非仅本页）：对账页的合计条
	err = base().Select("COALESCE(SUM(s.amount_usd), 0)").Scan(&sumUsd).Error
	return
}
