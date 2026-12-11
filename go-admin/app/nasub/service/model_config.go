package service

import (
	"context"
	"slices"
	"strings"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/dbx"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// 模型配置的字段边界。模型名是站侧渠道的 model 名（如 claude-opus-4-5、
// openai/gpt-5.2），超长直接拒绝而不是截断；一批的上限是「一次粘贴」的
// 量级——目录是给人挑的清单，不是语料导入。
const (
	modelNameMax  = 128
	modelBatchMax = 100
)

// ModelConfig 「渠道类型 → 可选模型」目录的维护（「配置与运维 · 模型配置」
// 页，后台专用）。目录只有三种写操作：批量添加（已存在跳过）、批量启停、
// 行内启停（= 单条的批量启停）——不做删除，误加的模型停用即可；列表按
// 模型名升序，目录是给人按名扫的清单，不是按时间看新旧的流。
type ModelConfigs struct {
	service.Service
}

// List 模型清单（服务端分页，模型名升序）。channel_type 精确过滤（空 =
// 不过滤）；keyword 对模型名模糊匹配；status 过滤启用状态
// （enabled/disabled，空 = 全部）。
func (e *ModelConfigs) List(ctx context.Context, c dto.ModelConfigGetPageReq, list *[]dto.ModelConfigView, count *int64) error {
	q := e.Orm.WithContext(ctx).Model(&models.ModelConfig{})
	if ct := strings.TrimSpace(c.ChannelType); ct != "" {
		q = q.Where("channel_type = ?", ct)
	}
	if kw := strings.TrimSpace(c.Keyword); kw != "" {
		like := "%" + dbx.EscapeLike(kw) + "%"
		q = q.Where("model LIKE ?"+dbx.LikeEscape(e.Orm), like)
	}
	q = dbx.ToggleScope(q, "enabled", c.Status)
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub model config count: %s", err)
		return err
	}
	var rows []models.ModelConfig
	if err := dbx.PageScope(q.Order("model ASC"), c.GetPageIndex(), c.GetPageSize()).
		Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub model config page: %s", err)
		return err
	}
	*list = modelConfigViews(rows)
	return nil
}

// BatchAdd 一个渠道类型下批量添加模型：名字去空白、去空行、请求内去重，
// 已存在的跳过，只插缺失的。回执带 added/skipped 计数——「跳过多少」和
// 「新增多少」一样值得知道，静默去重会让粘贴者以为全部都进来了。
func (e *ModelConfigs) BatchAdd(ctx context.Context, req dto.ModelConfigBatchAddReq, by int) (*dto.ModelConfigBatchAddView, error) {
	ct := strings.TrimSpace(req.ChannelType)
	if ct == "" {
		return nil, verrf("请先选择渠道类型")
	}
	// 校验对启用目录：停用的分类从菜单里撤下了，也不该能再往里加模型。
	types, err := EnabledValues(ctx, e.Orm)
	if err != nil {
		e.Log.Errorf("nasub model config catalog: %s", err)
		return nil, err
	}
	if !slices.Contains(types, ct) {
		return nil, verrf("渠道类型不受支持")
	}
	names := dedupeModelNames(req.Names)
	if len(names) == 0 {
		return nil, verrf("请填写模型名")
	}
	for _, n := range names {
		if len([]rune(n)) > modelNameMax {
			return nil, verrf("模型名最多 128 个字符")
		}
	}
	if len(names) > modelBatchMax {
		return nil, verrf("一次最多添加 %d 个模型", modelBatchMax)
	}

	// 本类型下已存在的名字先查出来：插入只补缺失，回执里报跳过数。
	var existing []string
	if err := e.Orm.WithContext(ctx).Model(&models.ModelConfig{}).
		Where("channel_type = ? AND model IN ?", ct, names).
		Pluck("model", &existing).Error; err != nil {
		e.Log.Errorf("nasub model config existing: %s", err)
		return nil, err
	}
	fresh := make([]string, 0, len(names))
	for _, n := range names {
		if !slices.Contains(existing, n) {
			fresh = append(fresh, n)
		}
	}
	// 插入包一个事务（全量审计 2026-12-11 P2）：与并发添加撞
	// idx_type_model 唯一键时整批回滚，不留「插了一半、回执丢失」的
	// 部分成功
	if err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, n := range fresh {
			row := &models.ModelConfig{ChannelType: ct, Name: n, Enabled: true}
			row.CreateBy = by
			if err := tx.Create(row).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		e.Log.Errorf("nasub model config create: %s", err)
		return nil, err
	}
	return &dto.ModelConfigBatchAddView{Added: len(fresh), Skipped: len(names) - len(fresh)}, nil
}

// SetStatus 批量启停（ids 只有一个即行内启停）：停用即从可选名单撤下，
// 启用恢复；一行都不命中说明 ids 里没有活着的目录行。
func (e *ModelConfigs) SetStatus(ctx context.Context, ids []int, enabled bool, by int) error {
	if len(ids) == 0 {
		return verrf("请选择要操作的模型")
	}
	res := e.Orm.WithContext(ctx).Model(&models.ModelConfig{}).
		Where("id IN ?", ids).
		Updates(map[string]interface{}{"enabled": enabled, "update_by": by})
	if res.Error != nil {
		e.Log.Errorf("nasub model config status: %s", res.Error)
		return res.Error
	}
	if res.RowsAffected == 0 {
		if rowsExist(ctx, e.Orm, &models.ModelConfig{}, "id IN ?", ids) {
			return nil // 同值启停：MySQL 按变更行数计 0，行其实在
		}
		return verrf("模型不存在或已删除")
	}
	return nil
}

// dedupeModelNames 收口一批模型名：每名去首尾空白、丢空行、请求内去重
// （保序）。数量上限不在这里拦——那是一条带计数的业务拒绝，归 BatchAdd。
func dedupeModelNames(raw []string) []string {
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, n := range raw {
		n = strings.TrimSpace(n)
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}

func modelConfigViews(rows []models.ModelConfig) []dto.ModelConfigView {
	out := make([]dto.ModelConfigView, 0, len(rows))
	for _, r := range rows {
		out = append(out, dto.ModelConfigView{
			Id: r.Id, ChannelType: r.ChannelType, Model: r.Name, Enabled: r.Enabled,
		})
	}
	return out
}
