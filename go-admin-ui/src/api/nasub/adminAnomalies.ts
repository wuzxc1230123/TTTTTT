/**
 * nasub 后台「渠道预警」endpoint（配置与运维目录）：worker 轮次写入的预警
 * 台账——一行 = 一个问题实例（指纹去重，复现只涨次数与最近时间；快照列在
 * 发现时刻定格，resolved_at 销警）。与失联渠道页同源互补：失联页答「现在
 * 有什么不一致」，这里答「什么时候开始、复现多少次、是否平息」。只读。
 */
import request from '@/utils/request'
import type { ApiResponse, PageResult } from '@/types/api'
import type { AnomalyCategory } from '@/constants/anomalies'

/** 一行预警台账：快照列自含定位信息（发现时刻定格），detail 是 JSON 现场
 *  证据串（state/wantStatus/cachedStatus/attempts/lastError/阶梯档位，按
 *  档位裁剪）。 */
export interface AdminKeyAnomalyItem {
  id: number
  /** 预警档位（六档封闭集合） */
  kind: string
  /** 类别由 kind 派生随行下发（lifecycle/push/site；未知档位空串） */
  category: AnomalyCategory | ''
  /** 渠道子表行 id（站点级回读异常为 0） */
  rowId: number
  /** 指回密钥管理页那次提交 */
  supplyKeyId: number
  siteId: number
  siteName: string
  channelName: string
  label: string
  channelType: string
  ownerName: string
  newapiChannelId: number | null
  detail: string
  /** 同指纹累计出现次数（首次 = 1） */
  occurrences: number
  /** unix 秒 */
  firstSeenAt: number
  lastSeenAt: number
  resolvedAt: number
  /** resolvedAt>0 的派生布尔（状态列直接读） */
  resolved: boolean
}

/** 预警台账清单（服务端分页）：status 三态 open/resolved/all（缺省活跃），
 *  category/kind 精确，owner/label/channelName 走快照列模糊，start/end 时间
 *  范围（unix 秒，落在最近复现 lastSeenAt；0 = 不限）。 */
export function listAnomalies(params: {
  pageIndex?: number
  pageSize?: number
  status?: string
  category?: string
  kind?: string
  owner?: string
  label?: string
  channelName?: string
  start?: number
  end?: number
}) {
  return request<ApiResponse<PageResult<AdminKeyAnomalyItem>>>({
    url: '/api/v1/nasub/admin/anomalies', method: 'get', params
  })
}
