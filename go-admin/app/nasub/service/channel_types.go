package service

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// 渠道分类目录的字段边界：value 是落库标识（小写字母开头，小写字母/数字/
// 下划线），创建后锁定；显示名给模型配置菜单、推送规则行与分类管理页直接
// 渲染，上限 64 字符与站点名称同量级。
const (
	channelTypeValueMax = 32
	channelTypeNameMax  = 64
	channelTypeValueRe  = `^[a-z][a-z0-9_]*$`
)

var channelTypeValuePattern = regexp.MustCompile(channelTypeValueRe)

// ChannelTypes 渠道分类目录（「配置与运维 · 渠道分类」页，后台专用）。
// 目录是 nasub 内部的分类学：模型配置按分类挂模型名单，站点推送规则按
// 分类一行。只有三种写操作——新建、改名/补类型码、启停；不做删除，被
// 模型名单与站点规则行引用的分类停用即撤下，历史数据保留。
type ChannelTypes struct {
	service.Service
}

// List 全部分类（启用 + 停用），按 sort,id 排序——管理页要能看见停用行，
// 其余消费方自己按 enabled 过滤。
func (e *ChannelTypes) List(ctx context.Context, list *[]dto.ChannelTypeView) error {
	var rows []models.ChannelType
	if err := e.Orm.WithContext(ctx).Order("sort ASC, id ASC").Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub channel type list: %s", err)
		return err
	}
	out := make([]dto.ChannelTypeView, 0, len(rows))
	for _, r := range rows {
		out = append(out, channelTypeView(r))
	}
	*list = out
	return nil
}

// Add 新建分类：value 小写字母开头、全小写字母/数字/下划线、唯一；name
// 必填。sort 排到当前目录末尾（新分类在菜单与规则行的最后出现）。
func (e *ChannelTypes) Add(ctx context.Context, c dto.ChannelTypeControl, by int) (*dto.ChannelTypeView, error) {
	value := strings.TrimSpace(c.Value)
	if value == "" {
		return nil, verrf("请填写分类标识")
	}
	if len(value) > channelTypeValueMax || !channelTypeValuePattern.MatchString(value) {
		return nil, verrf("分类标识须为小写字母开头，只含小写字母/数字/下划线")
	}
	name := strings.TrimSpace(c.Name)
	if name == "" || len([]rune(name)) > channelTypeNameMax {
		return nil, verrf("请填写显示名（最多 64 个字符）")
	}
	var count int64
	if err := e.Orm.WithContext(ctx).Model(&models.ChannelType{}).
		Where("value = ?", value).Count(&count).Error; err != nil {
		e.Log.Errorf("nasub channel type count: %s", err)
		return nil, err
	}
	if count > 0 {
		return nil, verrf("分类标识已存在")
	}
	var maxSort int
	if err := e.Orm.WithContext(ctx).Model(&models.ChannelType{}).
		Select("COALESCE(MAX(sort), 0)").Scan(&maxSort).Error; err != nil {
		e.Log.Errorf("nasub channel type max sort: %s", err)
		return nil, err
	}
	if err := validateTypeCode(c.TypeCode); err != nil {
		return nil, err
	}
	row := &models.ChannelType{
		Value: value, Name: name, Sort: maxSort + 1, Enabled: true, TypeCode: c.TypeCode,
	}
	row.CreateBy = by
	if err := e.Orm.WithContext(ctx).Create(row).Error; err != nil {
		e.Log.Errorf("nasub channel type create: %s", err)
		return nil, err
	}
	view := channelTypeView(*row)
	return &view, nil
}

// Update 改显示名与类型码。value 是稳定标识，创建后锁定——改了它，落在
// 模型名单与站点规则行上的旧值就成了孤儿。类型码是「补」的写操作：推送
// 建渠道取它，上传密钥遇到 0（未配置）的分类整单拒绝。
func (e *ChannelTypes) Update(ctx context.Context, id int, c dto.ChannelTypeControl, by int) error {
	name := strings.TrimSpace(c.Name)
	if name == "" || len([]rune(name)) > channelTypeNameMax {
		return verrf("请填写显示名（最多 64 个字符）")
	}
	if err := validateTypeCode(c.TypeCode); err != nil {
		return err
	}
	res := e.Orm.WithContext(ctx).Model(&models.ChannelType{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"name": name, "type_code": c.TypeCode, "update_by": by,
		})
	if res.Error != nil {
		e.Log.Errorf("nasub channel type update: %s", res.Error)
		return res.Error
	}
	if res.RowsAffected == 0 {
		if rowsExist(ctx, e.Orm, &models.ChannelType{}, "id = ?", id) {
			return nil // 同值更新：MySQL 按变更行数计 0，行其实在
		}
		return verrf("渠道分类不存在或已删除")
	}
	return nil
}

// SetStatus 启停一个分类。停用 = 模型配置菜单收起该类、批量添加拒绝该
// 类、站点推送规则不再显示该类行；行与名单留库，重新启用原样回来。
func (e *ChannelTypes) SetStatus(ctx context.Context, id int, enabled bool, by int) error {
	res := e.Orm.WithContext(ctx).Model(&models.ChannelType{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{"enabled": enabled, "update_by": by})
	if res.Error != nil {
		e.Log.Errorf("nasub channel type status: %s", res.Error)
		return res.Error
	}
	if res.RowsAffected == 0 {
		if rowsExist(ctx, e.Orm, &models.ChannelType{}, "id = ?", id) {
			return nil // 同值启停：幂等重放按成功回
		}
		return verrf("渠道分类不存在或已删除")
	}
	return nil
}

// EnabledValues 启用分类的 value 清单（按 sort,id），给模型配置批量添加
// 校验与站点推送规则的行生成用——白名单退役后的唯一口径。
func EnabledValues(ctx context.Context, orm *gorm.DB) ([]string, error) {
	var values []string
	if err := orm.WithContext(ctx).Model(&models.ChannelType{}).
		Where("enabled = ?", true).Order("sort ASC, id ASC").
		Pluck("value", &values).Error; err != nil {
		return nil, err
	}
	return values, nil
}

// AllValues 全目录的 value 清单（含停用，按 sort,id）：给「分类必须在目录
// 里存在」这类引用校验用——折扣分组里留着已停用分类的旧折扣项，再保存
// 一次不该被整批拒绝。
func AllValues(ctx context.Context, orm *gorm.DB) ([]string, error) {
	var values []string
	if err := orm.WithContext(ctx).Model(&models.ChannelType{}).
		Order("sort ASC, id ASC").Pluck("value", &values).Error; err != nil {
		return nil, err
	}
	return values, nil
}

func channelTypeView(r models.ChannelType) dto.ChannelTypeView {
	return dto.ChannelTypeView{
		Id: r.Id, Value: r.Value, Name: r.Name, Sort: r.Sort, Enabled: r.Enabled,
		TypeCode: r.TypeCode,
	}
}

// validateTypeCode 类型码的边界：0 = 未配置（合法，上传时整单拒绝），
// 正整数 = new-api 的渠道类型号；负数不收。
func validateTypeCode(code int) error {
	if code < 0 {
		return verrf("类型码须为 0 或正整数（0 = 未配置）")
	}
	return nil
}

// UploadList returns only categories accepted by active sites and rules.
// 上传页的消费入口是 Keys.UploadOptions（工作台路由 /nasub/upload-options）——
// channel-types 管理面不再挂 upload 参数分支。
func (e *ChannelTypes) UploadList(ctx context.Context, list *[]dto.ChannelTypeView) error {
	if err := e.List(ctx, list); err != nil {
		return err
	}
	out := make([]dto.ChannelTypeView, 0)
	keys := Keys{Service: e.Service}
	for _, item := range *list {
		if !item.Enabled || item.TypeCode <= 0 {
			continue
		}
		matches, _, err := keys.matchRules(ctx, item.Value, 1)
		if err != nil {
			return err
		}
		if len(matches) == 0 {
			continue
		}
		seenModels, seenGroups := map[string]bool{}, map[string]bool{}
		for _, match := range matches {
			for _, group := range strings.Split(match.group, ",") {
				group = strings.TrimSpace(group)
				if group != "" && !seenGroups[group] {
					item.Groups = append(item.Groups, group)
					seenGroups[group] = true
				}
			}
			var names []string
			if err := json.Unmarshal([]byte(match.modelsJSON), &names); err != nil {
				return err
			}
			for _, name := range names {
				if !seenModels[name] {
					item.Models = append(item.Models, name)
					seenModels[name] = true
				}
			}
		}
		out = append(out, item)
	}
	*list = out
	return nil
}
