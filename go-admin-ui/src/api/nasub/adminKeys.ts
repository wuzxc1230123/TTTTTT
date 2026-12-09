/**
 * nasub 后台「密钥管理」endpoints（配置与运维目录）：全部供应商的提交——
 * 归属人随行的聚合清单、渠道任务明细与请求日志，外加运维（停启/撤下/
 * 重推/测试）。可见性在路由层（SupplierGuard 挡供应商），前端按菜单与
 * 按钮位显隐；运维语义与工作台一致（本地意图落库，对账轮异步下发站点）。
 */
import request from '@/utils/request'
import type { ApiResponse, PageResult } from '@/types/api'
import type { SupplyKeyItem, SupplyKeyChannelItem, SupplyKeyLogItem, KeyStatusResult } from './keys'

/** 后台一行提交：工作台聚合行的同款（提交人 id/用户名已并入
 * SupplyKeyItem，两面清单同一份行形）。 */
export type AdminSupplyKeyItem = SupplyKeyItem

/** 全部密钥清单（服务端分页）：label 模糊、channelType 精确、owner 用户名模糊。 */
export function listAdminSupplyKeys(params: {
  pageIndex?: number
  pageSize?: number
  channelType?: string
  label?: string
  owner?: string
}) {
  return request<ApiResponse<PageResult<AdminSupplyKeyItem>>>({
    url: '/api/v1/nasub/admin/keys', method: 'get', params
  })
}

/** 一次提交的渠道任务明细（全部归属）。 */
export function listAdminKeyChannels(submitId: string, params: {
  state?: string
  pageIndex?: number
  pageSize?: number
}) {
  return request<ApiResponse<PageResult<SupplyKeyChannelItem>>>({
    url: `/api/v1/nasub/admin/keys/${submitId}/channels`, method: 'get', params
  })
}

/** 一次提交的请求日志（全部归属）。 */
export function listAdminKeyLogs(submitId: string, params: {
  modelName?: string
  siteId?: number
  pageIndex?: number
  pageSize?: number
}) {
  return request<ApiResponse<PageResult<SupplyKeyLogItem>>>({
    url: `/api/v1/nasub/admin/keys/${submitId}/logs`, method: 'get', params
  })
}

/** 停用/启用一把密钥：意图落库后当场下发各站点（聚批逐钥摘出/接回、
 * 独占渠道渠道级 SetStatus）；某站失败退回异步续推。 */
export function setAdminKeyStatus(id: number, enabled: boolean) {
  return request<ApiResponse<KeyStatusResult>>({
    url: '/api/v1/nasub/admin/keys/status', method: 'post', data: { id, enabled }
  })
}

/** 撤下一把密钥（建成行对账轮删除，未建成行就地收口）。 */
export function offlineAdminKey(id: number) {
  return request<ApiResponse<null>>({
    url: '/api/v1/nasub/admin/keys/offline', method: 'post', data: { id }
  })
}

/** 配置重推（冻结配置下发站点，failed 行拨回重走）。 */
export function repushAdminKeyConfig(id: number) {
  return request<ApiResponse<null>>({
    url: '/api/v1/nasub/admin/keys/repush', method: 'post', data: { id }
  })
}

/** 渠道测试（真实模型调用；失败是结果不是错误）。 */
export function testAdminKeyChannel(channelRowId: number) {
  return request<ApiResponse<{ ok: boolean; msg: string; seconds: number }>>({
    url: '/api/v1/nasub/admin/keys/channel-test', method: 'post', data: { channelRowId }
  })
}
