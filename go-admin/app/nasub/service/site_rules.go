package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// site_rules.go —— 站点推送规则的读取/添加/修改/启停与上游分组缓存。
// 规则面只有配置，消费方（按分流阈值攒密钥、按规则推送、EffectiveRate
// 实时折扣）从这里读。
//
// 不变量：表格按需添加——没添加过的分类不显示（「没有数据就不展示」）；
// 同站点同分类至多一条（uniqueIndex site_id+channel_type，添加时显式
// 拒绝重复）；分类来自启用目录（nasub_channel_types），落库即定不可改；
// 规则行只有启停与字段编辑，不做删除。

// defaultSiteRule 一个站点某分类的默认规则：全禁用、分流 1、分组
// default、黑名单与模型折扣空。添加时的出厂值底。
func defaultSiteRule(siteId int, channelType string) models.SitePushRule {
	return models.SitePushRule{
		SiteId: siteId, ChannelType: channelType,
		GroupName: "default", Split: models.SiteRuleSplitMin,
	}
}

// ListRules 站点已添加的规则清单（按启用目录的 sort,id 顺序，纯读）——
// 没添加过的分类不显示；目录停用的分类行留库也不显示。
func (e *Sites) ListRules(ctx context.Context, siteId int) ([]dto.SitePushRuleItem, error) {
	types, err := EnabledValues(ctx, e.Orm)
	if err != nil {
		e.Log.Errorf("nasub site rule catalog: %s", err)
		return nil, err
	}
	var rows []models.SitePushRule
	if err := e.Orm.WithContext(ctx).Where("site_id = ?", siteId).
		Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub site rule list: %s", err)
		return nil, err
	}
	byType := make(map[string]models.SitePushRule, len(rows))
	for _, r := range rows {
		byType[r.ChannelType] = r
	}
	out := make([]dto.SitePushRuleItem, 0, len(rows))
	for _, ct := range types {
		if row, ok := byType[ct]; ok {
			out = append(out, ruleView(row))
		}
	}
	return out, nil
}

// validateRuleFields 分组/分流/模型明细的字段校验与归一——添加与修改共
// 用同一套口径，文案与 ErrCodes 注册表逐字一致。
func validateRuleFields(item dto.SitePushRuleFields) (string, []dto.SiteRuleModel, error) {
	group := NormalizeGroups(item.GroupName)
	if group == "" {
		return "", nil, verrf("请选择上游分组")
	}
	if len([]rune(group)) > 255 {
		return "", nil, verrf("分组名过长")
	}
	if item.Split < models.SiteRuleSplitMin || item.Split > models.SiteRuleSplitMax {
		return "", nil, verrf("分流须为 1 至 10 的整数")
	}
	modelsLine, err := normalizeRuleModels(item.Models)
	if err != nil {
		return "", nil, err
	}
	return group, modelsLine, nil
}

// AddRule 添加一条规则（表格的「添加」入口）：分类须在启用目录内，且该
// 站点尚未添加过——同站点同分类至多一条，重复显式拒绝；启用状态出厂为
// 关闭，「同意推送」走启停开关。
func (e *Sites) AddRule(ctx context.Context, siteId int, req dto.SitePushRuleAddReq) error {
	types, err := EnabledValues(ctx, e.Orm)
	if err != nil {
		e.Log.Errorf("nasub site rule catalog: %s", err)
		return err
	}
	if !slices.Contains(types, req.ChannelType) {
		return verrf("渠道分类不存在或已停用")
	}
	group, modelLines, err := validateRuleFields(dto.SitePushRuleFields{
		GroupName: req.GroupName, Split: req.Split, Models: req.Models,
	})
	if err != nil {
		return err
	}
	var count int64
	if err := e.Orm.WithContext(ctx).Model(&models.SitePushRule{}).
		Where("site_id = ? AND channel_type = ?", siteId, req.ChannelType).Count(&count).Error; err != nil {
		e.Log.Errorf("nasub site rule dup check: %s", err)
		return err
	}
	if count > 0 {
		return verrf("该渠道分类已添加过推送规则")
	}
	modelsJSON := ""
	if len(modelLines) > 0 {
		raw, err := json.Marshal(modelLines)
		if err != nil {
			return err
		}
		modelsJSON = string(raw)
	}
	row := defaultSiteRule(siteId, req.ChannelType)
	row.GroupName = group
	row.Split = req.Split
	row.Models = modelsJSON
	if err := e.Orm.WithContext(ctx).Create(&row).Error; err != nil {
		e.Log.Errorf("nasub site rule add: %s", err)
		return err
	}
	return nil
}

// UpdateRule 改一条已添加规则的字段（分类落库即定，不在表单里）：按
// (site_id, rid) 定位。
func (e *Sites) UpdateRule(ctx context.Context, siteId, rid int, req dto.SitePushRuleUpdateReq) error {
	var row models.SitePushRule
	if err := e.Orm.WithContext(ctx).Where("site_id = ? AND id = ?", siteId, rid).
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return verrf("推送规则不存在")
		}
		e.Log.Errorf("nasub site rule get: %s", err)
		return err
	}
	group, modelLines, err := validateRuleFields(dto.SitePushRuleFields{
		GroupName: req.GroupName, Split: req.Split, Models: req.Models,
	})
	if err != nil {
		return err
	}
	modelsJSON := ""
	if len(modelLines) > 0 {
		raw, err := json.Marshal(modelLines)
		if err != nil {
			return err
		}
		modelsJSON = string(raw)
	}
	if err := e.Orm.WithContext(ctx).Model(&models.SitePushRule{}).
		Where("id = ?", row.Id).Updates(map[string]interface{}{
		"group_name": group, "split": req.Split, "models": modelsJSON,
	}).Error; err != nil {
		e.Log.Errorf("nasub site rule update: %s", err)
		return err
	}
	return nil
}

// SetRuleStatus 启停一个分类的规则：启用 = 同意该分类向此站点推送。按
// (site_id, channel_type) 定位，行须已添加。只动开关，字段与分类不受影响。
func (e *Sites) SetRuleStatus(ctx context.Context, siteId int, channelType string, enabled bool) error {
	res := e.Orm.WithContext(ctx).Model(&models.SitePushRule{}).
		Where("site_id = ? AND channel_type = ?", siteId, channelType).
		Update("enabled", enabled)
	if res.Error != nil {
		e.Log.Errorf("nasub site rule status: %s", res.Error)
		return res.Error
	}
	if res.RowsAffected == 0 {
		if rowsExist(ctx, e.Orm, &models.SitePushRule{}, "site_id = ? AND channel_type = ?", siteId, channelType) {
			return nil // 同值启停：MySQL 按变更行数计 0，行其实在
		}
		return verrf("推送规则不存在")
	}
	return nil
}

// EffectiveRate 实时结算折扣：结算/计费方按 (站点, 分类, 模型) **当场**
// 查最新规则，不落推送时快照——折扣的编辑、启停即时作用于后续结算。折扣
// 只在模型明细里逐模型配置：模型明细里启用的行命中即用其折扣；停用行不
// 推送、结算方不该查到它，兜底按面值 1；不在明细里的模型（含规则行不存
// 在——展示面的虚拟行没被落过库）按面值 1；目录停用的分类行仍在库，折扣
// 照常生效——停用只撤「推送」，不追溯存量渠道的账。折扣 0（免结算）是合
// 法值，与「不在明细=1」严格区分。
//
// 注意：这是**推送/展示口径**。结算出账（Settlements.computeDay）自
// 2026-12 起改走「用户折扣分组（组启用）> 推送规则（行启停不参与）> 面值」
// 的链——结算折扣不再与本函数对齐，规则停用行的折扣也照算。
func (e *Sites) EffectiveRate(ctx context.Context, siteId int, channelType, model string) (float64, error) {
	var row models.SitePushRule
	err := e.Orm.WithContext(ctx).Where("site_id = ? AND channel_type = ?", siteId, channelType).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 1, nil
	}
	if err != nil {
		e.Log.Errorf("nasub site rule effective rate: %s", err)
		return 0, err
	}
	for _, line := range parseRuleModels(row.Models) {
		if line.Model == model {
			if line.Enabled {
				return line.Rate, nil
			}
			return 1, nil // 停用行不推送；即便被查到也按面值兜底
		}
	}
	return 1, nil
}

// Groups 站点的上游分组：缓存命中直接回（自动，前端不展示缓存态），未
// 命中经站点凭据现场拉取并回存；refresh=1 强制重拉。分组属于地址——改
// 地址时由 Update 作废缓存。
func (e *Sites) Groups(ctx context.Context, siteId int, refresh bool) (*dto.SiteGroupsView, error) {
	var row models.Site
	if err := e.Orm.WithContext(ctx).First(&row, "id = ?", siteId).Error; err != nil {
		return nil, verrf("站点不存在或已删除")
	}
	if !refresh && row.GroupsJSON != "" {
		var groups []string
		if err := json.Unmarshal([]byte(row.GroupsJSON), &groups); err == nil && len(groups) > 0 {
			return &dto.SiteGroupsView{Groups: groups}, nil
		}
		// 缓存损坏（空/不可解析）：视同未取过，走现场拉取
	}
	client, err := e.clientFor(row)
	if err != nil {
		return nil, err
	}
	groups, err := client.Groups(ctx)
	if err != nil {
		return nil, probeFail(err)
	}
	now := time.Now().Unix()
	raw, err := json.Marshal(groups)
	if err != nil {
		return nil, err
	}
	if err := e.Orm.WithContext(ctx).Model(&models.Site{}).Where("id = ?", siteId).
		Updates(map[string]interface{}{"groups_json": string(raw), "groups_fetched_at": now}).Error; err != nil {
		e.Log.Errorf("nasub site groups cache: %s", err)
		return nil, err
	}
	return &dto.SiteGroupsView{Groups: groups}, nil
}

// SiteModels 站点登录账号可用的模型清单：实时经站点凭据拉取——模型明细
// 的取数来源，站点侧增删模型后这里即时跟上。站点侧为空（还没建渠道，
// new-api 的可用模型按渠道聚合）时回退本地模型目录的启用名单，按分类
// 过滤——目录是维护好的名单，不该让下拉空着。失败走 probeFail 固定文案。
func (e *Sites) SiteModels(ctx context.Context, siteId int, channelType string) (*dto.SiteModelsView, error) {
	var row models.Site
	if err := e.Orm.WithContext(ctx).First(&row, "id = ?", siteId).Error; err != nil {
		return nil, verrf("站点不存在或已删除")
	}
	client, err := e.clientFor(row)
	if err != nil {
		return nil, err
	}
	names, err := client.UserModels(ctx)
	if err != nil {
		return nil, probeFail(err)
	}
	if len(names) == 0 {
		q := e.Orm.WithContext(ctx).Model(&models.ModelConfig{}).
			Where("enabled = ?", true)
		if channelType != "" {
			q = q.Where("channel_type = ?", channelType)
		}
		if err := q.Order("model ASC").Pluck("model", &names).Error; err != nil {
			e.Log.Errorf("nasub site models fallback: %s", err)
			return nil, err
		}
	}
	return &dto.SiteModelsView{Models: names}, nil
}

// NormalizeGroups 归一分组多选：逗号分隔串拆开、去空白项、逐项 trim、
// 保序去重、重新 join。前端多选器的存储形态。
func NormalizeGroups(s string) string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return strings.Join(out, ",")
}

// normalizeRuleModels 归一模型明细：名字 trim 去空、保序去重（先出现的
// 行为准）、数量与名字长度封顶、每项折扣 0~2。序列化由调用方做，落库形
// 态即提交顺序。
func normalizeRuleModels(in []dto.SiteRuleModel) ([]dto.SiteRuleModel, error) {
	if len(in) > models.SiteRuleModelsMax {
		return nil, verrf("模型明细最多 500 个")
	}
	out := make([]dto.SiteRuleModel, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, line := range in {
		name := strings.TrimSpace(line.Model)
		if name == "" || seen[name] {
			continue
		}
		if len([]rune(name)) > models.SiteRuleModelName {
			return nil, verrf("模型明细的模型名最多 128 个字符")
		}
		if line.Rate < models.SiteRuleRateMin || line.Rate > models.SiteRuleRateMax {
			return nil, verrf("折扣须在 0 至 2 之间（0.1 = 一折）")
		}
		seen[name] = true
		out = append(out, dto.SiteRuleModel{Model: name, Rate: line.Rate, Enabled: line.Enabled})
	}
	return out, nil
}

// parseRuleModels 解析模型明细 JSON；解析失败当空明细——存量/损坏数据
// 不该挡住展示或让计费炸掉，保存即重写。
func parseRuleModels(raw string) []dto.SiteRuleModel {
	var lines []dto.SiteRuleModel
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &lines)
	}
	return lines
}

func ruleView(r models.SitePushRule) dto.SitePushRuleItem {
	lines := parseRuleModels(r.Models)
	if lines == nil {
		lines = []dto.SiteRuleModel{}
	}
	return dto.SitePushRuleItem{
		Id: r.Id, ChannelType: r.ChannelType, GroupName: r.GroupName,
		Split: r.Split, Models: lines, Enabled: r.Enabled,
	}
}
