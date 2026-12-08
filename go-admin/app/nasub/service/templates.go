package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/dbx"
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

// verrf is the shorthand for hand-wrapping a ValidationError:
// verrf("模板不存在") / verrf("模型数超过上限 %d", n). The text stays the
// key the ErrCodes registry reverse-maps (errcode_test keeps both in sync);
// this only collapses the wrap boilerplate. An already-built error still
// wraps as ValidationError{err}.
func verrf(format string, a ...any) error {
	return ValidationError{fmt.Errorf(format, a...)}
}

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

func templateViews(rows []models.Template, pools map[int64]poolStatus, groups map[int]string) []dto.TemplateView {
	out := make([]dto.TemplateView, len(rows))
	for i, t := range rows {
		gids := channels.GroupIdList(t.GroupIds)
		names := make([]string, 0, len(gids))
		for _, gid := range gids { // 名字按存储序对应；悬空 id 映射 "" 由前端占位
			names = append(names, groups[gid])
		}
		ps := pools[t.PoolId]
		out[i] = dto.TemplateView{ID: int64(t.Id), Name: t.Name, GroupIds: gids,
			ChannelGroupNames: names, ChannelType: t.ChannelType,
			BaseURL: t.BaseUrl, Models: t.Models, GroupName: t.GroupName, PoolId: t.PoolId,
			PoolName: ps.name, PoolAcceptNew: ps.acceptNew, PoolReason: ps.reason,
			Priority: t.Priority, Weight: t.Weight, Enabled: t.Enabled,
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
		"model_mapping":       x.ModelMapping,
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

// validProxyURL checks the egress address before it is sealed: host required
// (credentials allowed — they ride inside the ciphertext). Same schemes as
// the dialing mechanism (newapi.WithProxy): http/https/socks5/socks5h.
func validProxyURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || !slices.Contains([]string{"http", "https", "socks5", "socks5h"}, u.Scheme) {
		return errors.New("出口代理须为 http(s):// 或 socks5(h):// 地址，如 socks5://user:pass@host:1080")
	}
	return nil
}

// poolStatus is what the template list shows about a row's bound pool: the
// name plus its disable state（accept_new + 运行时连接原因）——列表据此给
// 「已停收/已停用」标记（行仍显示：管理面要看得见受影响面）。
type poolStatus struct {
	name      string
	acceptNew bool
	reason    string
}

// poolStatusOf maps the pool ids the rows carry to their current name and
// disable state, so the pages show a pool even when it stopped taking new
// channels.
func (e *Templates) poolStatusOf(ids []int64) map[int64]poolStatus {
	m := map[int64]poolStatus{}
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
	if live := runtime.Pools(); live != nil {
		for _, p := range rows {
			ps := poolStatus{name: p.Name, acceptNew: p.AcceptNew}
			if lp := live.Get(int64(p.Id)); lp != nil {
				ps.reason = lp.Reason
			}
			m[int64(p.Id)] = ps
		}
		return m
	}
	for _, p := range rows { // 运行时未加载（单测）：只给名字与落库的启停位
		m[int64(p.Id)] = poolStatus{name: p.Name, acceptNew: p.AcceptNew}
	}
	return m
}

// joinGroupIds is the stored shape of the 渠道分组 binding column（逗号分隔
// id，同 Models 的分隔口径）。
func joinGroupIds(ids []int) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.Itoa(id))
	}
	return strings.Join(parts, ",")
}

// remoteGroups splits the form's remote new-api group selection into trimmed
// names, empty entries dropped. 校验保证逐个非空且在该站点列表里，这里只负责
// 清洗出落库值。
func remoteGroups(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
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
		q = q.Where("name LIKE ? ESCAPE '\\'", "%"+channels.EscapeLike(c.Name)+"%")
	}
	if c.PoolId > 0 {
		q = q.Where("pool_id = ?", c.PoolId)
	}
	if c.ChannelType > 0 {
		q = q.Where("channel_type = ?", c.ChannelType)
	}
	q = dbx.EnabledScope(q, "enabled", c.All)
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub templates count: %s", err)
		return err
	}
	if err := dbx.PageScope(q, c.GetPageIndex(), c.GetPageSize()).Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub templates page: %s", err)
		return err
	}
	ids := make([]int64, len(rows))
	var gids []int
	for i, t := range rows {
		ids[i] = t.PoolId
		gids = append(gids, channels.GroupIdList(t.GroupIds)...)
	}
	*list = templateViews(rows, e.poolStatusOf(ids), e.groupNames(gids))
	return nil
}

// Get 单个模板。
func (e *Templates) Get(id int, out *dto.TemplateView) error {
	var row models.Template
	if err := e.Orm.First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return verrf("模板不存在")
		}
		return err
	}
	views := templateViews([]models.Template{row}, e.poolStatusOf([]int64{row.PoolId}), e.groupNames(channels.GroupIdList(row.GroupIds)))
	*out = views[0]
	return nil
}

// resolveGroups 把表单的渠道分组集合落实：模板不再直接选渠道类型，类型 =
// 绑定分组的公共类型。集合必选非空，逐个须存在且不重复，全部同渠道类型
// （同类型约束：ChannelType 快照单值，模板只推一种类型）。编辑可增删分组
// （多选口径），校验同新建。停用的分组不拒——「停用视同未分组」的语义
// （折扣面价 1、模型可选按类型白名单）由下游（TypeRates/checkTypeModels）
// 按需生效。
func (e *Templates) resolveGroups(c *dto.TemplateControl) ([]models.ChannelGroup, error) {
	if len(c.GroupIds) == 0 {
		return nil, errors.New("请选择渠道分组")
	}
	var gs []models.ChannelGroup
	if err := e.Orm.Where("id IN ?", c.GroupIds).Find(&gs).Error; err != nil {
		return nil, err
	}
	byId := make(map[int]models.ChannelGroup, len(gs))
	for _, g := range gs {
		byId[g.Id] = g
	}
	out := make([]models.ChannelGroup, 0, len(c.GroupIds))
	ctype := 0
	seen := map[int]bool{}
	for _, id := range c.GroupIds {
		if id <= 0 {
			return nil, errors.New("请选择渠道分组")
		}
		if seen[id] {
			return nil, errors.New("渠道分组重复选择")
		}
		seen[id] = true
		g, ok := byId[id]
		if !ok {
			return nil, errors.New("所选渠道分组不存在")
		}
		if ctype == 0 {
			ctype = g.ChannelType
		} else if g.ChannelType != ctype {
			return nil, errors.New("所选渠道分组的类型不一致，须为同一供应商类型的分组")
		}
		out = append(out, g)
	}
	return out, nil
}

// validate 模板表单：名称、类型、地址（可用 http 内网，super 填）、模型、
// 站点存在且在接收新渠道（站点只允许选择启用的）。远端分组可多选，逐个须
// 在该站点 new-api 的分组列表里——渠道的 group 只有命中其中之一才会被路由。
// bound 是已按 c.GroupIds 解析的绑定集合（resolveGroups，同类型非空），类型
// 的校验与落库全用其公共类型。注意函数内的局部变量 groups 是另一个概念——
// 站点远端 new-api 的路由分组列表。
func (e *Templates) validate(ctx context.Context, c dto.TemplateControl, bound []models.ChannelGroup) error {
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
	// 模型范围：启用绑定分组以各自 Models 接管（声明须落在每一个启用分组
	// 范围内，交集口径），全部停用/存量未绑定行按「可选模型」页的类型白名
	// 单（有配置的越界拒，无配置不限制）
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
	if !slices.Contains(types, bound[0].ChannelType) {
		return errors.New("不支持的供应商类型（该站点类型仅支持 OpenAI/Azure/Anthropic/OpenRouter/Gemini/AWS/VertexAI）")
	}
	// 远端 new-api 分组可多选：逐个非空、不超长、不重复，且都在该站点的
	// 分组列表里（落库为逗号分隔，new-api 渠道的 group 本就是逗号分隔串）。
	picked := remoteGroups(c.GroupName)
	if len(picked) == 0 {
		return errors.New("必须选择至少一个分组（远端 new-api 分组）")
	}
	seenGroup := map[string]bool{}
	for _, g := range picked {
		if len(g) > 64 {
			return fmt.Errorf("分组 %s 超过 64 字符", g)
		}
		if seenGroup[g] {
			return fmt.Errorf("分组 %s 重复选择", g)
		}
		seenGroup[g] = true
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
	for _, g := range picked {
		if !slices.Contains(groups, g) {
			return fmt.Errorf("分组 %s 不在该站点的 new-api 分组列表中", g)
		}
	}
	return nil
}

// fields are the shared columns of insert and update; group_ids is the bound
// channel-group set（逗号分隔，编辑可增删）, channel_type is the set's common
// type snapshot, and group_name is the remote group(s) picked from the bound
// pool's list（逗号分隔多选）. enabled is not here —
// the list's status switch owns it. 结算折扣不落在模板上（按渠道分组配置，
// 见 service/channels 的 TypeRates）。extra 随表单全量替换（nil 清空）；代理是密文
// 列，不在此处——Insert/Update 按 ProxyUrl/ProxyClear 单独处理
// （留空保持、勾选清除）。
func fields(c dto.TemplateControl, by int, groups []models.ChannelGroup) map[string]any {
	var extra any
	if m := extraModel(groups[0].ChannelType, c.Extra); m != nil {
		b, err := json.Marshal(m)
		if err != nil {
			return nil // unreachable: the struct is plain strings and *int
		}
		extra = string(b)
	}
	return map[string]any{"name": c.Name, "group_ids": joinGroupIds(c.GroupIds), "channel_type": groups[0].ChannelType,
		"base_url": strings.TrimSpace(c.BaseURL),
		"models":   c.Models, "group_name": strings.Join(remoteGroups(c.GroupName), ","),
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

// Insert 建模板（唯一名称）：渠道分组必绑（可多选、同类型），类型取集合
// 的公共类型（派生快照）。
func (e *Templates) Insert(ctx context.Context, c dto.TemplateControl, by int, byName string) (int, error) {
	c.Name = strings.TrimSpace(c.Name)
	gs, err := e.resolveGroups(&c)
	if err != nil {
		return 0, ValidationError{err}
	}
	if err := e.validate(ctx, c, gs); err != nil {
		return 0, ValidationError{err}
	}
	var dup int64
	if err := e.Orm.Model(&models.Template{}).Where("name = ?", c.Name).Count(&dup).Error; err != nil {
		return 0, err
	}
	if dup > 0 {
		return 0, verrf("模板名称已存在")
	}
	var proxySealed []byte
	if raw := strings.TrimSpace(c.ProxyUrl); raw != "" {
		proxySealed = sealProxy(raw)
	}
	row := models.Template{Name: c.Name, GroupIds: joinGroupIds(c.GroupIds), ChannelType: gs[0].ChannelType,
		BaseUrl: strings.TrimSpace(c.BaseURL),
		Models:  c.Models, GroupName: strings.Join(remoteGroups(c.GroupName), ","), PoolId: c.PoolId,
		Priority: c.Priority, Weight: c.Weight, Enabled: true,
		Extra:       extraModel(gs[0].ChannelType, c.Extra),
		ProxySealed: proxySealed}
	row.CreateBy = by
	if err := e.Orm.WithContext(ctx).Create(&row).Error; err != nil {
		// 软删的模板行仍占 name 的唯一索引：这里撞上的 1062 是"名字被一个
		// 已删除模板占用"，是 callers 能自己解决的问题，给出明确文案。
		if nameTaken(err) {
			return 0, verrf("模板名称已被一个已删除的模板占用，请换一个名称")
		}
		return 0, err
	}
	e.audit(ctx, by, byName, "template.create", row.Id, c, gs)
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
	if err := e.Orm.Select("id", "pool_id").First(&row, "id = ?", req.Id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return verrf("模板不存在")
		}
		return err
	}
	if c.PoolId != row.PoolId {
		return verrf("模板站点不可修改，请保持原站点或新建模板")
	}
	// 渠道分组绑定多选口径：编辑可增删分组（同类型集合，校验同新建）——
	// 绑定只影响之后的匹配上号与折扣口径，已上号渠道按其批次分组投放与
	// 结算，不受换绑影响。站点仍钉死（设计 B3 修订，见上）。
	gs, err := e.resolveGroups(&c)
	if err != nil {
		return ValidationError{err}
	}
	if err := e.validate(ctx, c, gs); err != nil {
		return ValidationError{err}
	}
	var dup int64
	if err := e.Orm.Model(&models.Template{}).Where("name = ? AND id <> ?", c.Name, req.Id).Count(&dup).Error; err != nil {
		return err
	}
	if dup > 0 {
		return verrf("模板名称已被使用")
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
	db := e.Orm.WithContext(ctx).Model(&models.Template{}).Where("id = ?", req.Id).Updates(fields(c, by, gs))
	if db.Error != nil {
		if nameTaken(db.Error) {
			return verrf("模板名称已被一个已删除的模板占用，请换一个名称")
		}
		return db.Error
	}
	if db.RowsAffected == 0 {
		return verrf("模板不存在")
	}
	e.audit(ctx, by, byName, "template.update", req.Id, c, gs)
	return nil
}

// SetEnabled 快捷启停（状态开关，参考站点管理）：只动 enabled，
// 其余字段不校验不改。启用方向须过站点闸门——站点禁用（accept_new=false）
// 或连接不可用的模板不能被（重新）点亮：那是「站点禁用 → 模板不可用」的
// 一半闭环（另一半在选择面 Types 的过滤）；停用方向永远放行——那是管理员
// 对受影响模板的正常处置手段。
func (e *Templates) SetEnabled(ctx context.Context, req dto.TemplateStatusReq, by int, byName string) error {
	if req.Enabled {
		var row models.Template
		if err := e.Orm.Select("id", "pool_id").First(&row, "id = ?", req.Id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("模板不存在")
			}
			return err
		}
		var pool models.Pool
		if err := e.Orm.First(&pool, "id = ?", row.PoolId).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return verrf("模板绑定的站点不存在，无法启用")
			}
			return err
		}
		if !pool.AcceptNew {
			return verrf("模板绑定的站点已停止接收新渠道，无法启用；请先启用站点")
		}
		// 站点连接现状只在运行时已加载时校验（生产常驻；单测无运行时，跳过
		// 不损闸门——落库的 accept_new 已拦住禁用站点）。
		if live := runtime.Pools(); live != nil {
			if lp := live.Get(row.PoolId); lp == nil || lp.API == nil {
				return verrf("模板绑定的站点连接不可用，无法启用；请稍后重试")
			}
		}
	}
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

func (e *Templates) audit(ctx context.Context, by int, byName, action string, id int, c dto.TemplateControl, groups []models.ChannelGroup) {
	// 审计只记"有没有"，不记值：extra 里可能是请求头覆盖这类敏感内容，
	// 代理地址则干脆全程密文（这里连密文都不落）。channel_type 是绑定集合
	// 的公共类型派生值。
	d := audit.Detail{"name": c.Name, "group_ids": c.GroupIds, "channel_type": groups[0].ChannelType,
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
