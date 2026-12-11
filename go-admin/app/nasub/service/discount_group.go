package service

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/dbx"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// DiscountGroup 折扣分组（「配置与运维 · 折扣分组」页，后台专用）：命名的
// 逐模型折扣目录。组本身的增改启停之外，明细走整批替换式保存——「保存」
// 提交的集合就是组内全部折扣项，后保存者为准；没设折扣的模型不在组内，
// 明细视图里由模型目录补齐展示。
type DiscountGroup struct {
	service.Service
}

// List 分组清单（服务端分页，id 正序——分组是长期存在的登记簿，不是生命
// 周期短的公告流）。name 对分组名称模糊匹配；status 过滤启用状态
// （enabled/disabled），空 = 全部。
func (e *DiscountGroup) List(ctx context.Context, c dto.DiscountGroupGetPageReq, list *[]dto.DiscountGroupView, count *int64) error {
	q := e.Orm.WithContext(ctx).Model(&models.DiscountGroup{})
	if kw := strings.TrimSpace(c.Name); kw != "" {
		like := "%" + dbx.EscapeLike(kw) + "%"
		q = q.Where("name LIKE ?"+dbx.LikeEscape(e.Orm), like)
	}
	q = dbx.ToggleScope(q, "enabled", c.Status)
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub discount group count: %s", err)
		return err
	}
	var rows []models.DiscountGroup
	if err := dbx.PageScope(q.Order("id ASC"), c.GetPageIndex(), c.GetPageSize()).
		Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub discount group page: %s", err)
		return err
	}
	*list = discountGroupViews(rows)
	return nil
}

// Create 建分组：收名字与备注性数值（优先级/权重），启用出厂。重名拒绝——
// 分组是被引用的名字，撞名会让「按名字找分组」失去意义。
func (e *DiscountGroup) Create(ctx context.Context, c dto.DiscountGroupControl, by int, byName string) (*dto.DiscountGroupView, error) {
	name, err := discountGroupName(c.Name)
	if err != nil {
		return nil, err
	}
	if err := discountGroupNumbers(c.Priority, c.Weight); err != nil {
		return nil, err
	}
	if err := e.nameTaken(ctx, name, 0); err != nil {
		return nil, err
	}
	row := &models.DiscountGroup{Name: name, Enabled: true, Priority: c.Priority, Weight: c.Weight}
	row.CreateBy = by
	row.UpdateBy = by
	row.UpdatedName = byName
	if err := e.Orm.WithContext(ctx).Create(row).Error; err != nil {
		e.Log.Errorf("nasub discount group create: %s", err)
		return nil, err
	}
	view := discountGroupView(*row)
	return &view, nil
}

// Update 改分组名与备注性数值（优先级/权重）。启停不在表单里：走 status
// 端点，折扣项走 details 端点。
func (e *DiscountGroup) Update(ctx context.Context, id int, c dto.DiscountGroupControl, by int, byName string) error {
	var row models.DiscountGroup
	if err := e.Orm.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return verrf("折扣分组不存在或已删除")
		}
		e.Log.Errorf("nasub discount group get: %s", err)
		return err
	}
	name, err := discountGroupName(c.Name)
	if err != nil {
		return err
	}
	if err := discountGroupNumbers(c.Priority, c.Weight); err != nil {
		return err
	}
	if name != row.Name {
		if err := e.nameTaken(ctx, name, id); err != nil {
			return err
		}
	}
	res := e.Orm.WithContext(ctx).Model(&models.DiscountGroup{}).Where("id = ?", id).
		Updates(map[string]interface{}{"name": name, "priority": c.Priority, "weight": c.Weight,
			"update_by": by, "updated_name": byName})
	if res.Error != nil {
		e.Log.Errorf("nasub discount group update: %s", res.Error)
		return res.Error
	}
	if res.RowsAffected == 0 {
		if rowsExist(ctx, e.Orm, &models.DiscountGroup{}, "id = ?", id) {
			return nil // 同值更新：MySQL 按变更行数计 0，行其实在
		}
		return verrf("折扣分组不存在或已删除")
	}
	return nil
}

// SetStatus 启停：停用即整组退出选用范围，折扣项原样保留——恢复启用时
// 组内容不打折。
func (e *DiscountGroup) SetStatus(ctx context.Context, id int, enabled bool, by int, byName string) error {
	res := e.Orm.WithContext(ctx).Model(&models.DiscountGroup{}).Where("id = ?", id).
		Updates(map[string]interface{}{"enabled": enabled, "update_by": by, "updated_name": byName})
	if res.Error != nil {
		e.Log.Errorf("nasub discount group status: %s", res.Error)
		return res.Error
	}
	if res.RowsAffected == 0 {
		if rowsExist(ctx, e.Orm, &models.DiscountGroup{}, "id = ?", id) {
			return nil // 同值启停：幂等重放按成功回
		}
		return verrf("折扣分组不存在或已删除")
	}
	return nil
}

// Details 分组明细：按渠道类型白名单序输出「渠道类型 → 模型 → 折扣」的
// 并集清单——组内已设折扣的项在前，模型目录（启用项）里没设折扣的补后
// （rate = null，「无折扣」）；目录停用了但组内设过折扣的项仍要出现，不然
// 那笔折扣就从界面上失踪了。两类内部都按模型名排序，展示顺序稳定。
func (e *DiscountGroup) Details(ctx context.Context, id int) (*dto.DiscountGroupDetailsView, error) {
	var row models.DiscountGroup
	if err := e.Orm.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, verrf("折扣分组不存在或已删除")
		}
		e.Log.Errorf("nasub discount group get: %s", err)
		return nil, err
	}
	var items []models.DiscountGroupItem
	if err := e.Orm.WithContext(ctx).Find(&items, "group_id = ?", id).Error; err != nil {
		e.Log.Errorf("nasub discount group items: %s", err)
		return nil, err
	}
	var dir []models.ModelConfig
	if err := e.Orm.WithContext(ctx).Find(&dir, "enabled = ?", true).Error; err != nil {
		e.Log.Errorf("nasub discount group dir: %s", err)
		return nil, err
	}

	set := make(map[string]bool, len(items))
	stored := make(map[string][]models.DiscountGroupItem, len(items))
	for _, it := range items {
		set[it.ChannelType+"\x00"+it.Name] = true
		stored[it.ChannelType] = append(stored[it.ChannelType], it)
	}
	dirModels := make(map[string][]string, len(dir))
	for _, m := range dir {
		dirModels[m.ChannelType] = append(dirModels[m.ChannelType], m.Name)
	}

	// 行序以启用目录为准（sort,id）；组内设过折扣、但分类已停用的项仍要
	// 出现——不然那笔折扣就从界面上失踪了——补在目录序之后按类型名排列。
	types, err := EnabledValues(ctx, e.Orm)
	if err != nil {
		e.Log.Errorf("nasub discount group catalog: %s", err)
		return nil, err
	}
	inCatalog := make(map[string]bool, len(types))
	for _, ct := range types {
		inCatalog[ct] = true
	}
	extra := make([]string, 0)
	seenType := make(map[string]bool, len(types))
	for _, it := range items {
		if seenType[it.ChannelType] || inCatalog[it.ChannelType] {
			seenType[it.ChannelType] = true
			continue
		}
		seenType[it.ChannelType] = true
		extra = append(extra, it.ChannelType)
	}
	sort.Strings(extra)
	all := append(append(make([]string, 0, len(types)+len(extra)), types...), extra...)

	view := &dto.DiscountGroupDetailsView{Id: row.Id, Name: row.Name, Enabled: row.Enabled, Items: []dto.DiscountGroupDetailsItem{}}
	for _, ct := range all {
		rows := stored[ct]
		sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
		for _, it := range rows {
			rate := it.Rate
			view.Items = append(view.Items, dto.DiscountGroupDetailsItem{ChannelType: ct, Model: it.Name, Rate: &rate})
		}
		dirNames := dirModels[ct]
		sort.Strings(dirNames)
		for _, name := range dirNames {
			if !set[ct+"\x00"+name] {
				view.Items = append(view.Items, dto.DiscountGroupDetailsItem{ChannelType: ct, Model: name, Rate: nil})
			}
		}
	}
	return view, nil
}

// SaveDetails 保存分组明细：整批校验、整批替换——事务内先删该组全部折扣
// 项再插提交集，后保存者为准；提交空集即清空整组。items 只收设了折扣的
// 项（「无折扣」不落行）。
func (e *DiscountGroup) SaveDetails(ctx context.Context, id int, items []dto.DiscountGroupDetailsSaveItem, by int, byName string) error {
	var row models.DiscountGroup
	if err := e.Orm.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return verrf("折扣分组不存在或已删除")
		}
		e.Log.Errorf("nasub discount group get: %s", err)
		return err
	}
	type key struct{ ct, model string }
	seen := make(map[key]bool, len(items))
	fresh := make([]models.DiscountGroupItem, 0, len(items))
	// 折扣项的分类校验对整本目录（含停用）：组里留着已停用分类的旧折扣，
	// 再保存一次不该被整批拒绝。
	catalog, err := AllValues(ctx, e.Orm)
	if err != nil {
		e.Log.Errorf("nasub discount group catalog: %s", err)
		return err
	}
	for _, it := range items {
		ct := strings.TrimSpace(it.ChannelType)
		if !slices.Contains(catalog, ct) {
			return verrf("折扣项的渠道类型不受支持")
		}
		name := strings.TrimSpace(it.Model)
		if name == "" {
			return verrf("折扣项缺少模型名")
		}
		if len([]rune(name)) > models.DiscountGroupModelMax {
			return verrf("折扣项的模型名最多 128 个字符")
		}
		if it.Rate < models.DiscountGroupRateMin || it.Rate > models.DiscountGroupRateMax {
			return verrf("折扣须在 0 至 99 之间（0.1 = 一折，1 = 面值）")
		}
		k := key{ct, name}
		if seen[k] {
			continue
		}
		seen[k] = true
		fresh = append(fresh, models.DiscountGroupItem{GroupId: id, ChannelType: ct, Name: name, Rate: it.Rate})
	}
	if len(fresh) > models.DiscountGroupItemsMax {
		return verrf("一次最多保存 %d 个折扣项", models.DiscountGroupItemsMax)
	}
	err = e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Unscoped 硬删除：折扣项没有独立生命周期（行跟着「保存」按钮成批
		// 进退），软删行会占着 (group_id, channel_type, model) 唯一键，让
		// 替换式保存的同键重插必撞索引。
		if err := tx.Unscoped().Where("group_id = ?", id).Delete(&models.DiscountGroupItem{}).Error; err != nil {
			return err
		}
		if len(fresh) == 0 {
			return nil
		}
		return tx.Create(&fresh).Error
	})
	if err != nil {
		e.Log.Errorf("nasub discount group save details: %s", err)
		return err
	}
	// 折扣项的保存也是分组的一次修改：最近修改人跟着走。
	return e.Orm.WithContext(ctx).Model(&models.DiscountGroup{}).Where("id = ?", id).
		Updates(map[string]interface{}{"update_by": by, "updated_name": byName}).Error
}

// discountGroupName 收口分组名：去空白、非空、限长。文案与 ErrCodes 注册
// 表逐字一致（errcode_test 守着）。
func discountGroupName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", verrf("请填写分组名称")
	}
	if len([]rune(name)) > models.DiscountGroupNameMax {
		return "", verrf("分组名称最多 64 个字符")
	}
	return name, nil
}

// discountGroupNumbers 收口备注性数值（优先级/权重）：0~9999。文案与
// ErrCodes 注册表逐字一致（errcode_test 守着）。
func discountGroupNumbers(priority, weight int) error {
	if priority < models.DiscountGroupNumberMin || priority > models.DiscountGroupNumberMax {
		return verrf("优先级须为 0 至 9999 的整数")
	}
	if weight < models.DiscountGroupNumberMin || weight > models.DiscountGroupNumberMax {
		return verrf("权重须为 0 至 9999 的整数")
	}
	return nil
}

// nameTaken 重名检查：exclude 是自己（修改时不与旧名撞）。
func (e *DiscountGroup) nameTaken(ctx context.Context, name string, exclude int) error {
	var n int64
	q := e.Orm.WithContext(ctx).Model(&models.DiscountGroup{}).Where("name = ?", name)
	if exclude > 0 {
		q = q.Where("id <> ?", exclude)
	}
	if err := q.Count(&n).Error; err != nil {
		e.Log.Errorf("nasub discount group unique: %s", err)
		return err
	}
	if n > 0 {
		return verrf("分组名称已存在")
	}
	return nil
}

func discountGroupView(r models.DiscountGroup) dto.DiscountGroupView {
	return dto.DiscountGroupView{
		Id: r.Id, Name: r.Name, Enabled: r.Enabled,
		Priority: r.Priority, Weight: r.Weight,
		UpdatedAt: r.UpdatedAt.Unix(), UpdatedName: r.UpdatedName,
	}
}

func discountGroupViews(rows []models.DiscountGroup) []dto.DiscountGroupView {
	out := make([]dto.DiscountGroupView, 0, len(rows))
	for _, r := range rows {
		out = append(out, discountGroupView(r))
	}
	return out
}
