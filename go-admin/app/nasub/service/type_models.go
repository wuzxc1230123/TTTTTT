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
// 配置（模板表单该类型可自由填写模型）。清单一旦配置不允许清空——
// 「解除限制」已下线，可选范围只可调整、不可撤销。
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
		out[i] = dto.TypeModelsView{ChannelType: r.ChannelType, Models: r.Models}
	}
	return out, nil
}

// maxTypeModels 每类型模型数上限：模板的可选项，超出这个量级的清单
// 本身就该先治理（模板表单的多选框也不堪滚动）。
const maxTypeModels = 200

// Save 保存一个类型的清单：upsert（trim/去重后落库）。空清单被拒——
// 「解除限制」已下线（可选范围只可调整、不可撤销），无行 = 未配置仍由
// 迁移种子兜底。类型号段共用 models.AllowedChannelTypes（模板校验与迁
// 移同源，别处不要另抄一份）。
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
	joined := strings.Join(names, ",")
	var row models.TypeModels
	err := e.Orm.WithContext(ctx).Where("channel_type = ?", req.ChannelType).First(&row).Error
	switch {
	case err == nil:
		row.Models = joined
		row.UpdateBy = by
		if err := e.Orm.WithContext(ctx).Save(&row).Error; err != nil {
			return err
		}
	case errors.Is(err, gorm.ErrRecordNotFound):
		row = models.TypeModels{ChannelType: req.ChannelType, Models: joined}
		row.CreateBy = by
		if err := e.Orm.WithContext(ctx).Create(&row).Error; err != nil {
			return err
		}
	default:
		return err
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "type_models.save",
		Target: "type_models", TargetID: itoa(req.ChannelType), Success: true,
		Detail: audit.Detail{"channel_type": req.ChannelType, "models": joined, "count": len(names)}})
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

// checkTypeModels answers whether the models a template claims are within
// its bound group's scope. 模板绑定渠道分组：启用的绑定分组 → 按分组的
// Models 校验（分组范围替代类型白名单，范围必选非空）；停用分组视同未
// 分组 → 落回类型白名单（无行/空行 = 不限制，放行）。越界者点名报错。
// Insert 与 Update 共用（模板保存时刻约束，存量行不回溯）。bound 由模板
// 保存时 resolveGroup 解析——一个类型可挂多个分组，口径跟着绑定走。
func checkTypeModels(orm *gorm.DB, bound models.ChannelGroup, claimed string) error {
	var allowed []string
	source := ""
	if bound.Enabled {
		allowed, source = channels.ModelList(bound.Models), "group"
	}
	if len(allowed) == 0 {
		var row models.TypeModels
		err := orm.Where("channel_type = ?", bound.ChannelType).First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		allowed = channels.ModelList(row.Models)
	}
	if len(allowed) == 0 {
		return nil
	}
	for _, m := range channels.ModelList(claimed) {
		if !slices.Contains(allowed, m) {
			if source == "group" {
				return ValidationError{fmt.Errorf("模型 %s 不在渠道分组的可用模型范围内（可在「渠道分组」页调整）", m)}
			}
			return ValidationError{fmt.Errorf("模型 %s 不在该供应商类型的可选模型清单中（可在「可选模型」页调整）", m)}
		}
	}
	return nil
}
