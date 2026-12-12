/**
 * nasub 渠道分类目录 endpoints（「配置与运维 · 渠道分类」页）。目录是
 * nasub 内部分类学的唯一来源：模型配置页左侧菜单与批量添加校验、站点
 * 推送规则的行序与默认行都以它为准。value 是稳定标识（创建后锁定），
 * name 是显示名（落库，不进前端 i18n）。
 */
import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

/** 一行渠道分类。平台原生的渠道类型码不在目录里——各平台 adapter 自带
 * 映射（newapi 是 value→数字类型号的代码内映射表）。 */
export interface ChannelTypeItem {
  id: number
  value: string
  name: string
  sort: number
  enabled: boolean
  groups?: string[]
  models?: string[]
}

/** 新建/修改表单：value 只在新建时生效（修改带也按锁定处理）。 */
export interface ChannelTypeControl {
  value: string
  name: string
}

/** 分类清单（全量，含停用，按 sort,id 排序）；data 直接是数组——目录小而
 * 稳定，消费方一次拉全量。管理页与各消费方共用。上传页的分类候选不走
 * 这里（SupplierGuard 挡供应商）——工作台走 keys.ts 的 listSupplyKeyOptions。 */
export function listChannelTypes() {
  return request<ApiResponse<ChannelTypeItem[]>>({
    url: '/api/v1/nasub/channel-types', method: 'get'
  })
}

export function addChannelType(data: ChannelTypeControl) {
  return request<ApiResponse<ChannelTypeItem>>({
    url: '/api/v1/nasub/channel-types', method: 'post', data
  })
}

export function updateChannelType(id: number, data: ChannelTypeControl) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/channel-types/${id}`, method: 'put', data
  })
}

/** 启停：停用 = 从模型配置菜单、批量添加校验与站点推送规则中撤下，行与名单留库。 */
export function setChannelTypeStatus(id: number, enabled: boolean) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/channel-types/${id}/status`, method: 'post', data: { enabled }
  })
}
