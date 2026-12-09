/**
 * nasub 折扣分组域 endpoints ——「配置与运维 · 折扣分组」页：命名的逐模型
 * 折扣目录。组只有名字与启停两个面；折扣项挂在明细端点上整批读写——
 * 保存是整批替换（后保存者为准），没有逐行增删。
 */
import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

/** 一行折扣分组：updatedAt 是 unix 秒；updatedName 是最近修改人（写路径冗余）；
 * priority/weight 是备注性数值（仅登记展示，不参与排序与选用）。 */
export interface DiscountGroupItem {
  id: number
  name: string
  enabled: boolean
  priority: number
  weight: number
  /** unix 秒 */
  updatedAt: number
  updatedName: string
}

/** 分组的待存字段（启停与折扣项各有独立端点）。 */
export interface DiscountGroupControl {
  name: string
  priority: number
  weight: number
}

/** 明细里的一条：rate 为 null = 该模型没有折扣（目录模型补齐展示）。 */
export interface DiscountGroupDetailItem {
  channelType: string
  model: string
  rate: number | null
}

/** 分组明细：items 是「渠道类型 → 模型 → 折扣」的并集清单（已设折扣在前，
 * 渠道类型按白名单序）。 */
export interface DiscountGroupDetails {
  id: number
  name: string
  enabled: boolean
  items: DiscountGroupDetailItem[]
}

/** 明细的待存项：只收设了折扣的（rate 未设的项不上送，未出现的组合即被清除）。 */
export interface DiscountGroupDetailSaveItem {
  channelType: string
  model: string
  rate: number
}

/** 分组列表（服务端分页）；name 对分组名称模糊匹配，status 取 enabled / disabled，空 = 全部。 */
export function listDiscountGroups(params?: {
  name?: string
  status?: string
  pageIndex?: number
  pageSize?: number
}) {
  return request<ApiResponse<{ list: DiscountGroupItem[]; count: number }>>({
    url: '/api/v1/nasub/discount-groups', method: 'get', params
  })
}

/** 新建分组：收名字与备注性数值（优先级/权重），启用出厂；重名拒绝。 */
export function addDiscountGroup(data: DiscountGroupControl) {
  return request<ApiResponse<DiscountGroupItem>>({
    url: '/api/v1/nasub/discount-groups', method: 'post', data
  })
}

/** 修改分组名与备注性数值（优先级/权重）。 */
export function updateDiscountGroup(id: number, data: DiscountGroupControl) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/discount-groups/${id}`, method: 'put', data
  })
}

/** 启停：停用即整组退出选用范围，折扣项原样保留。 */
export function setDiscountGroupStatus(id: number, enabled: boolean) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/discount-groups/${id}/status`, method: 'post', data: { enabled }
  })
}

/** 分组明细：渠道类型 × 模型 × 折扣（无折扣的模型也在列，rate = null）。 */
export function getDiscountGroupDetails(id: number) {
  return request<ApiResponse<DiscountGroupDetails>>({
    url: `/api/v1/nasub/discount-groups/${id}/details`, method: 'get'
  })
}

/** 保存明细：整批替换，后保存者为准——items 只收设了折扣的项，空集 = 清空整组。 */
export function saveDiscountGroupDetails(id: number, items: DiscountGroupDetailSaveItem[]) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/discount-groups/${id}/details`, method: 'put', data: { items }
  })
}
