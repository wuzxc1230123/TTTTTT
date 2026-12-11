package dto

import (
	"go-admin/common/dto"
)

// SysOperaLogGetPageReq 操作日志清单搜索：操作者/地址模糊、状态精确、
// 操作时间窗（unix 秒，左闭右开，均可省）。时间窗没有 search 标签可用
// （MakeCondition 无 between），由 service 手工拼条件。
type SysOperaLogGetPageReq struct {
	dto.Pagination `search:"-"`
	OperName       string `form:"operName" search:"type:contains;column:oper_name;table:sys_opera_log" comment:"操作者"`
	OperUrl        string `form:"operUrl" search:"type:contains;column:oper_url;table:sys_opera_log" comment:"访问地址"`
	Status         string `form:"status" search:"type:exact;column:status;table:sys_opera_log" comment:"操作状态 1成功 2失败"`
	Start          int64  `form:"start" search:"-" comment:"操作时间起（unix 秒，含）"`
	End            int64  `form:"end" search:"-" comment:"操作时间止（unix 秒，不含）"`
}

func (m *SysOperaLogGetPageReq) GetNeedSearch() interface{} {
	return *m
}
