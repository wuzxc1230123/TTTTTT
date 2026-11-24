package service

import (
	"context"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/service/dto"
)

// Alerts serves the data-alert page: the money-value regressions the worker
// caught (models.DataAlert), newest sighting first. Read-only — the worker
// writes, people look.
type Alerts struct {
	service.Service
}

// List answers one page of alerts plus the filter's open count (the badge the
// page shows). Channel and pool names join in for display: a soft-deleted
// channel keeps its row joinable by id, its name simply gone.
func (e *Alerts) List(ctx context.Context, q *dto.AlertsGetPageReq, list *[]dto.AlertRow, count, openCount *int64) error {
	base := func() *gorm.DB {
		db := e.Orm.WithContext(ctx).Table("nasub_data_alert a")
		if q.Kind != "" {
			db = db.Where("a.kind = ?", q.Kind)
		}
		switch q.Status {
		case "open":
			db = db.Where("a.recovered = 0")
		case "recovered":
			db = db.Where("a.recovered = 1")
		}
		if q.Start > 0 {
			db = db.Where("a.last_seen >= ?", q.Start)
		}
		if q.End > 0 {
			db = db.Where("a.last_seen < ?", q.End)
		}
		return db
	}
	if err := base().Count(count).Error; err != nil {
		return err
	}
	if err := base().
		Select("a.*, COALESCE(c.name, '') AS channel_name, COALESCE(p.name, '') AS pool_name").
		Joins("LEFT JOIN nasub_channel c ON a.target = 'channel' AND c.id = a.target_id").
		Joins("LEFT JOIN nasub_pool p ON a.target = 'pool' AND p.id = a.target_id").
		Order("a.last_seen DESC").
		Limit(q.GetPageSize()).Offset((q.GetPageIndex() - 1) * q.GetPageSize()).
		Scan(list).Error; err != nil {
		return err
	}
	return base().Where("a.recovered = 0").Count(openCount).Error
}
