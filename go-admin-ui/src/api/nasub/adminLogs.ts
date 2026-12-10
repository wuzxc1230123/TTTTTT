/**
 * nasub「请求日志」平铺明细 endpoints，两个入口共用一套行形：后台「请求
 * 日志管理」（配置与运维目录，全库）与工作台「请求日志」（渠道目录，家
 * 族口径——供应商=自己+名下子供应商，子供应商=仅自己，服务端写死）。
 * 数据是 worker 从站点日志导出流抄进应用库的有归属日志，只保留 30 天。
 * 日志表不给总数（数大范围的行数正是日志表不该跑的查询），续页走游标：
 * next 为下一页游标（null = 没有了），由页面持有、原样带回。
 */
import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

/** 续页游标 = 上一页最后一行的排序键（created_at/log_id/site_id 均倒序）。 */
export interface AdminLogCursor {
  createdAt: number
  logId: number
  siteId: number
}

/** 一行有归属的消费日志：批次与提交人随行，额度按站点换算单位折算。 */
export interface AdminLogItem {
  pushModels: string[]
  channelType: string
  channelTypeName: string
  /** 站点侧推送名（渠道行不在了给空） */
  channelName: string
  ownerIsSubSupplier: boolean
  siteId: number
  siteName: string
  /** 站点日志 id（行身份，与 siteId/createdAt 构成幂等键） */
  logId: number
  /** 密钥主表行（批次定位） */
  supplyKeyId: number
  /** 批次标签（密钥行不在了给空） */
  supplyLabel: string
  ownerUserId: number
  /** 提交人用户名（用户已删给 u<id>） */
  ownerName: string
  modelName: string
  promptTokens: number
  completionTokens: number
  /** 站点原始配额（不换算） */
  quota: number
  quotaUsd: number
  useTime: number
  /** 站点请求时间（unix 秒） */
  createdAt: number
}

/** 一页明细：时间倒序；next 为下一页游标（null = 没有了）。不提供总数。 */
export interface AdminLogPage {
  list: AdminLogItem[]
  next: AdminLogCursor | null
}

/**
 * 请求日志全局明细（后台）：start/end 必填（unix 秒，左闭右开），单次最
 * 多 30 天（同保留期）；label 标签模糊、modelName 精确；limit 默认 20、
 * 上限 200；续页带游标三件套。
 */
export function listAdminLogs(params: {
  familyOwner?: number
  start: number
  end: number
  channelType?: string
  channelName?: string
  siteName?: string
  supplier?: string
  label?: string
  modelName?: string
  owner?: number
  cursorAt?: number
  cursorLogId?: number
  cursorSiteId?: number
  limit?: number
}) {
  return request<ApiResponse<AdminLogPage>>({
    url: '/api/v1/nasub/admin/logs', method: 'get', params
  })
}

/**
 * 我的请求日志明细（供应商工作台）：同一套参数与行形，可见集由服务端写
 * 死为调用者的家族（供应商=自己+名下子供应商，子供应商=仅自己）。
 */
export function listPortalLogs(params: {
  start: number
  end: number
  channelType?: string
  channelName?: string
  siteName?: string
  supplier?: string
  label?: string
  modelName?: string
  owner?: number
  cursorAt?: number
  cursorLogId?: number
  cursorSiteId?: number
  limit?: number
}) {
  return request<ApiResponse<AdminLogPage>>({
    url: '/api/v1/nasub/portal/logs', method: 'get', params
  })
}

/** 本人日志：服务端按登录身份限定归属，不接受供应商或归属筛选。 */
export function listOwnPortalLogs(params: {
  start: number
  end: number
  label?: string
  channelType?: string
  cursorAt?: number
  cursorLogId?: number
  cursorSiteId?: number
  limit?: number
}) {
  return request<ApiResponse<AdminLogPage>>({
    url: '/api/v1/nasub/portal/logs/mine', method: 'get', params
  })
}
