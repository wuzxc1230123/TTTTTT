package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// ChannelGroups 渠道分组 CRUD（「渠道分组」页）：一个渠道类型可挂多个
// 具名分组（多套口径并存），折扣、可用模型范围与启停按分组配：
//   - 折扣：跟随**模板绑定的分组**计（未绑定/停用组 = 面额 1）；生效价 =
//     本人最新通过的折扣申请 > 总代家族申请 > 分组折扣 > 1（EffectiveRates），
//     改折扣只影响下一张账——账单在记账时点冻结生效价；
//   - 模型范围：绑定分组后，模板的可用模型按分组的 Models 校验（替代类型
//     白名单，见 checkTypeModels）；未绑定/停用组按类型白名单
//     （nasub_type_models）。
//
// 类型号段共用 models.AllowedChannelTypes（模板校验与迁移同源，别处不要
// 另抄一份）。
type ChannelGroups struct {
	service.Service
}

// List 全部分组（无分页），按 id 序返回。
func (e *ChannelGroups) List(ctx context.Context) ([]dto.ChannelGroupView, error) {
	var groups []models.ChannelGroup
	if err := e.Orm.WithContext(ctx).Order("id").Find(&groups).Error; err != nil {
		e.Log.Errorf("nasub channel groups list: %s", err)
		return nil, err
	}
	out := make([]dto.ChannelGroupView, 0, len(groups))
	for _, g := range groups {
		out = append(out, dto.ChannelGroupView{Id: g.Id, Name: g.Name, ChannelType: g.ChannelType,
			SettleRate: g.SettleRate, Models: g.Models, Enabled: g.Enabled})
	}
	return out, nil
}

// Create 新建分组：名唯一（≤40 字符）、0 < settleRate <= 1000、类型在白
// 名单内（同类型可建多个分组）；模型范围必选（逐名校验后落库）。
func (e *ChannelGroups) Create(ctx context.Context, req dto.ChannelGroupSaveReq, by int, byName string) error {
	name, scoped, err := e.validate(req, 0)
	if err != nil {
		return err
	}
	g := models.ChannelGroup{Name: name, ChannelType: req.ChannelType,
		SettleRate: req.SettleRate, Models: strings.Join(scoped, ","), Enabled: true}
	g.CreateBy = by
	if err := e.Orm.WithContext(ctx).Create(&g).Error; err != nil {
		return err
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "channel_groups.save",
		Target: "channel_group", TargetID: itoa(g.Id), Success: true,
		Detail: audit.Detail{"name": name, "channel_type": req.ChannelType, "settle_rate": req.SettleRate, "models": len(scoped)}})
	return nil
}

// Update 保存分组：同 Create 的校验（重名/占用排除自身）；改折扣/范围
// 只影响下一张账。
func (e *ChannelGroups) Update(ctx context.Context, req dto.ChannelGroupIdReq, body dto.ChannelGroupSaveReq, by int, byName string) error {
	name, scoped, err := e.validate(body, req.Id)
	if err != nil {
		return err
	}
	return e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var g models.ChannelGroup
		if err := tx.First(&g, req.Id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ValidationError{errors.New("分组不存在或已删除")}
			}
			return err
		}
		oldType := g.ChannelType
		g.Name, g.ChannelType, g.SettleRate, g.Models = name, body.ChannelType, body.SettleRate, strings.Join(scoped, ",")
		g.UpdateBy = by
		if err := tx.Save(&g).Error; err != nil {
			return err
		}
		// 绑定语义：模板的类型随分组走。类型换了就把绑定模板的派生快照
		// （nasub_template.channel_type）一并刷新——推送、结算与供应商类型
		// 面都读这列；折扣与模型范围本就按类型实时解析，无需回填。
		if oldType != g.ChannelType {
			if err := tx.Model(&models.Template{}).Where("group_id = ?", g.Id).
				Update("channel_type", g.ChannelType).Error; err != nil {
				return err
			}
		}
		_ = audit.Write(ctx, tx, audit.Record{ActorID: by, ActorName: byName, Action: "channel_groups.save",
			Target: "channel_group", TargetID: itoa(g.Id), Success: true,
			Detail: audit.Detail{"name": name, "channel_type": body.ChannelType, "settle_rate": body.SettleRate, "models": len(scoped)}})
		return nil
	})
}

// SetEnabled 快捷启停（参考模板管理）：停用视同未分组——折扣回面价 1、
// 模板可选模型按类型白名单，配置保留，重新启用即恢复；改动只影响下一张账。
func (e *ChannelGroups) SetEnabled(ctx context.Context, req dto.ChannelGroupStatusReq, by int, byName string) error {
	db := e.Orm.WithContext(ctx).Model(&models.ChannelGroup{}).Where("id = ?", req.Id).
		Updates(map[string]any{"enabled": req.Enabled, "update_by": by})
	if db.Error != nil {
		return db.Error
	}
	if db.RowsAffected == 0 {
		return ValidationError{errors.New("分组不存在或已删除")}
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: "channel_groups.status",
		Target: "channel_group", TargetID: itoa(req.Id), Success: true, Detail: audit.Detail{"to": req.Enabled}})
	return nil
}

// Remove 删除分组：该类型回到未分组态（折扣面价 1、模板可选模型按类型
// 白名单）。硬删——soft delete 会占死 Name/ChannelType 的唯一索引（类型
// 永远回不了别的分组）；操作轨迹由审计日志留档，账单冻结值不受影响。
func (e *ChannelGroups) Remove(ctx context.Context, req dto.ChannelGroupIdReq, by int, byName string) error {
	return e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var g models.ChannelGroup
		if err := tx.First(&g, req.Id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ValidationError{errors.New("分组不存在或已删除")}
			}
			return err
		}
		// 解绑：绑定模板回到未绑定态（group_id = 0），派生快照类型保留——
		// 折扣面价 1、模型可选按类型白名单，与该类型「未分组」语义一致；
		// 模板下次编辑时补选一次分组（保存即重新锁定）。
		if err := tx.Model(&models.Template{}).Where("group_id = ?", g.Id).
			Update("group_id", 0).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().Delete(&models.ChannelGroup{}, req.Id).Error; err != nil {
			return err
		}
		_ = audit.Write(ctx, tx, audit.Record{ActorID: by, ActorName: byName, Action: "channel_groups.delete",
			Target: "channel_group", TargetID: itoa(g.Id), Success: true,
			Detail: audit.Detail{"name": g.Name, "channel_type": g.ChannelType}})
		return nil
	})
}

// validate 共用校验，返回（清洗后的分组名, 逐名校验后的模型范围）。exclude
// 为重名校验排除的分组 id（新建传 0）。
func (e *ChannelGroups) validate(req dto.ChannelGroupSaveReq, exclude int) (string, []string, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return "", nil, ValidationError{errors.New("分组名不能为空")}
	}
	if utf8.RuneCountInString(name) > 40 {
		return "", nil, ValidationError{errors.New("分组名不能超过 40 个字符")}
	}
	var dup int64
	q := e.Orm.Model(&models.ChannelGroup{}).Where("name = ?", name)
	if exclude > 0 {
		q = q.Where("id <> ?", exclude)
	}
	if err := q.Count(&dup).Error; err != nil {
		return "", nil, err
	}
	if dup > 0 {
		return "", nil, ValidationError{fmt.Errorf("分组名 %s 已被使用", name)}
	}
	if !slices.Contains(models.AllowedChannelTypes, req.ChannelType) {
		return "", nil, ValidationError{errors.New("不支持的渠道类型（仅 OpenAI/Azure/Anthropic/OpenRouter/Gemini/AWS/VertexAI）")}
	}
	if req.SettleRate <= 0 || req.SettleRate > 1000 {
		return "", nil, ValidationError{errors.New("折扣须在 0 至 1000 之间（1 = 按面额结算）")}
	}
	// 一个类型可挂多个分组（多套口径并存）：不再做占用互斥校验。
	scoped := channels.ModelList(req.Models)
	for _, n := range scoped {
		if err := validModelName(n); err != nil {
			return "", nil, err
		}
	}
	if len(scoped) == 0 {
		// 模型范围必选（「不限制」已下线）：组内类型下模板可选模型完全由
		// 分组的范围决定，空范围等于没配置口径
		return "", nil, ValidationError{errors.New("可用模型范围不能为空：至少选择一个模型")}
	}
	if len(scoped) > maxTypeModels {
		return "", nil, ValidationError{fmt.Errorf("模型数超过上限 %d", maxTypeModels)}
	}
	return name, scoped, nil
}
