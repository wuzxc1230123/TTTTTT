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
// for a rate on one TEMPLATE, an admin approves or rejects it. An approved
// application prices every channel of the applicant riding that template
// from the next daily bill on (channels.EffectiveRates reads the latest
// approved row of the (owner, template) pair). The rows are append-only
// history — reviewing never rewrites the applied rate.
type RateApplies struct {
	service.Service
}

// List answers one page of ALL applications (admin side), filtered by
// status and applicant (fuzzy): all of them on data scope 1, the ones
// whose applicant the caller created otherwise — the same reach the
// supplier list uses.
func (e *RateApplies) List(ctx context.Context, c channels.Caller, q dto.RateAppliesGetPageReq, list *[]dto.RateApplyView, count *int64) error {
	base := func() *gorm.DB {
		db := e.Orm.Table("nasub_rate_apply ra")
		if !c.AllData {
			db = db.Where("ra.owner_user_id IN (SELECT u2.user_id FROM sys_user u2 WHERE u2.create_by = ?)", c.UserID)
		}
		if q.Status > 0 {
			db = db.Where("ra.status = ?", q.Status)
		}
		if q.TemplateId > 0 {
			db = db.Where("ra.template_id = ?", q.TemplateId)
		}
		if u := strings.TrimSpace(q.Username); u != "" {
			db = db.Where("ra.owner_user_id IN (SELECT u3.user_id FROM sys_user u3 WHERE u3.username LIKE ?)", "%"+u+"%")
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

// Own answers the caller's applications (portal side), newest first, each
// carrying the template's CURRENT effective rate for them.
func (e *RateApplies) Own(ctx context.Context, caller int64, q dto.OwnRateAppliesGetPageReq, list *[]dto.RateApplyView, count *int64) error {
	base := func() *gorm.DB {
		db := e.Orm.WithContext(ctx).Table("nasub_rate_apply ra").Where("ra.owner_user_id = ?", caller)
		if q.Status > 0 {
			db = db.Where("ra.status = ?", q.Status)
		}
		if n := strings.TrimSpace(q.TemplateName); n != "" {
			db = db.Where("ra.template_id IN (SELECT t.id FROM nasub_template t WHERE t.name LIKE ?)", "%"+n+"%")
		}
		if q.PoolId > 0 {
			db = db.Where("ra.template_id IN (SELECT t.id FROM nasub_template t WHERE t.pool_id = ?)", q.PoolId)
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
	// 生效折扣：每行带该模板当前的实际计价——自己的最新通过申请 > 总代
	// （create_by）家族折扣 > 模板价 > 1，与折扣信息表/账单同一规则。
	// 注意不能因「没有通过的申请」整块跳过：那会让生效折扣停在 0 而不是
	// 回落模板价。
	eff := map[int64]float64{}
	var approved []models.RateApply
	if err := e.Orm.WithContext(ctx).Where("owner_user_id = ? AND status = ?", caller, models.RateApplyApproved).
		Order("id").Find(&approved).Error; err == nil {
		for _, a := range approved { // id 序：后写覆盖 = 最新
			eff[a.TemplateId] = a.Rate
		}
	}
	var master struct{ CreateBy int }
	if err := e.Orm.WithContext(ctx).Raw(`SELECT COALESCE(create_by, 0) AS create_by
		FROM sys_user WHERE user_id = ?`, caller).Scan(&master).Error; err == nil && master.CreateBy > 0 && int64(master.CreateBy) != caller {
		var family []models.RateApply
		if err := e.Orm.WithContext(ctx).Where("owner_user_id = ? AND status = ?", master.CreateBy, models.RateApplyApproved).
			Order("id").Find(&family).Error; err == nil {
			for _, a := range family {
				if _, ok := eff[a.TemplateId]; !ok { // 自己的优先，家族只补位
					eff[a.TemplateId] = a.Rate
				}
			}
		}
	}
	tplRates := map[int64]float64{}
	if ts, terr := channels.ListTemplates(ctx, e.Orm, false); terr == nil {
		for _, t := range ts {
			tplRates[t.ID] = t.SettleRate
		}
	}
	for i := range rows {
		r := rows[i]
		if v, ok := eff[r.TemplateId]; ok && v > 0 {
			r.EffectiveRate = v
		} else if tr, ok := tplRates[r.TemplateId]; ok && tr > 0 {
			r.EffectiveRate = tr
		} else {
			r.EffectiveRate = 1
		}
		rows[i] = r
	}
	*list = rows
	return nil
}

// OwnTemplates answers the discount view the portal page opens with: one row
// per template behind the caller's ENABLED channels (want_status 1, soft-deleted
// channels excluded), server-paged and filtered by template name / pool.
// RefRate is the template's settle rate; Rate is what the caller's channels on
// it actually bill at — their own latest approved application, else their
// master's (the family rule EffectiveRates bills by), else the reference rate
// — so 没有申请折扣就按参考折扣计费 holds here by construction. Channels
// counts those enabled channels; Pending marks a template whose application
// is still awaiting review (bills still run at Rate until it passes).
func (e *RateApplies) OwnTemplates(ctx context.Context, caller int64, q dto.RateTemplatesGetReq, list *[]dto.RateApplyTemplateRow, count *int64) error {
	// 模板信息用子查询补齐而不是 JOIN：模板删除时渠道引用会被置空，但
	// 悬挂引用（历史数据）也不至于把渠道行整个丢掉——name 留空、参考折扣
	// 落 1，与账单解析的兜底一致。
	var rows []struct {
		TemplateId   int64   `gorm:"column:template_id"`
		TemplateName string  `gorm:"column:template_name"`
		PoolId       int64   `gorm:"column:pool_id"`
		PoolName     string  `gorm:"column:pool_name"`
		RefRate      float64 `gorm:"column:ref_rate"`
		Channels     int64   `gorm:"column:channels"`
	}
	// 启用按 want_status（供应商的开关意图）而非远端快照：折扣页关心的是
	// 「我开着哪些模板」，远端自动禁用是连通性问题，模板折扣不因它消失。
	if err := e.Orm.WithContext(ctx).Raw(`SELECT ch.template_id AS template_id,
			COALESCE((SELECT t.name FROM nasub_template t WHERE t.id = ch.template_id), '') AS template_name,
			COALESCE((SELECT t.pool_id FROM nasub_template t WHERE t.id = ch.template_id), 0) AS pool_id,
			COALESCE((SELECT p.name FROM nasub_pool p
				WHERE p.id = (SELECT t.pool_id FROM nasub_template t WHERE t.id = ch.template_id)), '') AS pool_name,
			COALESCE((SELECT t.settle_rate FROM nasub_template t WHERE t.id = ch.template_id), 1) AS ref_rate,
			COUNT(*) AS channels
		FROM nasub_channel ch
		WHERE ch.owner_user_id = ? AND ch.want_status = 1 AND ch.deleted_at = 0 AND ch.template_id IS NOT NULL
		GROUP BY ch.template_id
		ORDER BY ch.template_id`, caller).Scan(&rows).Error; err != nil {
		return err
	}
	name := strings.TrimSpace(q.TemplateName)
	all := make([]dto.RateApplyTemplateRow, 0, len(rows))
	for _, r := range rows {
		if name != "" && !strings.Contains(r.TemplateName, name) {
			continue
		}
		if q.PoolId > 0 && r.PoolId != q.PoolId {
			continue
		}
		all = append(all, dto.RateApplyTemplateRow{TemplateId: r.TemplateId, TemplateName: r.TemplateName,
			PoolId: r.PoolId, PoolName: r.PoolName, RefRate: r.RefRate, Channels: r.Channels})
	}
	*count = int64(len(all))
	// 名下模板就几行，聚合后内存切页即可（过滤在 Go 侧做，COUNT 无从下推）；
	// 折扣解析只算本页的行。
	pageIndex, pageSize := q.GetPageIndex(), q.GetPageSize()
	lo := (pageIndex - 1) * pageSize
	if lo > len(all) {
		lo = len(all)
	}
	hi := lo + pageSize
	if hi > len(all) {
		hi = len(all)
	}
	out := all[lo:hi]
	// 生效折扣与待审批标记：一次拉自己的全部申请，id 序后写覆盖 = 最新一条。
	own, pending := map[int64]float64{}, map[int64]bool{}
	var applies []models.RateApply
	if err := e.Orm.WithContext(ctx).Where("owner_user_id = ?", caller).Order("id").Find(&applies).Error; err == nil {
		for _, a := range applies {
			switch a.Status {
			case models.RateApplyApproved:
				own[a.TemplateId] = a.Rate
			case models.RateApplyPending:
				pending[a.TemplateId] = true
			}
		}
	}
	// 总代的家族折扣覆盖（EffectiveRates 同规则）：自己没申请时，create_by
	// 的同模板申请生效——子代理无需重复申请。
	familyRate := map[int64]float64{}
	var master struct{ CreateBy int }
	if err := e.Orm.WithContext(ctx).Raw(`SELECT COALESCE(create_by, 0) AS create_by
		FROM sys_user WHERE user_id = ?`, caller).Scan(&master).Error; err == nil && master.CreateBy > 0 && int64(master.CreateBy) != caller {
		var family []models.RateApply
		if err := e.Orm.WithContext(ctx).Where("owner_user_id = ? AND status = ?", master.CreateBy, models.RateApplyApproved).
			Order("id").Find(&family).Error; err == nil {
			for _, a := range family { // id 序：后写覆盖 = 最新通过的申请生效
				familyRate[a.TemplateId] = a.Rate
			}
		}
	}
	for i := range out {
		rate := out[i].RefRate
		if rate <= 0 {
			rate = 1
		}
		if v := familyRate[out[i].TemplateId]; v > 0 {
			rate = v
		}
		if v := own[out[i].TemplateId]; v > 0 { // 自己的申请更贴近渠道，最后覆盖
			rate = v
		}
		out[i].Rate = rate
		out[i].Pending = pending[out[i].TemplateId]
	}
	*list = out
	return nil
}

// loadRows shapes one page of applications with the labels the pages show:
// template name, applicant account, reviewer name and how many of the
// applicant's channels the rate would hit.
func (e *RateApplies) loadRows(ctx context.Context, base func() *gorm.DB, pageIndex, pageSize int) ([]dto.RateApplyView, error) {
	// 时间列直接扫 time.Time 再转 Unix 秒（UNIX_TIMESTAMP 是 MySQL 专有写法，
	// 会把 sqlite 测试基座排除在外——与供应商列表同一路数）。
	var rows []struct {
		Id               int
		TemplateId       int64
		TemplateName     string
		OwnerUserId      int
		Username         string
		NickName         string
		Rate             float64
		AffectedChannels int64
		Reason           string
		Status           int
		ReviewedByName   string
		CreatedAt        time.Time
		ReviewedAt       *int64 // Unix 秒列（模型即 *int64），非 datetime
	}
	if err := base().
		Joins("JOIN sys_user u ON u.user_id = ra.owner_user_id").
		Select("ra.id, ra.template_id AS template_id, ra.owner_user_id AS owner_user_id, ra.rate, "+
			"ra.reason, ra.status, "+
			"COALESCE((SELECT t.name FROM nasub_template t WHERE t.id = ra.template_id), '') AS template_name, "+
			"u.username, u.nick_name, "+
			"COALESCE((SELECT su.username FROM sys_user su WHERE su.user_id = ra.reviewed_by), '') AS reviewed_by_name, "+
			"(SELECT COUNT(*) FROM nasub_channel ch WHERE ch.owner_user_id = ra.owner_user_id AND ch.template_id = ra.template_id) AS affected_channels, "+
			"ra.created_at AS created_at, ra.reviewed_at AS reviewed_at").
		Order("ra.id DESC").
		Limit(pageSize).
		Offset((pageIndex - 1) * pageSize).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]dto.RateApplyView, 0, len(rows))
	for _, r := range rows {
		v := dto.RateApplyView{Id: r.Id, TemplateId: r.TemplateId, TemplateName: r.TemplateName,
			OwnerUserId: r.OwnerUserId, Username: r.Username, NickName: r.NickName,
			Rate: r.Rate, AffectedChannels: r.AffectedChannels, Reason: r.Reason, Status: r.Status,
			ReviewedByName: r.ReviewedByName, CreatedAt: r.CreatedAt.Unix()}
		if r.ReviewedAt != nil {
			t := *r.ReviewedAt
			v.ReviewedAt = &t
		}
		out = append(out, v)
	}
	return out, nil
}

// Create files one application: the caller must be a supplier, the template
// must be in use by their channels, and the rate stays in (0, 1000]. Any
// earlier pending application by the same supplier on the same template is
// automatically voided so only the latest one remains for review.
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
	var tpl struct {
		N         int64
		TplExists int64
	}
	if err := e.Orm.WithContext(ctx).Raw(`SELECT
		(SELECT COUNT(*) FROM nasub_channel ch WHERE ch.owner_user_id = ? AND ch.template_id = ?) AS n,
		(SELECT COUNT(*) FROM nasub_template t WHERE t.id = ?) AS tpl_exists`,
		caller, req.TemplateId, req.TemplateId).Scan(&tpl).Error; err != nil {
		return 0, 0, err
	}
	if tpl.TplExists == 0 {
		return 0, 0, ValidationError{errors.New("所选模板不存在")}
	}
	if tpl.N == 0 {
		return 0, 0, ValidationError{errors.New("您的渠道没有使用该模板，无需申请其折扣")}
	}
	row := models.RateApply{TemplateId: req.TemplateId, OwnerUserId: int(caller),
		Rate: req.Rate, Reason: strings.TrimSpace(req.Reason), Status: models.RateApplyPending}
	var voided int64
	if err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&models.RateApply{}).
			Where("owner_user_id = ? AND template_id = ? AND status = ?", caller, req.TemplateId, models.RateApplyPending).
			Update("status", models.RateApplyVoided)
		if res.Error != nil {
			return res.Error
		}
		voided = res.RowsAffected
		return tx.Create(&row).Error
	}); err != nil {
		return 0, 0, err
	}
	detail := audit.Detail{"template_id": req.TemplateId, "rate": req.Rate}
	if voided > 0 {
		detail["voided"] = voided
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: int(caller), ActorName: byName, Action: "rate.apply",
		Target: "rate_apply", TargetID: fmt.Sprint(row.Id), Success: true, Detail: detail})
	return row.Id, voided, nil
}

// Review approves or rejects one pending application. Approving prices the
// applicant's channels on that template from the next daily bill on — it
// changes no bill already frozen.
func (e *RateApplies) Review(ctx context.Context, id int, approve bool, by int, byName string) error {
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
	status := models.RateApplyRejected
	action := "reject"
	if approve {
		status, action = models.RateApplyApproved, "approve"
	}
	now := time.Now().Unix()
	res := e.Orm.WithContext(ctx).Model(&models.RateApply{}).
		Where("id = ? AND status = ?", id, models.RateApplyPending).
		Updates(map[string]any{"status": status, "reviewed_by": by, "reviewed_at": now})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ValidationError{errors.New("该申请状态已变更，请刷新后重试")}
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "rate.review",
		Target: "rate_apply", TargetID: fmt.Sprint(id), Success: true,
		Detail: audit.Detail{"action": action, "owner": row.OwnerUserId,
			"template_id": row.TemplateId, "rate": row.Rate}})
	return nil
}
