import request from '@/utils/request'
import type { ApiResponse, PageQuery, PageResult } from '@/types/api'
import type { SysOperaLog, SysOperaLogGetPageReq } from '@/types/admin'

/** Endpoints for the operation-log page under 系统管理. */

export function listSysOperaLog(query: SysOperaLogGetPageReq & Partial<PageQuery>) {
  return request<ApiResponse<PageResult<SysOperaLog>>>({
    url: '/api/v1/sys-opera-log',
    method: 'get',
    params: query
  })
}
