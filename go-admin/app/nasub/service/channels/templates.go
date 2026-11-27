package channels

import (
	"context"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// Template is what a submitted channel is shaped by: the one pool it goes to.
// SettleRate is its 结算折扣 (应付 = 面额消耗 × 折扣; 1 = face value).
// Extra is the new-api passthrough baseline (merged under the caller's own
// extra), TestModel the model new-api's scheduled test should use (empty =
// the first of the selection), ProxySealed the encrypted egress address
// snapshotted into the channel's spec.
type Template struct {
	ID          int64
	Name        string
	ChannelType int
	BaseURL     string
	Models      string
	Group       string
	PoolID      int64 // 一个模板对应一个站点
	Priority    int64
	Weight      int
	SettleRate  float64
	Extra       *models.TemplateExtra
	TestModel   string
	ProxySealed []byte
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
		rate := t.SettleRate
		if rate <= 0 {
			rate = 1 // 旧行/缺省：面额口径
		}
		out[i] = Template{ID: int64(t.Id), Name: t.Name, ChannelType: t.ChannelType, BaseURL: t.BaseUrl,
			Models: t.Models, Group: t.GroupName, PoolID: t.PoolId,
			Priority: int64(t.Priority), Weight: t.Weight, SettleRate: rate,
			Extra: t.Extra, TestModel: t.TestModel, ProxySealed: t.ProxySealed}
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

var _ = gorm.ErrRecordNotFound
