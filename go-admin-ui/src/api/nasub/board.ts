/**
 * nasub 看板域 endpoints —— 平台数据看板（控制台页）读的缓存数据包。
 * worker 定时从各站点汇总后整包落缓存行，读接口永不触碰站点；前端带
 * version 轮询，内容未变即 {unchanged:true} 空响应。
 */
import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

/** 图表的一个堆叠单元：某小时（或某天/周折算桶）×模型的次数、Token 与消耗。 */
export interface BoardModelHour {
  /** 桶起点，unix 秒 */
  hour: number
  model: string
  count: number
  tokens: number
  quota_usd: number
}

/** 一个站点的看板切片：卡片数字（24h 汇总 + 实时 rpm/tpm）与两段时间序列。 */
export interface BoardSite {
  site_id: number
  name: string
  /** up=false 或 stale=true 的行是失联站保留的旧值，页面按「离线」呈现 */
  up: boolean
  stale: boolean
  /** 近 24 小时，来自站点侧 quota_data */
  requests: number
  tokens: number
  quota_usd: number
  rpm: number
  tpm: number
  /** 近 48 小时的小时桶 */
  series: BoardModelHour[]
  /** 近 29 天的本地日历日桶 */
  daily: BoardModelHour[]
}

export interface BoardTotals {
  requests: number
  tokens: number
  quota_usd: number
  rpm: number
  tpm: number
}

export interface BoardPackage {
  generated_at: number
  /** 小时序列的实际窗口（近 N 小时），前端的小时档位裁到这里以内 */
  window_hours: number
  sites: BoardSite[]
  totals: BoardTotals
}

export interface BoardEnvelope {
  generated_at: number
  unchanged: boolean
  worker_stale: boolean
  package: BoardPackage | null
}

/** 看板数据包：version=已持有的 generated_at，相同则服务端只回 unchanged。 */
export function getBoard(version?: number) {
  return request<ApiResponse<BoardEnvelope>>({
    url: '/api/v1/nasub/board', method: 'get',
    params: { ...(version ? { version } : {}) }
  })
}
