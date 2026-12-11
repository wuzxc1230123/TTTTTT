/**
 * nasub 后台「失联渠道」endpoint（配置与运维目录）：本地意图与站点现状
 * 未收敛的渠道行——推送收敛管道的对账页，一切正常时应为空。只读：处置
 * 手段在渠道管理页（行级启停）与密钥管理页（撤下/重推）。可见性在路由层
 * （SupplierGuard 挡供应商）。
 */
import request from '@/utils/request'
import type { ApiResponse, PageResult } from '@/types/api'
import type { AdminSupplyKeyChannelItem } from './adminChannels'

/** 失联来源（六类，后端 LostSourceExpr 的归类，一行只归一类）。
 * 推送失败终态 / 推送退避重试中 / 站点带外删除 / 建站后变更未送达 /
 * 站点把它关了（快照 2 手动停、3 自动禁）/ 停用未生效（带外重开）。 */
export type LostChannelSource =
  | 'push_failed'
  | 'push_retrying'
  | 'remote_deleted'
  | 'delivery_pending'
  | 'site_disabled'
  | 'still_enabled'

/** 一行失联渠道：渠道管理行形态 + 分类/来源/快照时间。 */
export interface AdminLostChannelItem extends AdminSupplyKeyChannelItem {
  /** 渠道分类冻结值 */
  channelType: string
  /** 失联来源 */
  lostSource: LostChannelSource
  /** 站点侧快照时间（unix 秒；0 = 从未回读到） */
  cachedUpdatedAt: number
}

/** 失联渠道清单（服务端分页）：source 精确（白名单外忽略），供应商/
 * 标签/渠道名/站点名模糊，channelType 精确，start/end 时间范围（unix
 * 秒，落在渠道行 updated_at；0 = 不限）。 */
export function listLostChannels(params: {
  pageIndex?: number
  pageSize?: number
  source?: string
  siteName?: string
  channelType?: string
  label?: string
  channelName?: string
  owner?: string
  start?: number
  end?: number
}) {
  return request<ApiResponse<PageResult<AdminLostChannelItem>>>({
    url: '/api/v1/nasub/admin/lost-channels', method: 'get', params
  })
}
