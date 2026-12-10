/**
 * nasub 后台「渠道管理」endpoints（配置与运维目录）：跨提交跨站点的全局
 * 渠道清单——每行带所属提交（submitId/label/ownerName）指回密钥管理页。
 * 行级启停（聚批渠道有同伴走摘钥/接回，独占渠道走渠道级 SetStatus，对账
 * 轮下发站点）+ 渠道测试（测试端点复用 adminKeys 的 testAdminKeyChannel）。
 * 可见性在路由层（SupplierGuard 挡供应商），前端按菜单与按钮位显隐。
 */
import request from '@/utils/request'
import type { ApiResponse, PageResult } from '@/types/api'
import type { SupplyKeyChannelItem } from './keys'

/** 后台一行渠道：渠道行现状 + 所属提交的定位。 */
export interface AdminSupplyKeyChannelItem extends SupplyKeyChannelItem {
  /** 所属提交的幂等键（指回密钥管理页的明细） */
  submitId: string
  /** 提交标签（批次名，系统生成名带时间戳后缀） */
  label: string
  /** 提交人用户名（用户已删给 u<id>） */
  ownerName: string
}

/** 全部渠道清单（服务端分页）：state/siteId/channelType 精确，label/
 * channelName/siteName/owner 模糊，status 站点侧现状口径，start/end 时间
 * 范围（unix 秒，落在渠道行 updated_at；0 = 不限）。 */
export function listAdminChannels(params: {
  pageIndex?: number
  pageSize?: number
  siteName?: string
  identifier?: string
  status?: number
  state?: string
  siteId?: number
  channelType?: string
  label?: string
  channelName?: string
  owner?: string
  start?: number
  end?: number
}) {
  return request<ApiResponse<PageResult<AdminSupplyKeyChannelItem>>>({
    url: '/api/v1/nasub/admin/channels', method: 'get', params
  })
}

/** 行级启停的同步结果：当场下发站点的成败与原因。 */
export interface ChannelStatusResult {
  /** true = 已当场推到站点（脏标已清、快照同步）；false = 意图已落库，
   * 站点由对账轮稍后自动续推（message 带原因） */
  synced: boolean
  /** 未同步到的原因（站点繁忙/停用/同步失败的摘要） */
  message: string
}

/**
 * 渠道行级停用/启用（站点侧现状列的开关）：本地意图先落库，随后当场下发
 * 站点——聚批渠道有同伴密钥时停用 = 摘钥（渠道与同伴不受牵连）、启用 =
 * 接回；独占渠道走渠道级启停。推送失败不回滚意图：对账轮按退避续推，
 * synced=false 如实回报。
 */
export function setAdminChannelStatus(id: number, enabled: boolean) {
  return request<ApiResponse<ChannelStatusResult>>({
    url: '/api/v1/nasub/admin/channels/status', method: 'post', data: { id, enabled }
  })
}
