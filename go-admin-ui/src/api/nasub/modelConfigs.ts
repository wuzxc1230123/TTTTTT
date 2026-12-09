/**
 * nasub 模型配置域 endpoints ——「配置与运维 · 模型配置」页：渠道类型 →
 * 可选模型目录。只有清单/批量添加/批量启停三组接口（行内启停 = ids 一个
 * 的批量启停）；目录不做删除，误加的模型停用即可。
 */
import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

/** 一行模型目录：模型名 + 启用开关；channelType 是 8 类白名单之一。 */
export interface ModelConfigItem {
  id: number
  channelType: string
  model: string
  enabled: boolean
}

/** 模型配置列表（服务端分页，模型名升序）；status 取 enabled / disabled，空 = 全部。 */
export function listModelConfigs(params?: {
  channelType?: string
  keyword?: string
  status?: string
  pageIndex?: number
  pageSize?: number
}) {
  return request<ApiResponse<{ list: ModelConfigItem[]; count: number }>>({
    url: '/api/v1/nasub/model-configs', method: 'get', params
  })
}

/**
 * 批量添加模型：一个类型 + 一组模型名（多行文本拆来）。服务端请求内去重、
 * 已存在的跳过；回执带 added/skipped 计数，两者都值得报告。
 */
export function addModelConfigs(data: { channelType: string; names: string[] }) {
  return request<ApiResponse<{ added: number; skipped: number }>>({
    url: '/api/v1/nasub/model-configs', method: 'post', data
  })
}

/** 批量启停：ids 非空；行内启停 = ids 只有一个。停用即从可选名单撤下。 */
export function setModelConfigsStatus(ids: number[], enabled: boolean) {
  return request<ApiResponse<unknown>>({
    url: '/api/v1/nasub/model-configs/status', method: 'post', data: { ids, enabled }
  })
}
