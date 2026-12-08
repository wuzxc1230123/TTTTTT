/**
 * <域> endpoints —— 从 api/nasub/index.ts 按域拆出（barrel 保持原导入路径）。
 */
import request from '@/utils/request'
import type { ApiResponse, PageResult } from '@/types/api'

// ---- 操作日志（后台） ----

// ---- 操作日志（后台） ----

/** One operation-log row (backend audit.Row): who did what to which data. */
export interface AuditLogRow {
  id: number
  actor_id: number
  actor_name: string
  /** 动作名（channel.create / pool.test / http.post…）。 */
  action: string
  /** 目标类型（channel/pool/…；http 降级行记 route）。 */
  target: string
  target_id: string
  success: boolean
  /** 附加信息：http_method/http_route/http_status/query/ip/latency_ms + 业务字段。 */
  detail: Record<string, unknown> | null
  created_at: string
}

/** 操作日志: server-paged, all filters optional（后端 audit.Page）。 */
export function listAuditLogs(params: Record<string, unknown>) {
  return request<ApiResponse<PageResult<AuditLogRow>>>(
    { url: '/api/v1/nasub/auditlogs', method: 'get', params }
  )
}

// ---- 请求日志（供货管理 · 后台专用；工作台走 /portal 前缀的同一份） ----

// ---- 请求日志（供货管理 · 后台专用；工作台走 /portal 前缀的同一份） ----

/** 请求日志明细行（backend requestlog.LogRow）：一条有归属的消费日志，
 *  行上带着它所属批次（标识 / 渠道分组）与请求发生时的归属人。 */
export interface RequestLogRow {
  pool_id: number
  /** 站点自己的日志 id（无 id 的站点是负数的内容哈希）。 */
  log_id: number
  /** 请求时间（unix 秒）。 */
  created_at: number
  /** new-api 的日志类型；同步只落消费日志，所以恒为 2。 */
  type: number
  model_name: string
  prompt_tokens: number
  completion_tokens: number
  quota: number
  used: number
  /** 耗时（秒）。 */
  use_time: number
  channel_id: number
  /** 渠道的推送名（渠道删了也带着）。 */
  channel_name: string
  /** 行所属批次与它的渠道分组（批次删了标识留空）。 */
  supply_id: number
  supply_label: string
  group_name: string
  /** 请求发生时的归属人（归属后来挪过也以当时为准）。 */
  owner_user_id: number
  owner_name: string
}

/** 续页游标 = 上一页最后一行的排序键，原样带回。 */
export interface RequestLogCursor {
  created_at: number
  log_id: number
  pool_id: number
}

/** 明细一页：时间倒序；next 为下一页游标（null = 没有了）。不提供总数。 */
export interface RequestLogPage {
  list: RequestLogRow[]
  next: RequestLogCursor | null
}

/** 请求日志明细：start/end 必填（unix 秒），单次最多 15 天；supply_id 缺省
 *  = 可见集内全部批次（页面平铺读），给了就只看该批次；另有 label（批次
 *  标识模糊）筛选。没有归属人参数——后台全可见集、工作台「自己 + 子供应
 *  商」都由服务端写死；续页带游标三项。 */
export function listRequestLogs(params: Record<string, unknown>) {
  return request<ApiResponse<RequestLogPage>>(
    { url: '/api/v1/nasub/request-logs', method: 'get', params }
  )
}

/** 供应商工作台 · 我的请求日志明细：同上，可见集写死为调用者的家族（自己 + 子供应商）。 */
export function listOwnRequestLogs(params: Record<string, unknown>) {
  return request<ApiResponse<RequestLogPage>>(
    { url: '/api/v1/nasub/portal/request-logs', method: 'get', params }
  )
}

// ---- 平台数据看板（首页，缓存数据包） ----

/** 一个小时×模型的消耗切片：分布图的堆叠单元，金额按站点额度单位换算成美元。 */
export interface BoardModelHour {
  hour: number
  model: string
  count: number
  tokens: number
  quota_usd: number
}

/** 一个站点的看板切片：24h 指标卡数字 + 实时 rpm/tpm + 分布序列（小时 24h /
 *  日历天 29 天，周粒度由前端从天序列再聚合）。up=false 的站点是拉取失败的；
 *  stale=true 表示保留的是上一轮旧值。 */
export interface BoardSite {
  pool_id: number
  name: string
  up: boolean
  stale: boolean
  requests: number
  tokens: number
  quota_usd: number
  rpm: number
  tpm: number
  online_accounts: number
  series: BoardModelHour[]
  daily: BoardModelHour[]
}

/** 全平台（在线站点）合计，服务端已算好。 */
export interface BoardTotals {
  requests: number
  tokens: number
  quota_usd: number
  rpm: number
  tpm: number
  online_accounts: number
}

/** worker 维护的缓存数据包；generated_at 是内容版本——只在数据变化时移动。 */
export interface BoardPackage {
  generated_at: number
  window_hours: number
  sites: BoardSite[]
  totals: BoardTotals
}

export interface BoardEnvelope {
  generated_at: number
  unchanged: boolean
  /** 服务端按缓存行心跳判断的写入侧存活状态（时钟以服务端为准，不受客户端时差影响）。 */
  worker_stale: boolean
  /** 供应商视图：sites 只含其渠道所在站点、totals 只算这些站点（方案决策点 D2）。 */
  scoped?: boolean
  /** 供应商视图的站点清单戳：轮询时随 version 一起回传，两者同时相同才 unchanged。 */
  scope?: string
  package: BoardPackage | null
}

/** 读看板缓存包：version/scope 与服务端一致则只回 unchanged（不带载荷）。
 *  scope 仅供应商视图有意义（把信封里的 scope 字段原样回传）。 */
export function getBoard(version?: number, scope?: string) {
  return request<ApiResponse<BoardEnvelope>>({
    url: '/api/v1/nasub/board', method: 'get',
    params: { ...(version ? { version } : {}), ...(scope ? { scope } : {}) }
  })
}

// ---- 播报（「配置与运维 · 播报管理」+ 导航栏播报条）----

/** 一行播报：导航栏下方的播报条按 id 倒序轮播（最新在前），enabled=false 即撤下。 */
export interface BroadcastItem {
  id: number
  title: string
  content: string
  enabled: boolean
  /** unix 秒 */
  createdAt: number
}

/** 播报管理列表（服务端分页，含停用）；keyword 对标题/正文模糊匹配，status 取 enabled / disabled。 */
export function listBroadcasts(params?: { keyword?: string; status?: string; pageIndex?: number; pageSize?: number }) {
  return request<ApiResponse<{ list: BroadcastItem[]; count: number }>>({
    url: '/api/v1/nasub/broadcasts', method: 'get', params
  })
}

/** 生效播报（播报条数据源，登录即可调）：启用的全部，倒序，截前 50 条。 */
export function listActiveBroadcasts() {
  return request<ApiResponse<{ list: BroadcastItem[] }>>({
    url: '/api/v1/nasub/broadcasts/active', method: 'get'
  })
}

/** 发布播报：标题必填（≤64 字），正文可选（≤255 字）；发布即进播报条队首。 */
export function addBroadcast(data: { title: string; content?: string }) {
  return request<ApiResponse<BroadcastItem>>({
    url: '/api/v1/nasub/broadcasts', method: 'post', data
  })
}

/** 修改播报的标题与正文（启停走 setStatus）。 */
export function updateBroadcast(id: number, data: { title: string; content?: string }) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/broadcasts/${id}`, method: 'put', data
  })
}

/** 启停：停用立即从播报条撤下；启用回到倒序队列原位。 */
export function setBroadcastStatus(id: number, enabled: boolean) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/broadcasts/${id}/status`, method: 'post', data: { enabled }
  })
}

/** 删除播报（软删，审计留档）；播报条下一轮取用即不再出现。 */
export function deleteBroadcast(id: number) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/broadcasts/${id}`, method: 'delete'
  })
}
