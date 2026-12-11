package service

import (
	"time"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"

	"go-admin/app/admin/models"
	"go-admin/app/admin/service/dto"
	cDto "go-admin/common/dto"
)

type SysOperaLog struct {
	service.Service
}

// GetPage 操作日志清单。审计面不挂数据权限：能进这个页的角色看的本来
// 就是全部用户的操作（授权在路由层，admin 专属）；固定按操作时间倒序。
func (e *SysOperaLog) GetPage(c *dto.SysOperaLogGetPageReq, list *[]models.SysOperaLog, count *int64) error {
	orm := e.Orm.Model(&models.SysOperaLog{}).
		Scopes(
			cDto.MakeCondition(c.GetNeedSearch()),
			cDto.Paginate(c.GetPageSize(), c.GetPageIndex()),
		)
	if c.Start > 0 {
		orm = orm.Where("oper_time >= ?", time.Unix(c.Start, 0))
	}
	if c.End > 0 {
		orm = orm.Where("oper_time < ?", time.Unix(c.End, 0))
	}
	if err := orm.Order("oper_time DESC").Find(list).Limit(-1).Offset(-1).
		Count(count).Error; err != nil {
		e.Log.Errorf("Service GetSysOperaLogPage error:%s", err)
		return err
	}
	return nil
}
