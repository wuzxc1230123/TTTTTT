package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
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
		oldType, oldRate := g.ChannelType, g.SettleRate
		g.Name, g.ChannelType, g.SettleRate, g.Models = name, body.ChannelType, body.SettleRate, strings.Join(scoped, ",")
		g.UpdateBy = by
		if err := tx.Save(&g).Error; err != nil {
			return err
		}
		// 绑定语义：模板的类型随分组走。类型换了就把绑定模板的派生快照
		// （nasub_template.channel_type）一并刷新——推送、结算与供应商类型
		// 面都读这列；折扣与模型范围本就按类型实时解析，无需回填。
		if oldType != g.ChannelType {
			bound, err := templatesWithGroup(tx, g.Id)
			if err != nil {
				return err
			}
			if len(bound) > 0 {
				if err := tx.Model(&models.Template{}).Where("id IN ?", bound).
					Update("channel_type", g.ChannelType).Error; err != nil {
					return err
				}
			}
		}
		// 改价即重置：分组折扣是默认价，调价后该分组全部已通过的特殊折扣
		// 申请自动作废——解析链读「最新通过的行」，整组清除后自然回落新分
		// 组价（含总代家族链），四个读取方零改动。待审批申请保留（还不是
		// 折扣，审批人界面能以新分组价作参考再定）。只动下一张账。
		voided := int64(0)
		if oldRate != g.SettleRate {
			res := tx.Model(&models.RateApply{}).
				Where("channel_group_id = ? AND status = ?", g.Id, models.RateApplyApproved).
				Updates(map[string]any{"status": models.RateApplyVoided,
					"review_note": "分组调价作废", "reviewed_by": by, "reviewed_at": time.Now().Unix()})
			if res.Error != nil {
				return res.Error
			}
			voided = res.RowsAffected
		}
		detail := audit.Detail{"name": name, "channel_type": body.ChannelType,
			"settle_rate": body.SettleRate, "models": len(scoped)}
		if oldRate != g.SettleRate {
			detail["rate_from"], detail["voided_approved"] = oldRate, voided
		}
		_ = audit.Write(ctx, tx, audit.Record{ActorID: by, ActorName: byName, Action: "channel_groups.save",
			Target: "channel_group", TargetID: itoa(g.Id), Success: true, Detail: detail})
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
		// 解绑：把该分组从各模板的绑定集合里摘除（集合为逗号分隔 id，SQL
		// 层做不了精确包含——id 7 会 LIKE 中 17/70——模板行数小，全量读回
		// Go 侧过滤）。集合被摘空的模板回到未绑定态（""），派生快照类型保
		// 留——折扣面价 1、模型可选按类型白名单，与该类型「未分组」语义一
		// 致；模板下次编辑时重新绑定分组。
		var tpls []models.Template
		if err := tx.Select("id", "group_ids").Find(&tpls).Error; err != nil {
			return err
		}
		for _, t := range tpls {
			ids := channels.GroupIdList(t.GroupIds)
			if !slices.Contains(ids, g.Id) {
				continue
			}
			if err := tx.Model(&models.Template{}).Where("id = ?", t.Id).
				Update("group_ids", withoutGroup(ids, g.Id)).Error; err != nil {
				return err
			}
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
	// 范围与类型级停用名单对齐：「可选模型」页停用即不可选，范围是口径数据
	// （模板声明经此校验），入库不得把停用名带进来——存量分组不回溯，下次
	// 保存即拦。
	if err := rejectDisabledModels(e.Orm, req.ChannelType, scoped); err != nil {
		return "", nil, err
	}
	if len(scoped) > maxTypeModels {
		return "", nil, ValidationError{fmt.Errorf("模型数超过上限 %d", maxTypeModels)}
	}
	return name, scoped, nil
}

// templatesWithGroup answers the ids of templates whose binding set contains
// the group（集合列是逗号分隔 id，SQL 层做不了精确包含；模板行数小，全量
// 读回 Go 侧过滤）。
func templatesWithGroup(tx *gorm.DB, groupID int) ([]int, error) {
	var rows []models.Template
	if err := tx.Select("id", "group_ids").Find(&rows).Error; err != nil {
		return nil, err
	}
	var out []int
	for _, r := range rows {
		if slices.Contains(channels.GroupIdList(r.GroupIds), groupID) {
			out = append(out, r.Id)
		}
	}
	return out, nil
}

// withoutGroup drops one id from a binding set, keeping stored order; the
// emptied set serializes as ""（未绑定态）.
func withoutGroup(ids []int, drop int) string {
	rest := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != drop {
			rest = append(rest, strconv.Itoa(id))
		}
	}
	return strings.Join(rest, ",")
}
