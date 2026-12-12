/**
 * nasub 看板域 endpoints —— 控制台（首页）读的本地统计。2026-12 改版后
 * 不再有站点同步与缓存包：读接口现查本地库（密钥主表 + 日志同步落库的
 * 请求日志），永不触碰站点；前端按自己的节拍整包轮询。页面只出三张指标
 * 卡，接口只回汇总和。
 */
import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

/** 本地密钥数量（nasub_supply_key，软删行不计）。 */
export interface BoardKeyCounts {
  total: number
  enabled: number
  disabled: number
}

/** 本地消耗统计：两张卡片的数字——近 24 小时与保留期内累计（约 30 天）。 */
export interface BoardUsage {
  /** 近 24 小时 */
  requests: number
  tokens: number
  quota_usd: number
  /** 保留期内累计（约 30 天） */
  tokens_total: number
  quota_usd_total: number
}

export interface BoardStats {
  keys: BoardKeyCounts
  usage: BoardUsage
}

/** 控制台本地统计：整包现查，无版本短路。 */
export function getBoardStats() {
  return request<ApiResponse<BoardStats>>({
    url: '/api/v1/nasub/board', method: 'get'
  })
}
