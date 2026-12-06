package channels

import (
	"context"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// Template is what a submitted channel is shaped by: the one pool it goes to.
// 折扣不落在模板上（模板绑定渠道分组，折扣随绑定走，见 rates.go 的
// GroupRateByTemplate）。GroupIDs 是绑定的渠道分组 id 集合（可多个，须同类
// 型；空 = 未绑定，存量行）。
// Extra is the new-api passthrough baseline (merged under the caller's own
// extra), ProxySealed the encrypted egress address snapshotted into the
// channel's spec.
type Template struct {
	ID          int64
	Name        string
	ChannelType int
	GroupIDs    []int
	BaseURL     string
	Models      string
	Group       string
	PoolID      int64 // 一个模板对应一个站点
	Priority    int64
	Weight      int
	Extra       *models.TemplateExtra
	ProxySealed []byte
}

// GroupIdList splits a 渠道分组 binding column ("1,2,3") into its ids in
// stored order; an empty or unparseable entry is skipped. 解析宽松——列是运
// 营侧写死的 id 集合，坏值按缺席处理（匹配/折扣把它当未绑定）。
func GroupIdList(raw string) []int {
	out := make([]int, 0, 4)
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if n, err := strconv.Atoi(part); err == nil && n > 0 {
			out = append(out, n)
		}
	}
	return out
}

// ListTemplates returns every template, or only the enabled ones, by name.
func ListTemplates(ctx context.Context, orm *gorm.DB, enabledOnly bool) ([]Template, error) {
	q := orm.WithContext(ctx).Model(&models.Template{}).Order("name")
	if enabledOnly {
		q = q.Where("enabled = ?", true)
	}
	var rows []models.Template
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Template, len(rows))
	for i, t := range rows {
		out[i] = Template{ID: int64(t.Id), Name: t.Name, ChannelType: t.ChannelType, GroupIDs: GroupIdList(t.GroupIds), BaseURL: t.BaseUrl,
			Models: t.Models, Group: t.GroupName, PoolID: t.PoolId,
			Priority: int64(t.Priority), Weight: t.Weight,
			Extra: t.Extra, ProxySealed: t.ProxySealed}
	}
	return out, nil
}

// EnabledTemplates returns the enabled templates of one channel type.
func EnabledTemplates(ctx context.Context, orm *gorm.DB, channelType int) ([]Template, error) {
	all, err := ListTemplates(ctx, orm, true)
	if err != nil {
		return nil, err
	}
	var out []Template
	for _, t := range all {
		if t.ChannelType == channelType {
			out = append(out, t)
		}
	}
	return out, nil
}

// DisabledPoolIDs answers the ids of the pools that stopped taking new
// channels（站点禁用 = accept_new = false，站点管理页的启停开关）. One small
// read — the pool table is tiny.
func DisabledPoolIDs(ctx context.Context, orm *gorm.DB) (map[int64]struct{}, error) {
	var ids []int64
	if err := orm.WithContext(ctx).Model(&models.Pool{}).
		Where("accept_new = ?", false).Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	out := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		out[id] = struct{}{}
	}
	return out, nil
}

// FilterTemplatesTakingNew drops the templates bound to disabled pools——
// 「站点禁用 → 模板不可选」的选择层闸门：上传表单（Types）据此整体退场，
// 类型卡/分组/模型级联随之收窄。连接故障的站点（down，瞬态可恢复）不在
// 此列——它们的模板仍然可选，提交时有「站点暂时不可用」的重试语义；提交
// 侧 createMatched 的按命中校验保留作竞态兜底。
func FilterTemplatesTakingNew(ts []Template, disabled map[int64]struct{}) []Template {
	if len(disabled) == 0 {
		return ts
	}
	out := make([]Template, 0, len(ts))
	for _, t := range ts {
		if _, bad := disabled[t.PoolID]; bad {
			continue
		}
		out = append(out, t)
	}
	return out
}

var _ = gorm.ErrRecordNotFound
