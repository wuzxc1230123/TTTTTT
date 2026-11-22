package service

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/poolsync"
)

// GetSync 号池的同步状态（含未处理冲突数）。
func (e *Pools) GetSync(poolID int64, out *dto.PoolSyncView) error {
	var ps models.PoolSync
	err := e.Orm.First(&ps, "pool_id = ?", poolID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ValidationError{errors.New("该号池从未配置过日志同步")}
	}
	if err != nil {
		return err
	}
	*out = dto.PoolSyncView{PoolSync: ps}
	return e.Orm.Model(&models.SyncConflict{}).Where("pool_id = ? AND resolved = 0", poolID).
		Count(&out.OpenConflicts).Error
}

// SetSync 设置同步参数。开启即热生效（worker 的 Syncer 下一轮读到）。
func (e *Pools) SetSync(ctx context.Context, c *dto.SyncControlReq, by int, byName string) error {
	if err := e.poolExists(c.Id); err != nil {
		return err
	}
	backfill := 1
	if c.BackfillDays != nil {
		backfill = *c.BackfillDays
	}
	if backfill < 0 || backfill > poolsync.MaxBackfillDays {
		return ValidationError{fmt.Errorf("回补天数须在 0-%d 之间", poolsync.MaxBackfillDays)}
	}
	if err := poolsync.Set(ctx, e.Orm, c.Id, poolsync.Control{Enabled: c.Enabled, IntervalS: c.IntervalS,
		WindowS: c.WindowS, MaxWindows: c.MaxWindows}, backfill); err != nil {
		return err
	}
	e.audit(ctx, by, byName, "pool.sync_update", fmt.Sprint(c.Id), audit.Detail{
		"enabled": c.Enabled, "interval_s": c.IntervalS, "window_s": c.WindowS, "max_windows": c.MaxWindows})
	return nil
}

// ResetSync 清空该池同步日志并重新回补（Mongo DropPool + 游标回拨 +
// 未处理冲突结案）。
func (e *Pools) ResetSync(ctx context.Context, c *dto.SyncResetReq, by int, byName string) error {
	if err := e.poolExists(c.Id); err != nil {
		return err
	}
	backfill := 1
	if c.BackfillDays != nil {
		backfill = *c.BackfillDays
	}
	if backfill < 0 || backfill > poolsync.MaxBackfillDays {
		return ValidationError{fmt.Errorf("回补天数须在 0-%d 之间", poolsync.MaxBackfillDays)}
	}
	if err := poolsync.Reset(ctx, e.Orm, c.Id, backfill, by); err != nil {
		return err
	}
	if mongo := runtime.Mongo(); mongo != nil {
		if s := mongo.Get(); s != nil {
			if _, err := s.DropPool(context.WithoutCancel(ctx), c.Id); err != nil {
				e.Log.Errorf("nasub: 重置同步时清理号池 %d 的 Mongo 日志失败：%v", c.Id, err)
			}
		}
	}
	e.audit(ctx, by, byName, "pool.sync_reset", fmt.Sprint(c.Id), audit.Detail{"backfill_days": backfill})
	return nil
}

// ListConflicts 该池的同步冲突，未处理在前。
func (e *Pools) ListConflicts(poolID int64, list *[]dto.ConflictView) error {
	if err := e.poolExists(poolID); err != nil {
		return err
	}
	rows, err := poolsync.Conflicts(context.Background(), e.Orm, poolID, 100)
	*list = rows
	return err
}

// ResolveConflict 接受一条冲突；全部处理完同步自动恢复。
func (e *Pools) ResolveConflict(ctx context.Context, c *dto.ConflictResolveReq, by int, byName string) (bool, error) {
	resumed, err := poolsync.Resolve(ctx, e.Orm, c.PoolId, c.Id, by)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, errors.New("冲突不存在或已处理")
	}
	if err == nil {
		e.audit(ctx, by, byName, "pool.conflict_resolve", fmt.Sprintf("%d/%d", c.PoolId, c.Id),
			audit.Detail{"resumed": resumed})
	}
	return resumed, err
}

func (e *Pools) poolExists(poolID int64) error {
	var n int64
	if err := e.Orm.Model(&models.Pool{}).Where("id = ?", poolID).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return errors.New("号池不存在")
	}
	return nil
}
