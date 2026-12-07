package service

import (
	"context"
	"errors"
	"strings"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// 播报的字段边界与前台取用上限。标题与正文都是单行短文案（导航栏下方的
// 播报条里一行放得下），超长直接拒绝而不是截断——截断会静默改口径
// （额度/限速数字少了位数比报错糟糕）。
const (
	broadcastTitleMax   = 64
	broadcastContentMax = 255
	// broadcastActiveLimit 是播报条一次最多取的条数：轮播是给人看的，
	// 不是归档查询；历史再多前台也只轮最新的几十条。
	broadcastActiveLimit = 50
)

// Broadcasts 播报 CRUD（「配置与运维 · 播报管理」页，后台专用）+ 前台
// 播报条的取用（登录即可）。倒序是本页的展示约定：id 倒序即最新在前，
// 播报条按返回顺序轮播，不设手工排序位——公告的生命周期短（发、看、停），
// 排序位是给长期存在的清单用的。
type Broadcasts struct {
	service.Service
}

// List 播报清单（服务端分页，id 倒序）。keyword 对标题/正文模糊匹配；
// status 过滤启用状态（enabled/disabled）。
func (e *Broadcasts) List(ctx context.Context, c dto.BroadcastGetPageReq, list *[]dto.BroadcastView, count *int64) error {
	q := e.Orm.WithContext(ctx).Model(&models.Broadcast{})
	if kw := strings.TrimSpace(c.Keyword); kw != "" {
		like := "%" + channels.EscapeLike(kw) + "%"
		q = q.Where("title LIKE ? ESCAPE '\\' OR content LIKE ? ESCAPE '\\'", like, like)
	}
	switch c.Status {
	case "enabled":
		q = q.Where("enabled = ?", true)
	case "disabled":
		q = q.Where("enabled = ?", false)
	}
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub broadcast count: %s", err)
		return err
	}
	var rows []models.Broadcast
	if err := q.Order("id DESC").
		Limit(c.GetPageSize()).Offset((c.GetPageIndex() - 1) * c.GetPageSize()).
		Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub broadcast page: %s", err)
		return err
	}
	*list = broadcastViews(rows)
	return nil
}

// ListActive 生效播报（导航栏播报条）：启用的全部，id 倒序（最新在前），
// 截在前 broadcastActiveLimit 条。登录即可调（管理员与工作台三角色都看），
// 形态故意与 List 分开——前者带管理状态，前台只需要文案。
func (e *Broadcasts) ListActive(ctx context.Context) []dto.BroadcastView {
	var rows []models.Broadcast
	if err := e.Orm.WithContext(ctx).Model(&models.Broadcast{}).
		Where("enabled = ?", true).
		Order("id DESC").Limit(broadcastActiveLimit).
		Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub broadcast active: %s", err)
		return []dto.BroadcastView{}
	}
	return broadcastViews(rows)
}

// Create 发布一条播报。
func (e *Broadcasts) Create(ctx context.Context, req dto.BroadcastControl, by int) (*dto.BroadcastView, error) {
	row, err := broadcastRow(req)
	if err != nil {
		return nil, err
	}
	row.CreateBy = by
	if err := e.Orm.WithContext(ctx).Create(row).Error; err != nil {
		e.Log.Errorf("nasub broadcast create: %s", err)
		return nil, err
	}
	view := broadcastView(*row)
	return &view, nil
}

// Update 修改一条播报的标题与正文（启停走 SetStatus）。
func (e *Broadcasts) Update(ctx context.Context, id int, req dto.BroadcastControl, by int) error {
	row, err := broadcastRow(req)
	if err != nil {
		return err
	}
	res := e.Orm.WithContext(ctx).Model(&models.Broadcast{}).Where("id = ?", id).
		Updates(map[string]interface{}{"title": row.Title, "content": row.Content, "update_by": by})
	if res.Error != nil {
		e.Log.Errorf("nasub broadcast update: %s", res.Error)
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ValidationError{errors.New("播报不存在或已删除")}
	}
	return nil
}

// SetStatus 启停：停用立即从播报条撤下（ListActive 只取启用的），启用即
// 回到轮播队列的头部（id 倒序的位置不变）。
func (e *Broadcasts) SetStatus(ctx context.Context, id int, enabled bool, by int) error {
	res := e.Orm.WithContext(ctx).Model(&models.Broadcast{}).Where("id = ?", id).
		Updates(map[string]interface{}{"enabled": enabled, "update_by": by})
	if res.Error != nil {
		e.Log.Errorf("nasub broadcast status: %s", res.Error)
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ValidationError{errors.New("播报不存在或已删除")}
	}
	return nil
}

// Remove 删除一条播报（软删，审计留档走路由上的 middleware.Audit）。
func (e *Broadcasts) Remove(ctx context.Context, id int) error {
	res := e.Orm.WithContext(ctx).Where("id = ?", id).Delete(&models.Broadcast{})
	if res.Error != nil {
		e.Log.Errorf("nasub broadcast remove: %s", res.Error)
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ValidationError{errors.New("播报不存在或已删除")}
	}
	return nil
}

// broadcastRow 校验并组装表单：标题必填、字段按上限收口。
func broadcastRow(req dto.BroadcastControl) (*models.Broadcast, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return nil, ValidationError{errors.New("请填写播报标题")}
	}
	if len([]rune(title)) > broadcastTitleMax {
		return nil, ValidationError{errors.New("标题最多 64 个字符")}
	}
	content := strings.TrimSpace(req.Content)
	if len([]rune(content)) > broadcastContentMax {
		return nil, ValidationError{errors.New("内容最多 255 个字符")}
	}
	return &models.Broadcast{Title: title, Content: content, Enabled: true}, nil
}

func broadcastViews(rows []models.Broadcast) []dto.BroadcastView {
	out := make([]dto.BroadcastView, 0, len(rows))
	for _, r := range rows {
		out = append(out, broadcastView(r))
	}
	return out
}

func broadcastView(r models.Broadcast) dto.BroadcastView {
	return dto.BroadcastView{
		Id: r.Id, Title: r.Title, Content: r.Content, Enabled: r.Enabled,
		CreatedAt: r.CreatedAt.Unix(),
	}
}
