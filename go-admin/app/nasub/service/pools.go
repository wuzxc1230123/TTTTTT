package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/logstore"
)

type Pools struct {
	service.Service
}

// views turns the stored rows into what a page may see, with the live status
// of each pool from the runtime set.
func (e *Pools) views(rows []models.Pool, live *connection.Pools) []dto.PoolView {
	out := make([]dto.PoolView, len(rows))
	liveByID := map[int64]*connection.Pool{}
	if live != nil {
		for _, p := range live.List() {
			liveByID[p.ID] = p
		}
	}
	// 登录模式号池标记（凭据为 用户名:密码）：渠道禁用/删除受远端平台管控，
	// 号池管理页据此提示（登录凭据形态判定统一在 connection 层）
	loginMode := connection.LoginModePoolIDs(context.Background(), e.Orm, runtime.Box())
	for i, r := range rows {
		dialect := r.Dialect
		if dialect == "" {
			dialect = "newapi"
		}
		v := dto.PoolView{Id: r.Id, Name: r.Name, BaseUrl: r.BaseUrl, AcceptNew: r.AcceptNew,
			QuotaPerUnit: r.QuotaPerUnit, Version: r.Version, PatSet: len(r.Pat) > 0,
			LoginMode: loginMode[int64(r.Id)],
			Dialect: dialect}
		if p := liveByID[int64(r.Id)]; p != nil {
			v.QuotaPerUnit = p.QuotaPerUnit
			v.Reason = p.Reason
		}
		out[i] = v
	}
	return out
}

// GetPage 号池列表（服务端分页 + 名称/状态过滤）。
func (e *Pools) GetPage(c *dto.PoolsGetPageReq, list *[]dto.PoolView, count *int64) error {
	var rows []models.Pool
	q := e.Orm.Model(&models.Pool{}).Order("id")
	if c.Name != "" {
		q = q.Where("name LIKE ?", "%"+c.Name+"%")
	}
	switch c.All {
	case "", "enabled":
		q = q.Where("accept_new = ?", true)
	case "disabled":
		q = q.Where("accept_new = ?", false)
	case "all":
	}
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub pools count: %s", err)
		return err
	}
	if err := q.Limit(c.GetPageSize()).Offset((c.GetPageIndex() - 1) * c.GetPageSize()).Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub pools page: %s", err)
		return err
	}
	*list = e.views(rows, runtime.Pools())
	return nil
}

// Get 号池详情。
func (e *Pools) Get(id int, out *dto.PoolView) error {
	var row models.Pool
	if err := e.Orm.First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ValidationError{errors.New("号池不存在")}
		}
		return err
	}
	*out = e.views([]models.Pool{row}, runtime.Pools())[0]
	return nil
}

func inOf(c dto.PoolsControl) connection.Input {
	return connection.Input{Name: c.Name, AcceptNew: c.AcceptNew, BaseURL: c.BaseURL, PAT: c.PAT,
		Dialect: c.Dialect, ConfirmAddressChange: c.ConfirmAddressChange}
}

// Insert 建号池：Merge → Save → 热重载。
func (e *Pools) Insert(ctx context.Context, c *dto.PoolsInsertReq, by int, byName string) (int64, []string, error) {
	m, err := connection.Merge(e.Orm, runtime.Box(), 0, inOf(c.PoolsControl))
	if err != nil {
		return 0, nil, err
	}
	id, err := connection.Save(ctx, e.Orm, runtime.Box(), m, by)
	if err != nil {
		return 0, nil, err
	}
	runtime.Reload(context.WithoutCancel(ctx))
	e.audit(ctx, by, byName, "pool.create", fmt.Sprint(id), audit.Detail{"fields": m.Fields})
	return id, m.Fields, nil
}

// Update 改号池：地址变更必须带新 PAT 并确认，乐观锁防并发。
func (e *Pools) Update(ctx context.Context, c *dto.PoolsUpdateReq, by int, byName string) ([]string, error) {
	m, err := connection.Merge(e.Orm, runtime.Box(), int64(c.Id), inOf(c.PoolsControl))
	if err != nil {
		return nil, err
	}
	if _, err := connection.Save(ctx, e.Orm, runtime.Box(), m, by); err != nil {
		return nil, err
	}
	runtime.Reload(context.WithoutCancel(ctx))
	e.audit(ctx, by, byName, "pool.update", fmt.Sprint(c.Id), audit.Detail{"fields": m.Fields})
	return m.Fields, nil
}

// Groups 列出一个号池远端 new-api 的分组（其渠道表单的分组选择器同源），
// 模板表单的分组下拉从这里取值——渠道的 group 只有命中其中之一才会被路由。
func (e *Pools) Groups(ctx context.Context, id int) ([]string, error) {
	p := runtime.Pools().Get(int64(id))
	if p == nil || p.API == nil {
		// 占位 Pool（连接失败）的 API 为 nil，直接调会 panic
		return nil, ValidationError{errors.New("号池不存在或连接不可用")}
	}
	return p.API.Groups(ctx)
}

// Test 测试连接：只试不存。
func (e *Pools) Test(ctx context.Context, c *dto.PoolsTestReq) ([]connection.Step, bool, error) {
	m, err := connection.Merge(e.Orm, runtime.Box(), int64(c.Id), inOf(c.PoolsControl))
	if err != nil {
		return nil, false, err
	}
	var store *logstore.Store
	if mongo := runtime.Mongo(); mongo != nil {
		store = mongo.Get()
	}
	steps, ok := connection.Check(ctx, m, store)
	return steps, ok, nil
}

func (e *Pools) audit(ctx context.Context, by int, byName, action, target string, d audit.Detail) {
	if err := audit.Write(ctx, e.Orm, audit.Record{ActorID: by, ActorName: byName, Action: action,
		Target: "pool", TargetID: target, Success: true, Detail: d}); err != nil {
		e.Log.Errorf("audit %s: %v", action, err)
	}
}
