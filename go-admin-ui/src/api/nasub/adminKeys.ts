/**
 * nasub 后台「密钥管理」endpoints（配置与运维目录）：全部供应商的提交——
 * 归属人随行的聚合清单、渠道任务明细与请求日志，外加运维（停启/撤下/
 * 重推/测试）。可见性在路由层（SupplierGuard 挡供应商），前端按菜单与
 * 按钮位显隐；运维语义与工作台一致（本地意图落库，对账轮异步下发站点）。
 */
import request from '@/utils/request'
import type { ApiResponse, PageResult } from '@/types/api'
import type { SupplyKeyItem, SupplyKeyChannelItem, SupplyKeyLogItem, KeyStatusResult, SubmitTestReport } from './keys'

/** 后台一行提交：工作台聚合行的同款（提交人 id/用户名已并入
 * SupplyKeyItem，两面清单同一份行形）。 */
export type AdminSupplyKeyItem = SupplyKeyItem

/** 全部密钥清单（服务端分页）：label 模糊、channelType 精确、owner 用户
 * 名模糊；status 状态口径（1 启用 / 2 停用，批内任一密钥停用即整批算停
 * 用；空 = 全部）、start/end 时间范围（unix 秒，左闭右开，批次最后更新
 * 时间——主表行与渠道子表行取大；0 = 不限）。 */
export function listAdminSupplyKeys(params: {
  pageIndex?: number
  pageSize?: number
  channelType?: string
  label?: string
  includeChildren?: boolean
  ownerId?: number
  owner?: string
  status?: number
  start?: number
  end?: number
}) {
  return request<ApiResponse<PageResult<AdminSupplyKeyItem>>>({
    url: '/api/v1/nasub/admin/keys', method: 'get', params
  })
}

/** 一次提交的渠道任务明细（全部归属）：state 过滤、channelName/siteName/
 * owner 模糊、status 站点侧现状口径（1 启用 / 2 停用；空 = 全部）、
 * start/end 时间范围（unix 秒，渠道行 updated_at；0 = 不限）。 */
export function listAdminKeyChannels(submitId: string, params: {
  state?: string
  channelName?: string
  siteName?: string
  owner?: string
  status?: number
  start?: number
  end?: number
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

/** 渠道测试（真实模型调用；失败是结果不是错误；model 空 = 站点自选）。 */
export function testAdminKeyChannel(channelRowId: number, model?: string) {
  return request<ApiResponse<{ ok: boolean; msg: string; seconds: number }>>({
    url: '/api/v1/nasub/admin/keys/channel-test', method: 'post', data: { channelRowId, model: model || undefined }
  })
}

/** 发起提交级渠道测试（异步两段式）：后台挑该提交已建成渠道中冻结模型
 * 名单最多的一行测一次（站点自选模型），立即回任务号；测试在后台跑。 */
export function startAdminSubmitTest(submitId: string) {
  return request<ApiResponse<SubmitTestReport>>({
    url: '/api/v1/nasub/admin/keys/channel-test/start', method: 'post', data: { submitId }
  })
}

/** 轮询提交级渠道测试结果（2s 一拍；任务不存在/过期会报错）。 */
export function pollAdminSubmitTest(submitId: string, testId: string) {
  return request<ApiResponse<SubmitTestReport>>({
    url: '/api/v1/nasub/admin/keys/channel-test/status', method: 'get', params: { submitId, testId }
  })
}
