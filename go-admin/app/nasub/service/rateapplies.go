package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// RateApplies is the special-discount application flow: a supplier applies
// for a rate on one ENABLED CHANNEL GROUP（折扣与渠道分组挂钩）， an admin
// approves or rejects it. An approved application prices every channel of
// the applicant whose template is bound to that group from the next daily
// bill on (channels.EffectiveRates reads the latest approved row of the
// (owner, channel group) pair). The rows are append-only history — reviewing
// never rewrites the applied rate.
type RateApplies struct {
	service.Service
}

// List answers one page of ALL applications (admin side), filtered by
// status, channel group and applicant (fuzzy): all of them on data scope 1,
// the ones whose applicant the caller created otherwise — the same reach
// the supplier list uses.
func (e *RateApplies) List(ctx context.Context, c channels.Caller, q dto.RateAppliesGetPageReq, list *[]dto.RateApplyView, count *int64) error {
	base := func() *gorm.DB {
		db := e.Orm.Table("nasub_rate_apply ra")
		if !c.AllData {
			db = db.Where("ra.owner_user_id IN (SELECT u2.user_id FROM sys_user u2 WHERE u2.create_by = ?)", c.UserID)
		}
		if q.Status > 0 {
			db = db.Where("ra.status = ?", q.Status)
		}
		if q.ChannelGroupId > 0 {
			db = db.Where("ra.channel_group_id = ?", q.ChannelGroupId)
		}
		if u := strings.TrimSpace(q.Username); u != "" {
			db = db.Where("ra.owner_user_id IN (SELECT u3.user_id FROM sys_user u3 WHERE u3.username LIKE ? ESCAPE '\\')", "%"+channels.EscapeLike(u)+"%")
		}
		return db
	}
	if err := base().Count(count).Error; err != nil {
		return err
	}
	rows, err := e.loadRows(ctx, base, q.GetPageIndex(), q.GetPageSize())
	if err != nil {
		return err
	}
	*list = rows
	return nil
}

// Reachable is the chain gate of Review: the list above answers the
// applications whose applicant the caller created unless they see all data,
// so those are the only ones they may approve or reject. Any other id reads
// like a missing application. Review itself takes the actor by id, so the
// API layer asks this first — the list was scoped, the review was not.
func (e *RateApplies) Reachable(ctx context.Context, c channels.Caller, applyID int) error {
	if c.AllData {
		return nil
	}
	var mine int64
	if err := e.Orm.WithContext(ctx).Raw(`SELECT COUNT(*) FROM nasub_rate_apply ra
		JOIN sys_user u ON u.user_id = ra.owner_user_id
		WHERE ra.id = ? AND u.create_by = ?`, applyID, c.UserID).Scan(&mine).Error; err != nil {
		return err
	}
	if mine == 0 {
		return ValidationError{errors.New("申请不存在")}
	}
	return nil
}

// Own answers the caller's applications (portal side), newest first, each
// carrying the channel group's CURRENT effective rate for them.
func (e *RateApplies) Own(ctx context.Context, caller int64, q dto.OwnRateAppliesGetPageReq, list *[]dto.RateApplyView, count *int64) error {
	base := func() *gorm.DB {
		db := e.Orm.WithContext(ctx).Table("nasub_rate_apply ra").Where("ra.owner_user_id = ?", caller)
		if q.Status > 0 {
			db = db.Where("ra.status = ?", q.Status)
		}
		if q.ChannelGroupId > 0 {
			db = db.Where("ra.channel_group_id = ?", q.ChannelGroupId)
		}
		return db
	}
	if err := base().Count(count).Error; err != nil {
		return err
	}
	rows, err := e.loadRows(ctx, base, q.GetPageIndex(), q.GetPageSize())
	if err != nil {
		return err
	}
	// 生效折扣已由 loadRows 统一解析（最新通过申请 > 总代家族 > 分组折扣 > 1）。
	*list = rows
	return nil
}

// OwnGroups answers the discount view the portal page opens with: one row per
// ENABLED channel group — the rows only concern groups and their rates，与
// 名下渠道毫无关系（不看渠道绑定，行集 = 启用分组全集），no paging.
// RefRate is the group's own settle rate（渠道分组页配置）；Rate is what the
// caller bills that group at — their own latest approved application, else
// their master's (the family rule EffectiveRates bills by), else the group
// rate — so 没有申请折扣就按分组折扣计费 holds here by construction.
// Pending marks a group whose application is still awaiting review (bills still run
// at Rate until it passes), and PendingRate carries that application's rate so the
// page can show both apart. Disabled groups are listed nowhere: a disabled group is
// ungrouped (face value 1), there is nothing to apply for.
func (e *RateApplies) OwnGroups(ctx context.Context, caller int64, list *[]dto.RateApplyGroupRow) error {
	var rows []struct {
		GroupId     int     `gorm:"column:group_id"`
		GroupName   string  `gorm:"column:group_name"`
		ChannelType int     `gorm:"column:channel_type"`
		RefRate     float64 `gorm:"column:ref_rate"`
	}
	// 折扣视图直接读启用分组全集：停用分组不列（视同未分组，面价 1，
	// 无处可申请）。
	if err := e.Orm.WithContext(ctx).Raw(`SELECT id AS group_id, name AS group_name,
			channel_type AS channel_type, settle_rate AS ref_rate
		FROM nasub_channel_group
		WHERE deleted_at = 0 AND enabled = 1
		ORDER BY id`).Scan(&rows).Error; err != nil {
		return err
	}
	out := make([]dto.RateApplyGroupRow, 0, len(rows))
	// 生效折扣与待审批标记：一次拉自己的全部申请，id 序后写覆盖 = 最新一条。
	own, pending := map[int]float64{}, map[int]bool{}
	pendingRate := map[int]float64{}
	var applies []models.RateApply
	if err := e.Orm.WithContext(ctx).Where("owner_user_id = ?", caller).Order("id").Find(&applies).Error; err == nil {
		for _, a := range applies {
			switch a.Status {
			case models.RateApplyApproved:
				own[a.ChannelGroupId] = a.Rate
			case models.RateApplyPending:
				pending[a.ChannelGroupId] = true
				pendingRate[a.ChannelGroupId] = a.Rate // id 序：最新一条待审批
			}
		}
	}
	// 总代的家族折扣覆盖（EffectiveRates 同规则）：自己没申请时，create_by
	// 的同分组申请生效——子代理无需重复申请。
	familyRate := map[int]float64{}
	var master struct{ CreateBy int }
	if err := e.Orm.WithContext(ctx).Raw(`SELECT COALESCE(create_by, 0) AS create_by
		FROM sys_user WHERE user_id = ?`, caller).Scan(&master).Error; err == nil && master.CreateBy > 0 && int64(master.CreateBy) != caller {
		var family []models.RateApply
		if err := e.Orm.WithContext(ctx).Where("owner_user_id = ? AND status = ?", master.CreateBy, models.RateApplyApproved).
			Order("id").Find(&family).Error; err == nil {
			for _, a := range family { // id 序：后写覆盖 = 最新通过的申请生效
				familyRate[a.ChannelGroupId] = a.Rate
			}
		}
	}
	for _, r := range rows {
		row := dto.RateApplyGroupRow{GroupId: r.GroupId, GroupName: r.GroupName, ChannelType: r.ChannelType,
			RefRate: r.RefRate}
		rate := row.RefRate
		if rate <= 0 {
			rate = 1
		}
		if v := familyRate[row.GroupId]; v > 0 {
			rate = v
		}
		if v := own[row.GroupId]; v > 0 { // 自己的申请更贴近渠道，最后覆盖
			rate = v
		}
		row.Rate = rate
		row.Pending = pending[row.GroupId]
		row.PendingRate = pendingRate[row.GroupId]
		out = append(out, row)
	}
	*list = out
	return nil
}

// loadRows shapes one page of applications with the labels the pages show:
// channel group（名 + 类型）, applicant account, reviewer name, and the rate its
// applicant bills that group at right now（生效折扣，审批参考现价）.
func (e *RateApplies) loadRows(ctx context.Context, base func() *gorm.DB, pageIndex, pageSize int) ([]dto.RateApplyView, error) {
	// 时间列直接扫 time.Time 再转 Unix 秒（UNIX_TIMESTAMP 是 MySQL 专有写法，
	// 会把 sqlite 测试基座排除在外——与供应商列表同一路数）。分组 LEFT JOIN：
	// 分组删除后历史申请仍可读（组名空 = 已删分组，前端兜底展示）。
	var rows []struct {
		Id               int
		ChannelGroupId   int    `gorm:"column:channel_group_id"`
		GroupName        string `gorm:"column:group_name"`
		ChannelType      int    `gorm:"column:channel_type"`
		OwnerUserId      int    `gorm:"column:owner_user_id"`
		Username         string
		NickName         string `gorm:"column:nick_name"`
		Rate             float64
		Reason           string
		Status           int
		Source           int
		ReviewNote       string `gorm:"column:review_note"`
		ReviewedByName   string `gorm:"column:reviewed_by_name"`
		CreatedAt        time.Time
		ReviewedAt       *int64 // Unix 秒列（模型即 *int64），非 datetime
	}
	if err := base().
		Joins("JOIN sys_user u ON u.user_id = ra.owner_user_id").
		Joins("LEFT JOIN nasub_channel_group g ON g.id = ra.channel_group_id").
		Select("ra.id, ra.channel_group_id AS channel_group_id, g.name AS group_name, g.channel_type AS channel_type, " +
			"ra.owner_user_id AS owner_user_id, ra.rate, ra.reason, ra.status, ra.source, ra.review_note AS review_note, " +
			"u.username, u.nick_name, " +
			"COALESCE((SELECT su.username FROM sys_user su WHERE su.user_id = ra.reviewed_by), '') AS reviewed_by_name, " +
			"ra.created_at AS created_at, ra.reviewed_at AS reviewed_at").
		Order("ra.id DESC").
		Limit(pageSize).
		Offset((pageIndex - 1) * pageSize).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]dto.RateApplyView, 0, len(rows))
	for _, r := range rows {
		v := dto.RateApplyView{Id: r.Id, ChannelGroupId: r.ChannelGroupId, GroupName: r.GroupName,
			ChannelType: r.ChannelType, OwnerUserId: r.OwnerUserId, Username: r.Username, NickName: r.NickName,
			Rate: r.Rate, Reason: r.Reason, Status: r.Status, Source: r.Source, ReviewNote: r.ReviewNote,
			ReviewedByName: r.ReviewedByName, CreatedAt: r.CreatedAt.Unix()}
		if r.ReviewedAt != nil {
			t := *r.ReviewedAt
			v.ReviewedAt = &t
		}
		out = append(out, v)
	}
	e.applyEffectiveRates(ctx, out)
	return out, nil
}

// applyEffectiveRates fills each row's EffectiveRate with what its applicant
// bills that group at right now: their latest approved application > their
// master's (create_by，家族折扣与账单 EffectiveRates 同一条规则) > the enabled
// group's settle rate > 1. 按页批量解析（distinct 申请人/分组，各一条查询），
// admin 全量列表与 portal 我的申请共用；注意不能因「没有通过的申请」整块跳过
// ——那会让生效折扣停在 0 而不是回落分组折扣。查询失败按兜底值展示，不阻塞列表。
func (e *RateApplies) applyEffectiveRates(ctx context.Context, rows []dto.RateApplyView) {
	if len(rows) == 0 {
		return
	}
	userSet, groupSet := map[int]bool{}, map[int]bool{}
	for _, r := range rows {
		userSet[r.OwnerUserId] = true
		groupSet[r.ChannelGroupId] = true
	}
	// 总代（create_by）的同分组通过申请为家族折扣——子代理没申请时按总代的
	// 走，与自己的申请一并拉取。
	masterOf := map[int]int{}
	var masters []struct {
		Id       int `gorm:"column:user_id"`
		CreateBy int `gorm:"column:create_by"`
	}
	if err := e.Orm.WithContext(ctx).Table("sys_user").
		Select("user_id, COALESCE(create_by, 0) AS create_by").
		Where("user_id IN ?", intKeys(userSet)).Scan(&masters).Error; err == nil {
		for _, m := range masters {
			if m.CreateBy > 0 && m.CreateBy != m.Id {
				masterOf[m.Id] = m.CreateBy
				userSet[m.CreateBy] = true
			}
		}
	}
	// 最新通过的申请按人记账：id 序后写覆盖 = 最新一条生效。
	rates := map[int]map[int]float64{}
	var approved []models.RateApply
	if err := e.Orm.WithContext(ctx).Where("owner_user_id IN ? AND status = ?", intKeys(userSet), models.RateApplyApproved).
		Order("id").Find(&approved).Error; err == nil {
		for _, a := range approved {
			m := rates[a.OwnerUserId]
			if m == nil {
				m = map[int]float64{}
				rates[a.OwnerUserId] = m
			}
			m[a.ChannelGroupId] = a.Rate
		}
	}
	// 分组兜底折扣：只认启用中的分组（停用组视同未分组，面价 1）。
	groupRates := map[int]float64{}
	var groupRows []models.ChannelGroup
	if err := e.Orm.WithContext(ctx).Where("enabled = ? AND id IN ?", true, intKeys(groupSet)).Find(&groupRows).Error; err == nil {
		for _, g := range groupRows {
			groupRates[g.Id] = g.SettleRate
		}
	}
	for i := range rows {
		r := rows[i]
		r.EffectiveRate = 1
		if tr := groupRates[r.ChannelGroupId]; tr > 0 {
			r.EffectiveRate = tr
		}
		if v := rates[masterOf[r.OwnerUserId]][r.ChannelGroupId]; v > 0 {
			r.EffectiveRate = v
		}
		if v := rates[r.OwnerUserId][r.ChannelGroupId]; v > 0 {
			r.EffectiveRate = v
		}
		rows[i] = r
	}
}

// intKeys answers the key list of a set for gorm IN clauses (order irrelevant).
func intKeys(set map[int]bool) []int {
	ks := make([]int, 0, len(set))
	for k := range set {
		ks = append(ks, k)
	}
	return ks
}

// Create files one application: the caller must be a supplier, the channel
// group must exist and be ENABLED（只接受启用中的分组——停用组视同未分组，
// 无处计价），and the rate stays in (0, 1000]. 申请与渠道解耦：不要求名下
// 渠道绑定该分组——通过后名下绑定该分组的渠道才实际计价（现在没有就是
// 暂不生效）。Any earlier pending application by the same supplier on the
// same group is automatically voided so only the latest one remains for review.
func (e *RateApplies) Create(ctx context.Context, caller int64, byName string, req dto.RateApplyCreateReq) (int, int64, error) {
	if profileLevelOf(ctx, e.Orm, caller) == 0 {
		return 0, 0, ValidationError{errors.New("仅供应商可以申请折扣")}
	}
	if req.Rate <= 0 || req.Rate > 1000 {
		return 0, 0, ValidationError{errors.New("折扣须在 0 至 1000 之间（1 = 按面额结算）")}
	}
	if len([]rune(strings.TrimSpace(req.Reason))) > 200 {
		return 0, 0, ValidationError{errors.New("申请说明不超过 200 个字符")}
	}
	var group models.ChannelGroup
	if err := e.Orm.WithContext(ctx).First(&group, "id = ?", req.ChannelGroupId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, 0, ValidationError{errors.New("分组不存在")}
		}
		return 0, 0, err
	}
	if !group.Enabled {
		return 0, 0, ValidationError{errors.New("分组已停用，无法申请其折扣")}
	}
	row := models.RateApply{ChannelGroupId: req.ChannelGroupId, OwnerUserId: int(caller),
		Rate: req.Rate, Reason: strings.TrimSpace(req.Reason), Status: models.RateApplyPending}
	var voided int64
	if err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&models.RateApply{}).
			Where("owner_user_id = ? AND channel_group_id = ? AND status = ?", caller, req.ChannelGroupId, models.RateApplyPending).
			Update("status", models.RateApplyVoided)
		if res.Error != nil {
			return res.Error
		}
		voided = res.RowsAffected
		return tx.Create(&row).Error
	}); err != nil {
		return 0, 0, err
	}
	detail := audit.Detail{"channel_group_id": req.ChannelGroupId, "group_name": group.Name, "rate": req.Rate}
	if voided > 0 {
		detail["voided"] = voided
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: int(caller), ActorName: byName, Action: "rate.apply",
		Target: "rate_apply", TargetID: fmt.Sprint(row.Id), Success: true, Detail: detail})
	return row.Id, voided, nil
}

// Review approves or rejects one pending application. Approving prices the
// applicant's channels bound to that group from the next daily bill on — it
// changes no bill already frozen. note 是审批备注（驳回理由为主），随状态
// 落 review_note，「我的申请」与折扣审批列表都会展示。
func (e *RateApplies) Review(ctx context.Context, id int, approve bool, note string, by int, byName string) error {
	var row models.RateApply
	if err := e.Orm.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		return ValidationError{errors.New("申请不存在")}
	}
	if row.Status == models.RateApplyVoided {
		return ValidationError{errors.New("该申请已作废，无法审批")}
	}
	if row.Status != models.RateApplyPending {
		return ValidationError{errors.New("该申请已审批，不能重复处理")}
	}
	if n := len([]rune(strings.TrimSpace(note))); n > 200 {
		return ValidationError{errors.New("审批备注不超过 200 个字符")}
	}
	status := models.RateApplyRejected
	action := "reject"
	if approve {
		status, action = models.RateApplyApproved, "approve"
	}
	updates := map[string]any{"status": status, "reviewed_by": by, "reviewed_at": time.Now().Unix()}
	if n := strings.TrimSpace(note); n != "" {
		updates["review_note"] = n
	}
	res := e.Orm.WithContext(ctx).Model(&models.RateApply{}).
		Where("id = ? AND status = ?", id, models.RateApplyPending).
		Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ValidationError{errors.New("该申请状态已变更，请刷新后重试")}
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "rate.review",
		Target: "rate_apply", TargetID: fmt.Sprint(id), Success: true,
		Detail: audit.Detail{"action": action, "owner": row.OwnerUserId,
			"channel_group_id": row.ChannelGroupId, "rate": row.Rate, "note": strings.TrimSpace(note)}})
	return nil
}

// ── 管理员按用户直调折扣（供应商管理页「折扣」弹窗） ──────────────────
//
// 设定 = 落一条管理员已通过记录（source=2），撤销 = 作废该 (用户, 分组)
// 的全部已通过记录——「清除即回落分组价」：解析链读最新通过的行，整组
// 清除后自然回落分组折扣，四个读取方（EffectiveRates / LoadRateIndex /
// applyEffectiveRates / OwnGroups）零改动。改价只影响下一张账。

// UserGroups answers one supplier's discount panorama for the admin dialog:
// one row per ENABLED channel group（与工作台 OwnGroups 同口径，只是按任
// 意目标用户解析，且行上带来源与最新通过行的说明/时间）。停用分组不列
// （视同未分组，面价 1，无处可调）。group_id > 0 收窄到单个启用分组；
// 分页在拼装后的行集上切片（count = 过滤后的总行数）——行数 ≤ 启用分组
// 数，内存切片比数组分页信封更省一次往返。
func (e *RateApplies) UserGroups(ctx context.Context, c channels.Caller, ownerUserID int, q dto.UserRatesGetPageReq, list *[]dto.UserRateGroupRow, count *int64) error {
	if err := gateSupplierAt(ctx, e.Orm, c, ownerUserID); err != nil {
		return err
	}
	var rows []struct {
		GroupId     int     `gorm:"column:group_id"`
		GroupName   string  `gorm:"column:group_name"`
		ChannelType int     `gorm:"column:channel_type"`
		RefRate     float64 `gorm:"column:ref_rate"`
	}
	groupSQL := `SELECT id AS group_id, name AS group_name,
			channel_type AS channel_type, settle_rate AS ref_rate
		FROM nasub_channel_group
		WHERE deleted_at = 0 AND enabled = 1`
	args := []any{}
	if q.GroupId > 0 {
		groupSQL += ` AND id = ?`
		args = append(args, q.GroupId)
	}
	groupSQL += ` ORDER BY id`
	if err := e.Orm.WithContext(ctx).Raw(groupSQL, args...).Scan(&rows).Error; err != nil {
		return err
	}
	// 该用户的通过申请：id 序后写覆盖 = 最新一条生效；行上的来源/说明随时
	// 间一起被最新行覆盖。
	type approvedRow struct {
		rate   float64
		source int
		reason string
		at     int64
	}
	own := map[int]approvedRow{}
	pending, pendingRate := map[int]bool{}, map[int]float64{}
	var applies []models.RateApply
	if err := e.Orm.WithContext(ctx).Where("owner_user_id = ?", ownerUserID).Order("id").Find(&applies).Error; err != nil {
		return err
	}
	for _, a := range applies {
		switch a.Status {
		case models.RateApplyApproved:
			own[a.ChannelGroupId] = approvedRow{rate: a.Rate, source: a.Source, reason: a.Reason, at: a.CreatedAt.Unix()}
		case models.RateApplyPending:
			pending[a.ChannelGroupId] = true
			pendingRate[a.ChannelGroupId] = a.Rate
		}
	}
	// 总代家族折扣覆盖（EffectiveRates 同规则）：自己没申请时按 create_by
	// 的同分组通过申请走。
	familyRate := map[int]float64{}
	var master struct{ CreateBy int }
	if err := e.Orm.WithContext(ctx).Raw(`SELECT COALESCE(create_by, 0) AS create_by
		FROM sys_user WHERE user_id = ?`, ownerUserID).Scan(&master).Error; err != nil {
		return err
	}
	if master.CreateBy > 0 && master.CreateBy != ownerUserID {
		var family []models.RateApply
		if err := e.Orm.WithContext(ctx).Where("owner_user_id = ? AND status = ?", master.CreateBy, models.RateApplyApproved).
			Order("id").Find(&family).Error; err != nil {
			return err
		}
		for _, a := range family { // id 序：后写覆盖 = 最新通过的申请生效
			familyRate[a.ChannelGroupId] = a.Rate
		}
	}
	out := make([]dto.UserRateGroupRow, 0, len(rows))
	for _, r := range rows {
		row := dto.UserRateGroupRow{GroupId: r.GroupId, GroupName: r.GroupName, ChannelType: r.ChannelType,
			RefRate: r.RefRate, Source: 0}
		rate := row.RefRate
		if rate <= 0 {
			rate = 1
		}
		if v := familyRate[row.GroupId]; v > 0 {
			rate, row.Source = v, 3
		}
		if o, ok := own[row.GroupId]; ok && o.rate > 0 { // 自己的申请更贴近渠道，最后覆盖
			rate = o.rate
			row.Source = o.source
			row.ApplyReason, row.ApplyAt = o.reason, o.at
		}
		row.Rate = rate
		row.Pending = pending[row.GroupId]
		row.PendingRate = pendingRate[row.GroupId]
		out = append(out, row)
	}
	// 分页切片：count = 过滤后的总行数；越界页回空列表但不清空 count，
	// 前端翻页/空态判断要用总数。
	*count = int64(len(out))
	start := (q.GetPageIndex() - 1) * q.GetPageSize()
	if start >= len(out) {
		*list = make([]dto.UserRateGroupRow, 0)
		return nil
	}
	end := start + q.GetPageSize()
	if end > len(out) {
		end = len(out)
	}
	*list = out[start:end]
	return nil
}

// Grant sets one supplier's discount on one ENABLED group directly: it files
// an already-approved row（source=2，解析链一视同仁——最新通过的行生效）,
// and any earlier pending application of the same (owner, group) pair is
// voided so a later review can't silently overwrite the admin's value.
// note 是操作备注，存进记录的 Reason（列表与审计可见）。
func (e *RateApplies) Grant(ctx context.Context, c channels.Caller, ownerUserID int, req dto.UserRateSetReq, by int, byName string) error {
	if err := gateSupplierAt(ctx, e.Orm, c, ownerUserID); err != nil {
		return err
	}
	if req.Rate <= 0 || req.Rate > 1000 {
		return ValidationError{errors.New("折扣须在 0 至 1000 之间（1 = 按面额结算）")}
	}
	note := strings.TrimSpace(req.Note)
	if len([]rune(note)) > 200 {
		return ValidationError{errors.New("备注不超过 200 个字符")}
	}
	var group models.ChannelGroup
	if err := e.Orm.WithContext(ctx).First(&group, "id = ?", req.GroupId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ValidationError{errors.New("分组不存在")}
		}
		return err
	}
	if !group.Enabled {
		return ValidationError{errors.New("分组已停用，无法设定折扣")}
	}
	now := time.Now().Unix()
	row := models.RateApply{ChannelGroupId: req.GroupId, OwnerUserId: ownerUserID,
		Rate: req.Rate, Reason: note, Status: models.RateApplyApproved, Source: models.RateSourceAdmin,
		ReviewedBy: by, ReviewedAt: &now}
	var voided int64
	if err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&models.RateApply{}).
			Where("owner_user_id = ? AND channel_group_id = ? AND status = ?", ownerUserID, req.GroupId, models.RateApplyPending).
			Updates(map[string]any{"status": models.RateApplyVoided, "review_note": "管理员直调覆盖"})
		if res.Error != nil {
			return res.Error
		}
		voided = res.RowsAffected
		return tx.Create(&row).Error
	}); err != nil {
		return err
	}
	detail := audit.Detail{"owner": ownerUserID, "channel_group_id": req.GroupId,
		"group_name": group.Name, "rate": req.Rate, "note": note}
	if voided > 0 {
		detail["voided_pending"] = voided
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "rate.grant",
		Target: "rate_apply", TargetID: fmt.Sprint(row.Id), Success: true, Detail: detail})
	return nil
}

// Revoke resets one supplier's discount on one group back to the group rate:
// voiding EVERY approved row of the (owner, group) pair — voiding only the
// latest would let an older approved row resurface（id 序后写覆盖）。行集
// 为空说明该用户在此分组本就没有自己的特殊折扣（生效值可能来自总代家族，
// 那要在总代身上操作），报错说明，不静默成功。待审批申请不动（它还不是
// 折扣，驳回走折扣审批页）。
func (e *RateApplies) Revoke(ctx context.Context, c channels.Caller, ownerUserID, groupID int, by int, byName string) error {
	if err := gateSupplierAt(ctx, e.Orm, c, ownerUserID); err != nil {
		return err
	}
	res := e.Orm.WithContext(ctx).Model(&models.RateApply{}).
		Where("owner_user_id = ? AND channel_group_id = ? AND status = ?", ownerUserID, groupID, models.RateApplyApproved).
		Updates(map[string]any{"status": models.RateApplyVoided, "review_note": "管理员撤销", "reviewed_by": by, "reviewed_at": time.Now().Unix()})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ValidationError{errors.New("该用户在此分组没有自己的特殊折扣（生效值可能是总代家族折扣，请在总代处操作）")}
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "rate.revoke",
		Target: "rate_apply", TargetID: fmt.Sprint(ownerUserID), Success: true,
		Detail: audit.Detail{"owner": ownerUserID, "channel_group_id": groupID, "voided": res.RowsAffected}})
	return nil
}
