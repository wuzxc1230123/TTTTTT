/**
 * <域> endpoints —— 从 api/nasub/index.ts 按域拆出（barrel 保持原导入路径）。
 */
import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

// ---- 站点 ----

export interface PoolDialect {
  id: string
  label: string
  note: string
  /** 该类型站点的模板可选渠道类型（后端方言注册表下发，站点类型决定模板方式） */
  channel_types: number[]
}

export interface PoolView {
  id: number
  name: string
  base_url: string
  dialect: string
  accept_new: boolean
  quota_per_unit: number
  version: number
  pat_set: boolean
  /** 凭据为 登录用户名:密码（渠道禁用/删除受远端平台管控）。 */
  login_mode?: boolean
  reason?: string
}

export interface PoolControl {
  name: string
  accept_new?: boolean
  base_url: string
  pat: string
  dialect?: string
  confirm_address_change?: boolean
}

export interface PoolTestStep {
  name: string
  ok: boolean
  message?: string
}

export function listPoolDialects() {
  return request<ApiResponse<PoolDialect[]>>({ url: '/api/v1/nasub/pool-dialects', method: 'get' })
}

export function listPools(params?: { name?: string; all?: string; pageIndex?: number; pageSize?: number }) {
  return request<ApiResponse<{ list: PoolView[]; count: number }>>({ url: '/api/v1/nasub/pools', method: 'get', params })
}

export function getPool(id: number) {
  return request<ApiResponse<PoolView>>({ url: '/api/v1/nasub/pools/' + id, method: 'get' })
}

export function addPool(data: PoolControl) {
  return request<ApiResponse<{ id: number }>>({
    url: '/api/v1/nasub/pools', method: 'post', data
  })
}

export function updatePool(id: number, data: PoolControl) {
  return request<ApiResponse<unknown>>({
    url: '/api/v1/nasub/pools/' + id, method: 'put', data
  })
}

export function testPool(data: PoolControl & { id: number }) {
  return request<ApiResponse<{ ok: boolean; steps: PoolTestStep[] }>>({
    url: '/api/v1/nasub/pools/test', method: 'post', data
  })
}

/** 站点下拉项（pool-names 接口）：id/name 即选择器所需，enabled 供提示。 */
export interface PoolName {
  id: number
  name: string
  accept_new: boolean
  enabled?: boolean
}

export function listPoolNames() {
  return request<ApiResponse<PoolName[]>>(
    { url: '/api/v1/nasub/pool-names', method: 'get' }
  )
}

// ---- 代理池（供货管理：出口代理集中管理 + 后台心跳保状态） ----

/** 代理池一行：协议 http/https/socks5/socks5h（与出口代理机制同规则）。
 *  凭据不回显——hasAuth 只标记有无；status 由后台心跳维护（0 未检测 /
 *  1 可用 / 2 不可用），页面只读，lastCheckAt 为 0 表示从未检测。 */
export interface ProxyPoolItem {
  id: number
  label: string
  scheme: string
  host: string
  hasAuth: boolean
  status: number
  latencyMs: number
  failCount: number
  lastCheckAt: number
  lastError: string
  createBy: number
  createdAt: number
}

/** 批量入库的一条代理：前端把「备注输入框 + 多行地址」解析成结构（备注
 *  对整批复用），后端再校验并按 host:port 去重。 */
export interface ProxyPoolAddItem {
  label?: string
  url: string
}

/** 入库结果：added 条落库；skipped 逐条带原因（格式非法 / 本批重复 / 已在池中）。 */
export interface ProxyPoolAddResult {
  added: number
  skipped: { url: string; reason: string }[]
}

/** 代理池列表（服务端分页）；status 过滤取 alive / dead / unknown。 */
export function listProxyPool(params?: Record<string, unknown>) {
  return request<ApiResponse<{ list: ProxyPoolItem[]; count: number; pageIndex?: number; pageSize?: number }>>({
    url: '/api/v1/nasub/proxy-pool', method: 'get', params
  })
}

/** 批量入库：逐条校验 + 去重，成功后服务端唤醒心跳立即探测。 */
export function addProxyPool(items: ProxyPoolAddItem[]) {
  return request<ApiResponse<ProxyPoolAddResult>>({
    url: '/api/v1/nasub/proxy-pool', method: 'post',
    data: { items }
  })
}

/** 删除一条代理（硬删，审计留档）。引用它的渠道立即迁到池内可用代理
 *  （删除即更换，与心跳判死同一机制），返回迁移条数；池内没有可用替补
 *  时引用渠道的代理重置为空（改为直连），返回清空条数。 */
export function deleteProxyPool(id: number) {
  return request<ApiResponse<{ migrated: number; cleared: number }>>({
    url: `/api/v1/nasub/proxy-pool/${id}`, method: 'delete'
  })
}
