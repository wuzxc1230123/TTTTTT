package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/dto"
)

// ValidationError marks the caller's own mistake (a form the template rules
// reject): the API layer answers 400 with the text, everything else stays an
// opaque 500 so a user never reads a database error.
type ValidationError struct{ error }

func (e ValidationError) Unwrap() error { return e.error }

// UpstreamError marks a failure of the bound pool's side (its API did not
// answer or refused): the API layer answers 502 with the text instead of the
// generic "try again later" — the operator needs to know it is the pool and
// that a retry is meaningful.
type UpstreamError struct{ error }

func (e UpstreamError) Unwrap() error { return e.error }

// Templates is the channel-template CRUD (design doc §4.3)：模板决定供应商
// 能上哪些类型的渠道、以及推送到哪一个站点（一个模板对应一个站点，
// 分组从该站点远端 new-api 的分组列表中选择）。
type Templates struct {
	service.Service
}

func templateViews(rows []models.Template, pools map[int64]string) []dto.TemplateView {
	out := make([]dto.TemplateView, len(rows))
	for i, t := range rows {
		rate := t.SettleRate
		if rate <= 0 {
			rate = 1 // 旧行/缺省：面额口径
		}
		out[i] = dto.TemplateView{ID: int64(t.Id), Name: t.Name, ChannelType: t.ChannelType,
			BaseURL: t.BaseUrl, Models: t.Models, GroupName: t.GroupName, PoolId: t.PoolId,
			PoolName: pools[t.PoolId], Priority: t.Priority, Weight: t.Weight, SettleRate: rate, Enabled: t.Enabled}
	}
	return out
}

// poolNames maps the pool ids the rows carry to their current names, so the
// pages show a pool even when it stopped taking new channels.
func (e *Templates) poolNames(ids []int64) map[int64]string {
	m := map[int64]string{}
	keys := make([]int64, 0, len(ids))
	seen := map[int64]bool{}
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			keys = append(keys, id)
		}
	}
	if len(keys) == 0 {
		return m
	}
	var rows []models.Pool
	if err := e.Orm.Where("id IN ?", keys).Find(&rows).Error; err != nil {
		return m
	}
	for _, p := range rows {
		m[int64(p.Id)] = p.Name
	}
	return m
}

// GetPage 模板列表（服务端分页 + 名称/站点/供应商/状态过滤，默认仅启用）。
func (e *Templates) GetPage(c *dto.TemplateGetPageReq, list *[]dto.TemplateView, count *int64) error {
	var rows []models.Template
	q := e.Orm.Model(&models.Template{}).Order("id")
	if c.Name != "" {
		q = q.Where("name LIKE ?", "%"+c.Name+"%")
	}
	if c.PoolId > 0 {
		q = q.Where("pool_id = ?", c.PoolId)
	}
	if c.ChannelType > 0 {
		q = q.Where("channel_type = ?", c.ChannelType)
	}
	switch c.All {
	case "", "enabled":
		q = q.Where("enabled = ?", true)
	case "disabled":
		q = q.Where("enabled = ?", false)
	case "all":
	}
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub templates count: %s", err)
		return err
	}
	if err := q.Limit(c.GetPageSize()).Offset((c.GetPageIndex() - 1) * c.GetPageSize()).Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub templates page: %s", err)
		return err
	}
	ids := make([]int64, len(rows))
	for i, t := range rows {
		ids[i] = t.PoolId
	}
	*list = templateViews(rows, e.poolNames(ids))
	return nil
}

// Get 单个模板。
func (e *Templates) Get(id int, out *dto.TemplateView) error {
	var row models.Template
	if err := e.Orm.First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ValidationError{errors.New("模板不存在")}
		}
		return err
	}
	views := templateViews([]models.Template{row}, e.poolNames([]int64{row.PoolId}))
	*out = views[0]
	return nil
}

// validate 模板表单：名称、类型、地址（可用 http 内网，super 填）、模型、
// 站点存在且在接收新渠道（站点只允许选择启用的）。分组须在该站点远端
// new-api 的分组列表里——渠道的 group 只有命中其中之一才会被路由。
func (e *Templates) validate(ctx context.Context, c dto.TemplateControl) error {
	c.Name = strings.TrimSpace(c.Name)
	n := utf8.RuneCountInString(c.Name)
	if n < 1 || n > 128 || strings.ContainsFunc(c.Name, unicode.IsControl) {
		return errors.New("模板名称须为 1–128 个字符且不含控制字符")
	}
	if c.BaseURL != "" && !channels.ValidURL(c.BaseURL) {
		return errors.New("base_url 须为 http(s) 完整地址且不含用户信息")
	}
	if strings.TrimSpace(c.Models) == "" {
		return errors.New("至少配置一个模型")
	}
	if c.PoolId <= 0 {
		return errors.New("必须选择一个站点")
	}
	var pool models.Pool
	if err := e.Orm.First(&pool, "id = ?", c.PoolId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("所选站点不存在")
		}
		return err
	}
	if !pool.AcceptNew {
		return errors.New("所选站点已停止接收新渠道，请选择启用的站点")
	}
	// 站点类型决定模板方式：该方言策略给出的渠道类型才可选（渠道目标 =
	// 本站点 + 其远端分组，随下方 Groups 校验，方言无关）。存量已退役
	// 方言（如 sub2api）的站点不再支持模板。
	dialect := strings.ToLower(strings.TrimSpace(pool.Dialect))
	if dialect == "" {
		dialect = "newapi" // 方言列存在之前保存的站点都说 new-api
	}
	types, ok := connection.TemplateTypesOf(dialect)
	if !ok {
		return errors.New("该站点类型不支持模板")
	}
	if !slices.Contains(types, c.ChannelType) {
		return errors.New("不支持的供应商类型（该站点类型仅支持 OpenAI/Azure/Anthropic/OpenRouter/Gemini/Zhipu/AWS/VertexAI）")
	}
	group := strings.TrimSpace(c.GroupName)
	if group == "" || len(group) > 64 || strings.Contains(group, ",") {
		return errors.New("必须选择一个分组（单个，不超过 64 字符）")
	}
	// 结算折扣：0 视为缺省（面额 1.0）；负数或离谱倍数直接拒
	if c.SettleRate < 0 || c.SettleRate > 1000 {
		return errors.New("结算折扣须在 0 至 1000 之间（1 = 按面额结算）")
	}
	live := runtime.Pools().Get(c.PoolId)
	if live == nil || live.API == nil {
		// openPool 失败时返回 API 为 nil 的占位（Reason 已说明原因）：
		// nil 接口直接调 Groups 会 panic，必须拦成业务错误
		return UpstreamError{errors.New("站点连接不可用，无法校验分组，请稍后重试")}
	}
	groups, err := live.API.Groups(ctx)
	if err != nil {
		return UpstreamError{fmt.Errorf("获取站点分组失败（远端暂时不可用，请重试）：%w", err)}
	}
	if !slices.Contains(groups, group) {
		return fmt.Errorf("分组 %s 不在该站点的 new-api 分组列表中", group)
	}
	return nil
}

// fields are the shared columns of insert and update; group_name is the
// remote group picked from the bound pool's list. enabled is not here —
// the list's status switch owns it. settle_rate 0 写 1（面额口径缺省）。
func fields(c dto.TemplateControl, by int) map[string]any {
	rate := c.SettleRate
	if rate <= 0 {
		rate = 1
	}
	return map[string]any{"name": c.Name, "channel_type": c.ChannelType, "base_url": strings.TrimSpace(c.BaseURL),
		"models": c.Models, "group_name": strings.TrimSpace(c.GroupName),
		"pool_id": c.PoolId, "priority": c.Priority, "weight": c.Weight,
		"settle_rate": rate, "update_by": by}
}

// Insert 建模板（唯一名称）。
func (e *Templates) Insert(ctx context.Context, c dto.TemplateControl, by int, byName string) (int, error) {
	c.Name = strings.TrimSpace(c.Name)
	if err := e.validate(ctx, c); err != nil {
		return 0, ValidationError{err}
	}
	var dup int64
	if err := e.Orm.Model(&models.Template{}).Where("name = ?", c.Name).Count(&dup).Error; err != nil {
		return 0, err
	}
	if dup > 0 {
		return 0, ValidationError{errors.New("模板名称已存在")}
	}
	row := models.Template{Name: c.Name, ChannelType: c.ChannelType, BaseUrl: strings.TrimSpace(c.BaseURL),
		Models: c.Models, GroupName: strings.TrimSpace(c.GroupName), PoolId: c.PoolId,
		Priority: c.Priority, Weight: c.Weight, SettleRate: settleRateOf(c), Enabled: true}
	row.CreateBy = by
	if err := e.Orm.WithContext(ctx).Create(&row).Error; err != nil {
		// 软删的模板行仍占 name 的唯一索引：这里撞上的 1062 是"名字被一个
		// 已删除模板占用"，是 callers 能自己解决的问题，给出明确文案。
		if nameTaken(err) {
			return 0, ValidationError{errors.New("模板名称已被一个已删除的模板占用，请换一个名称")}
		}
		return 0, err
	}
	e.audit(ctx, by, byName, "template.create", row.Id, c)
	return row.Id, nil
}

// nameTaken tells a unique-index collision on the template's name column.
func nameTaken(err error) bool {
	s := err.Error()
	return strings.Contains(s, "Duplicate entry") && strings.Contains(s, "idx_nasub_template_name")
}

// settleRateOf answers the control's settle rate with the 1.0 default.
func settleRateOf(c dto.TemplateControl) float64 {
	if c.SettleRate <= 0 {
		return 1
	}
	return c.SettleRate
}

// Update 改模板；站点变更只影响新投放（设计 B3）。
func (e *Templates) Update(ctx context.Context, req dto.TemplateUpdateReq, by int, byName string) error {
	c := req.TemplateControl
	c.Name = strings.TrimSpace(c.Name)
	if err := e.validate(ctx, c); err != nil {
		return ValidationError{err}
	}
	var dup int64
	if err := e.Orm.Model(&models.Template{}).Where("name = ? AND id <> ?", c.Name, req.Id).Count(&dup).Error; err != nil {
		return err
	}
	if dup > 0 {
		return ValidationError{errors.New("模板名称已被使用")}
	}
	db := e.Orm.WithContext(ctx).Model(&models.Template{}).Where("id = ?", req.Id).Updates(fields(c, by))
	if db.Error != nil {
		if nameTaken(db.Error) {
			return ValidationError{errors.New("模板名称已被一个已删除的模板占用，请换一个名称")}
		}
		return db.Error
	}
	if db.RowsAffected == 0 {
		return ValidationError{errors.New("模板不存在")}
	}
	e.audit(ctx, by, byName, "template.update", req.Id, c)
	return nil
}

// SetEnabled 快捷启停（状态开关，参考站点管理）：只动 enabled，
// 其余字段不校验不改。
func (e *Templates) SetEnabled(ctx context.Context, req dto.TemplateStatusReq, by int, byName string) error {
	db := e.Orm.WithContext(ctx).Model(&models.Template{}).Where("id = ?", req.Id).
		Updates(map[string]any{"enabled": req.Enabled, "update_by": by})
	if db.Error != nil {
		return db.Error
	}
	if db.RowsAffected == 0 {
		return errors.New("模板不存在")
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "template.status",
		Target: "template", TargetID: itoa(req.Id), Success: true, Detail: audit.Detail{"to": req.Enabled}})
	return nil
}

// Remove 删模板。被任何存活渠道引用时拒绝：置空引用会让那些渠道的结算
// 折扣在下一张账静默跳回原价——要删先把渠道指向其他模板。软删渠道不计
// （与插件过滤一致）。软删行仍占 name 的唯一索引：改名释放，同名模板才能
// 重建。
func (e *Templates) Remove(ctx context.Context, id int, by int, byName string) error {
	var row models.Template
	if err := e.Orm.First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ValidationError{errors.New("模板不存在")}
		}
		return err
	}
	var refs int64
	if err := e.Orm.WithContext(ctx).Model(&models.Channel{}).
		Where("template_id = ?", id).Count(&refs).Error; err != nil {
		return err
	}
	if refs > 0 {
		return ValidationError{fmt.Errorf("该模板被 %d 个渠道引用，请先将这些渠道指向其他模板再删除", refs)}
	}
	err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 软删行仍占 name 的唯一索引：改名释放，同名模板才能重建。
		if err := tx.Model(&models.Template{}).Where("id = ?", id).
			Update("name", releaseName(row.Name, id)).Error; err != nil {
			return err
		}
		return tx.Delete(&models.Template{}, "id = ?", id).Error
	})
	if err != nil {
		return err
	}
	e.auditDetail(ctx, by, byName, "template.delete", id, audit.Detail{"name": row.Name})
	return nil
}

// releaseName renames a soft-deleted row out of the unique index's way: the
// deleted name must be free for a same-named template to be created again.
func releaseName(name string, id int) string {
	const keep = 90 // name 列 varchar(128)，留足 "del@<id>@" 与毫秒的余量
	if len(name) > keep {
		name = string([]rune(name)[:keep])
	}
	return fmt.Sprintf("%s(del@%d@%d)", name, id, time.Now().UnixMilli())
}

func (e *Templates) audit(ctx context.Context, by int, byName, action string, id int, c dto.TemplateControl) {
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: action,
		Target: "template", TargetID: itoa(id), Success: true, Detail: audit.Detail{
			"name": c.Name, "channel_type": c.ChannelType,
			"pool_id": c.PoolId, "group_name": c.GroupName}})
}

func (e *Templates) auditDetail(ctx context.Context, by int, byName, action string, id int, d audit.Detail) {
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: action,
		Target: "template", TargetID: itoa(id), Success: true, Detail: d})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
