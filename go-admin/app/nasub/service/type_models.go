package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// TypeModels is the per-supplier-type model whitelist CRUD（配置页为母子表：
// 左边供应商类型，右边该类型的模型清单）。一行一个渠道类型；无行 = 未
// 配置（模板表单该类型可自由填写模型）。清单只增不删：不要的模型停用
//（Disabled 子集），停用即退出可选范围、随时可启用；空清单仍被拒——
// 「解除限制」已下线，无行 = 未配置仍由迁移种子兜底。
type TypeModels struct {
	service.Service
}

// List 全部已配置的行（无分页：行数上限 = AllowedChannelTypes 的长度）。
func (e *TypeModels) List() ([]dto.TypeModelsView, error) {
	var rows []models.TypeModels
	if err := e.Orm.Order("channel_type").Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub type models list: %s", err)
		return nil, err
	}
	out := make([]dto.TypeModelsView, len(rows))
	for i, r := range rows {
		out[i] = dto.TypeModelsView{ChannelType: r.ChannelType, Models: r.Models, Disabled: r.Disabled}
	}
	return out, nil
}

// maxTypeModels 每类型模型数上限：模板的可选项，超出这个量级的清单
// 本身就该先治理（模板表单的多选框也不堪滚动）。
const maxTypeModels = 200

// Save 保存一个类型的清单：upsert（trim/去重后落库）。models 为全量名单，
// 空清单被拒；disabled 为其中停用中的部分（不逐名校验即拒绝，不在清单里
// 的名字忽略），全部停用被拒——至少留一个启用中的模型。类型号段共用
// models.AllowedChannelTypes（模板校验与迁移同源，别处不要另抄一份）。
func (e *TypeModels) Save(ctx context.Context, req dto.TypeModelsSaveReq, by int, byName string) error {
	if !slices.Contains(models.AllowedChannelTypes, req.ChannelType) {
		return ValidationError{errors.New("不支持的供应商类型（仅 OpenAI/Azure/Anthropic/OpenRouter/Gemini/AWS/VertexAI）")}
	}
	names := channels.ModelList(req.Models)
	for _, n := range names {
		if err := validModelName(n); err != nil {
			return err
		}
	}
	if len(names) > maxTypeModels {
		return ValidationError{fmt.Errorf("模型数超过上限 %d", maxTypeModels)}
	}
	if len(names) == 0 {
		return ValidationError{errors.New("清单不能为空：该类型必须保留可选模型（如需还原名单请重置数据）")}
	}
	// 停用名单 ⊆ 清单：校验过的名字收敛进集合，其余忽略（停用是清单的
	// 子集状态，不是独立名单——保存永远以全量名单为准）
	off := map[string]bool{}
	for _, n := range channels.ModelList(req.Disabled) {
		if err := validModelName(n); err != nil {
			return err
		}
		if slices.Contains(names, n) {
			off[n] = true
		}
	}
	var offList []string
	for _, n := range names {
		if off[n] {
			offList = append(offList, n)
		}
	}
	if len(offList) >= len(names) {
		return ValidationError{errors.New("至少保留一个启用中的模型：清单不允许全部停用")}
	}
	joined := strings.Join(names, ",")
	joinedOff := strings.Join(offList, ",")
	var row models.TypeModels
	err := e.Orm.WithContext(ctx).Where("channel_type = ?", req.ChannelType).First(&row).Error
	switch {
	case err == nil:
		row.Models, row.Disabled = joined, joinedOff
		row.UpdateBy = by
		if err := e.Orm.WithContext(ctx).Save(&row).Error; err != nil {
			return err
		}
	case errors.Is(err, gorm.ErrRecordNotFound):
		row = models.TypeModels{ChannelType: req.ChannelType, Models: joined, Disabled: joinedOff}
		row.CreateBy = by
		if err := e.Orm.WithContext(ctx).Create(&row).Error; err != nil {
			return err
		}
	default:
		return err
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "type_models.save",
		Target: "type_models", TargetID: itoa(req.ChannelType), Success: true,
		Detail: audit.Detail{"channel_type": req.ChannelType, "models": joined, "count": len(names),
			"enabled": len(names) - len(offList), "disabled": len(offList)}})
	return nil
}

// validModelName 拒绝 new-api 路由不了的模型名（逗号是分隔符、空白会让
// 模板表单的多选框与远端列表对不上）。
func validModelName(name string) error {
	n := utf8.RuneCountInString(name)
	if n < 1 || n > 128 {
		return ValidationError{errors.New("模型名须为 1–128 个字符")}
	}
	if strings.ContainsFunc(name, unicode.IsSpace) || strings.ContainsFunc(name, unicode.IsControl) || strings.Contains(name, ",") {
		return ValidationError{fmt.Errorf("模型名 %s 含逗号、空白或控制字符", name)}
	}
	return nil
}

// rejectDisabledModels answers whether any of the names sits on the type's
// disabled list（「可选模型」页只停用不删除：停用即该类型下不可选）。分组
// 范围是口径数据，入库时刻就得与停用名单对齐——存量分组不回溯，下次保存
// 即拦；与 checkTypeModels 的模板声明校验同一停用语义。查无行 = 未配置，
// 放行。
func rejectDisabledModels(orm *gorm.DB, channelType int, names []string) error {
	var row models.TypeModels
	err := orm.Where("channel_type = ?", channelType).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	disabled := channels.ModelList(row.Disabled)
	for _, m := range names {
		if slices.Contains(disabled, m) {
			return ValidationError{fmt.Errorf("模型 %s 已在「可选模型」页停用（如需选用请先到该页启用）", m)}
		}
	}
	return nil
}

// checkTypeModels answers whether the models a template claims are within
// its bound groups' scope. 模板绑定渠道分组（可多个）：存在启用的绑定分组 →
// 声明须落在**每一个**启用分组的 Models 范围内（交集口径——模板在该分组
// 的提交里匹配，交集保证任一分组下命中模型都不出组范围）；全部停用/未绑
// 定 → 落回类型白名单（无行/空行 = 不限制，放行）。两条口径都先把类型级
// 停用模型摘出去——「可选模型」页只停用不删除，停用即该类型下不可选，与
// 是否入组无关。越界者点名报错。Insert 与 Update 共用（模板保存时刻约束，
// 存量行不回溯）。bound 由模板保存时 resolveGroups 解析——同类型非空，
// 一个类型可挂多个分组，口径跟着绑定集合走。
func checkTypeModels(orm *gorm.DB, bound []models.ChannelGroup, claimed string) error {
	var row models.TypeModels
	err := orm.Where("channel_type = ?", bound[0].ChannelType).First(&row).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	disabled := map[string]bool{}
	if err == nil {
		for _, m := range channels.ModelList(row.Disabled) {
			disabled[m] = true
		}
	}
	// 有非空范围的启用分组才接管校验；启用但范围为空的分组沿用旧规：视同
	// 该组不设限，全部如此时落回类型白名单。
	var scoped []models.ChannelGroup
	for _, g := range bound {
		if g.Enabled && len(channels.ModelList(g.Models)) > 0 {
			scoped = append(scoped, g)
		}
	}
	source := ""
	if len(scoped) > 0 {
		source = "group"
	}
	for _, m := range channels.ModelList(claimed) {
		if disabled[m] {
			if source == "group" {
				return ValidationError{fmt.Errorf("模型 %s 已在「可选模型」页停用（如需选用请先到该页启用）", m)}
			}
			return ValidationError{fmt.Errorf("模型 %s 已停用（可在「可选模型」页启用）", m)}
		}
		if source == "group" {
			for _, g := range scoped {
				allowed := channels.ModelList(g.Models)
				// 无行/空行 = 未配置不限制，放行（Save 保证停用 ⊆ 清单，此路停用集为空）
				if len(allowed) == 0 || slices.Contains(allowed, m) {
					continue
				}
				return ValidationError{fmt.Errorf("模型 %s 不在渠道分组 %s 的可用模型范围内（可在「渠道分组」页调整）", m, g.Name)}
			}
			continue
		}
		allowed := channels.ModelList(row.Models)
		// 无行/空行 = 未配置不限制，放行
		if len(allowed) == 0 || slices.Contains(allowed, m) {
			continue
		}
		return ValidationError{fmt.Errorf("模型 %s 不在该供应商类型的可选模型清单中（可在「可选模型」页调整）", m)}
	}
	return nil
}
