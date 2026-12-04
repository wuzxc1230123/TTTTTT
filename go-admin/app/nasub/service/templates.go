package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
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
	"go-admin/app/nasub/service/newapi"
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

func templateViews(rows []models.Template, pools map[int64]string, groups map[int]string) []dto.TemplateView {
	out := make([]dto.TemplateView, len(rows))
	for i, t := range rows {
		out[i] = dto.TemplateView{ID: int64(t.Id), Name: t.Name, GroupId: t.GroupId,
			ChannelGroupName: groups[t.GroupId], ChannelType: t.ChannelType,
			BaseURL: t.BaseUrl, Models: t.Models, GroupName: t.GroupName, PoolId: t.PoolId,
			PoolName: pools[t.PoolId], Priority: t.Priority, Weight: t.Weight, Enabled: t.Enabled,
			Extra: extraView(t.Extra), HasProxy: len(t.ProxySealed) > 0}
	}
	return out
}

// extraView maps the stored extra to its API shape (auto_ban becomes a bool
// for the switch); a nil stays nil (no baseline at all).
func extraView(x *models.TemplateExtra) *dto.TemplateExtra {
	if x == nil {
		return nil
	}
	var autoBan *bool
	if x.AutoBan != nil {
		v := *x.AutoBan == 1
		autoBan = &v
	}
	return &dto.TemplateExtra{Other: x.Other, ModelMapping: x.ModelMapping, StatusCodeMapping: x.StatusCodeMapping,
		HeaderOverride: x.HeaderOverride, ParamOverride: x.ParamOverride, AutoBan: autoBan,
		Tag: x.Tag, OpenAIOrganization: x.OpenAIOrganization,
		RpmLimit: x.RpmLimit, RpmRampMinutes: x.RpmRampMinutes}
}

// extraModel maps the control's extra to its stored shape; Vertex's region is
// normalized here (the submission path normalizes at settings(), the template
// path at save — both before anything reaches new-api).
func extraModel(channelType int, x *dto.TemplateExtra) *models.TemplateExtra {
	if x == nil {
		return nil
	}
	var autoBan *int
	if x.AutoBan != nil {
		v := 0
		if *x.AutoBan {
			v = 1
		}
		autoBan = &v
	}
	other := strings.TrimSpace(x.Other)
	if channelType == 41 { // Vertex 部署地区：new-api 只收 JSON 对象
		other = newapi.NormalizeVertexRegion(other)
	}
	return &models.TemplateExtra{Other: other, ModelMapping: strings.TrimSpace(x.ModelMapping),
		StatusCodeMapping: strings.TrimSpace(x.StatusCodeMapping), HeaderOverride: strings.TrimSpace(x.HeaderOverride),
		ParamOverride: strings.TrimSpace(x.ParamOverride), AutoBan: autoBan,
		Tag: strings.TrimSpace(x.Tag), OpenAIOrganization: strings.TrimSpace(x.OpenAIOrganization),
		RpmLimit: x.RpmLimit, RpmRampMinutes: x.RpmRampMinutes}
}

// validateExtra mirrors newapi.ParseExtra's rules for the template baseline:
// the JSON-carrying strings must hold JSON objects (new-api refuses anything
// else), the tag fits its column, auto_ban is a bool here so 0/1 comes free.
func validateExtra(x dto.TemplateExtra) error {
	for name, v := range map[string]string{
		"model_mapping":      x.ModelMapping,
		"status_code_mapping": x.StatusCodeMapping,
		"header_override":     x.HeaderOverride,
		"param_override":      x.ParamOverride,
	} {
		var obj map[string]any
		if strings.TrimSpace(v) != "" && (json.Unmarshal([]byte(v), &obj) != nil || obj == nil) {
			return fmt.Errorf("extra.%s 须为内容是 JSON 对象的字符串", name)
		}
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(x.Tag)); n > 64 {
		return errors.New("extra.tag 不能超过 64 个字符")
	}
	if x.RpmLimit < 0 {
		return errors.New("extra.rpm_limit 不能为负数")
	}
	if x.RpmRampMinutes < 0 || x.RpmRampMinutes > 60 {
		return errors.New("extra.rpm_ramp_minutes 须在 0–60 分钟")
	}
	if x.RpmRampMinutes > 0 && x.RpmLimit <= 0 {
		return errors.New("配置了爬坡时间就必须启用 RPM 上限")
	}
	return nil
}

// validProxyURL checks the egress address before it is sealed: socks5 only,
// host required (credentials allowed — they ride inside the ciphertext).
func validProxyURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "socks5" && u.Scheme != "socks5h") || u.Host == "" {
		return errors.New("出口代理须为 socks5:// 地址，如 socks5://user:pass@host:1080")
	}
	return nil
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

// groupNames maps the bound channel-group ids to their current names, so the
// list shows the group even though binding is locked at creation. Dangling
// ids (the group was deleted; Remove unbinds, older rows may linger) map to
// "" and the page renders a placeholder.
func (e *Templates) groupNames(ids []int) map[int]string {
	m := map[int]string{}
	keys := make([]int, 0, len(ids))
	seen := map[int]bool{}
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			keys = append(keys, id)
		}
	}
	if len(keys) == 0 {
		return m
	}
	var rows []models.ChannelGroup
	if err := e.Orm.Where("id IN ?", keys).Find(&rows).Error; err != nil {
		return m
	}
	for _, g := range rows {
		m[g.Id] = g.Name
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
	gids := make([]int, len(rows))
	for i, t := range rows {
		ids[i] = t.PoolId
		gids[i] = t.GroupId
	}
	*list = templateViews(rows, e.poolNames(ids), e.groupNames(gids))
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
	views := templateViews([]models.Template{row}, e.poolNames([]int64{row.PoolId}), e.groupNames([]int{row.GroupId}))
	*out = views[0]
	return nil
}

// resolveGroup 把表单的渠道分组绑定落实：模板不再直接选渠道类型，类型 =
// 所绑分组的类型（分组唯一持有一个类型，绑分组即定类型）。GroupId ≤ 0 拒
// （新建必选；存量未绑定行编辑时补选一次）。停用的分组不拒——「停用视同
// 未分组」的语义（折扣面价 1、模型可选按类型白名单）由下游
// （TypeRates/checkTypeModels）按需生效。
func (e *Templates) resolveGroup(c *dto.TemplateControl) (models.ChannelGroup, error) {
	if c.GroupId <= 0 {
		return models.ChannelGroup{}, errors.New("请选择渠道分组")
	}
	var g models.ChannelGroup
	if err := e.Orm.First(&g, "id = ?", c.GroupId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return models.ChannelGroup{}, errors.New("所选渠道分组不存在")
		}
		return models.ChannelGroup{}, err
	}
	return g, nil
}

// validate 模板表单：名称、类型、地址（可用 http 内网，super 填）、模型、
// 站点存在且在接收新渠道（站点只允许选择启用的）。远端分组须在该站点
// new-api 的分组列表里——渠道的 group 只有命中其中之一才会被路由。
// group 是已按 c.GroupId 解析的绑定（resolveGroup），类型的校验与落库
// 全用它的 ChannelType。注意函数内的局部变量 group 是另一个概念——站点
// 远端 new-api 的路由分组字符串。
func (e *Templates) validate(ctx context.Context, c dto.TemplateControl, bound models.ChannelGroup) error {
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
	// 模型范围：绑定分组以其 Models 接管（范围必选非空），停用组/存量未
	// 绑定行按「可选模型」页的类型白名单（有配置的越界拒，无配置不限制）
	if err := checkTypeModels(e.Orm, bound, c.Models); err != nil {
		return err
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
	if !slices.Contains(types, bound.ChannelType) {
		return errors.New("不支持的供应商类型（该站点类型仅支持 OpenAI/Azure/Anthropic/OpenRouter/Gemini/AWS/VertexAI）")
	}
	group := strings.TrimSpace(c.GroupName)
	if group == "" || len(group) > 64 || strings.Contains(group, ",") {
		return errors.New("必须选择一个分组（单个，不超过 64 字符）")
	}
	if c.Extra != nil {
		if err := validateExtra(*c.Extra); err != nil {
			return err
		}
	}
	if raw := strings.TrimSpace(c.ProxyUrl); raw != "" {
		if err := validProxyURL(raw); err != nil {
			return err
		}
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

// fields are the shared columns of insert and update; group_id is the bound
// channel group（创建后锁定，编辑仅存量未绑定行可补选）, channel_type is its
// derived snapshot, and group_name is the remote group picked from the bound
// pool's list. enabled is not here —
// the list's status switch owns it. 结算折扣不落在模板上（按渠道分组配置，
// 见 service/channels 的 TypeRates）。extra 随表单全量替换（nil 清空）；代理是密文
// 列，不在此处——Insert/Update 按 ProxyUrl/ProxyClear 单独处理
//（留空保持、勾选清除）。
func fields(c dto.TemplateControl, by int, group models.ChannelGroup) map[string]any {
	var extra any
	if m := extraModel(group.ChannelType, c.Extra); m != nil {
		b, err := json.Marshal(m)
		if err != nil {
			return nil // unreachable: the struct is plain strings and *int
		}
		extra = string(b)
	}
	return map[string]any{"name": c.Name, "group_id": group.Id, "channel_type": group.ChannelType,
		"base_url": strings.TrimSpace(c.BaseURL),
		"models": c.Models, "group_name": strings.TrimSpace(c.GroupName),
		"pool_id": c.PoolId, "priority": c.Priority, "weight": c.Weight,
		"extra": extra, "update_by": by}
}

// sealProxy encrypts a validated egress address under the channel-key subkey
// with a fixed field label: the ciphertext rides the template row and the
// channel's spec snapshot unchanged (the label binds it to "a template
// proxy", which is all the swap resistance this needs — the operator sets
// every proxy there is).
func sealProxy(raw string) []byte {
	return runtime.Box().ChannelKey.Seal(channels.ProxyField, []byte(raw))
}

// Insert 建模板（唯一名称）：渠道分组必绑，类型取分组的（派生快照）。
func (e *Templates) Insert(ctx context.Context, c dto.TemplateControl, by int, byName string) (int, error) {
	c.Name = strings.TrimSpace(c.Name)
	g, err := e.resolveGroup(&c)
	if err != nil {
		return 0, ValidationError{err}
	}
	if err := e.validate(ctx, c, g); err != nil {
		return 0, ValidationError{err}
	}
	var dup int64
	if err := e.Orm.Model(&models.Template{}).Where("name = ?", c.Name).Count(&dup).Error; err != nil {
		return 0, err
	}
	if dup > 0 {
		return 0, ValidationError{errors.New("模板名称已存在")}
	}
	var proxySealed []byte
	if raw := strings.TrimSpace(c.ProxyUrl); raw != "" {
		proxySealed = sealProxy(raw)
	}
	row := models.Template{Name: c.Name, GroupId: g.Id, ChannelType: g.ChannelType,
		BaseUrl: strings.TrimSpace(c.BaseURL),
		Models: c.Models, GroupName: strings.TrimSpace(c.GroupName), PoolId: c.PoolId,
		Priority: c.Priority, Weight: c.Weight, Enabled: true,
		Extra: extraModel(g.ChannelType, c.Extra),
		ProxySealed: proxySealed}
	row.CreateBy = by
	if err := e.Orm.WithContext(ctx).Create(&row).Error; err != nil {
		// 软删的模板行仍占 name 的唯一索引：这里撞上的 1062 是"名字被一个
		// 已删除模板占用"，是 callers 能自己解决的问题，给出明确文案。
		if nameTaken(err) {
			return 0, ValidationError{errors.New("模板名称已被一个已删除的模板占用，请换一个名称")}
		}
		return 0, err
	}
	e.audit(ctx, by, byName, "template.create", row.Id, c, g)
	return row.Id, nil
}

// nameTaken tells a unique-index collision on the template's name column.
func nameTaken(err error) bool {
	s := err.Error()
	return strings.Contains(s, "Duplicate entry") && strings.Contains(s, "idx_nasub_template_name")
}

// Update 改模板；站点钉死（设计 B3 修订）：模板建后不改站点——已上号渠道
// 按原站点投放与结算，同一模板的渠道换站点会分家（旧渠道留原站点的
// placement，新投放进新站点，对账口径随之错位）。要换站点就新建模板。
func (e *Templates) Update(ctx context.Context, req dto.TemplateUpdateReq, by int, byName string) error {
	c := req.TemplateControl
	c.Name = strings.TrimSpace(c.Name)
	var row models.Template
	if err := e.Orm.Select("id", "pool_id", "group_id").First(&row, "id = ?", req.Id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ValidationError{errors.New("模板不存在")}
		}
		return err
	}
	if c.PoolId != row.PoolId {
		return ValidationError{errors.New("模板站点不可修改，请保持原站点或新建模板")}
	}
	// 渠道分组绑定创建后锁定（口径同站点钉死）：换绑等于换类型与模型口径，
	// 已上号渠道按原绑定投放与结算，换绑会让同一模板的渠道分家。存量未绑定
	// 行（group_id = 0，迁移只回填到类型已有分组的）允许补选一次，保存即锁定。
	if row.GroupId > 0 && c.GroupId != row.GroupId {
		return ValidationError{errors.New("模板渠道分组不可修改，请保持原绑定或新建模板")}
	}
	g, err := e.resolveGroup(&c)
	if err != nil {
		return ValidationError{err}
	}
	if err := e.validate(ctx, c, g); err != nil {
		return ValidationError{err}
	}
	var dup int64
	if err := e.Orm.Model(&models.Template{}).Where("name = ? AND id <> ?", c.Name, req.Id).Count(&dup).Error; err != nil {
		return err
	}
	if dup > 0 {
		return ValidationError{errors.New("模板名称已被使用")}
	}
	// 代理是密文列且不回显：填了换新（重新加密），留空保持，勾选清除。
	if raw := strings.TrimSpace(c.ProxyUrl); raw != "" {
		if err := e.Orm.WithContext(ctx).Model(&models.Template{}).Where("id = ?", req.Id).
			Update("proxy_sealed", sealProxy(raw)).Error; err != nil {
			return err
		}
	} else if c.ProxyClear {
		if err := e.Orm.WithContext(ctx).Model(&models.Template{}).Where("id = ?", req.Id).
			Update("proxy_sealed", gorm.Expr("NULL")).Error; err != nil {
			return err
		}
	}
	db := e.Orm.WithContext(ctx).Model(&models.Template{}).Where("id = ?", req.Id).Updates(fields(c, by, g))
	if db.Error != nil {
		if nameTaken(db.Error) {
			return ValidationError{errors.New("模板名称已被一个已删除的模板占用，请换一个名称")}
		}
		return db.Error
	}
	if db.RowsAffected == 0 {
		return ValidationError{errors.New("模板不存在")}
	}
	e.audit(ctx, by, byName, "template.update", req.Id, c, g)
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

func (e *Templates) audit(ctx context.Context, by int, byName, action string, id int, c dto.TemplateControl, group models.ChannelGroup) {
	// 审计只记"有没有"，不记值：extra 里可能是请求头覆盖这类敏感内容，
	// 代理地址则干脆全程密文（这里连密文都不落）。channel_type 是所绑
	// 分组的派生值。
	d := audit.Detail{"name": c.Name, "group_id": c.GroupId, "channel_type": group.ChannelType,
		"pool_id": c.PoolId, "group_name": c.GroupName}
	if c.Extra != nil {
		keys := make([]string, 0, 8)
		for k, set := range map[string]bool{
			"other": c.Extra.Other != "", "model_mapping": c.Extra.ModelMapping != "",
			"status_code_mapping": c.Extra.StatusCodeMapping != "", "header_override": c.Extra.HeaderOverride != "",
			"param_override": c.Extra.ParamOverride != "", "auto_ban": c.Extra.AutoBan != nil,
			"tag": c.Extra.Tag != "", "openai_organization": c.Extra.OpenAIOrganization != ""} {
			if set {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		d["extra_keys"] = keys
	}
	switch {
	case strings.TrimSpace(c.ProxyUrl) != "":
		d["proxy"] = "set"
	case c.ProxyClear:
		d["proxy"] = "clear"
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: action,
		Target: "template", TargetID: itoa(id), Success: true, Detail: d})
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
