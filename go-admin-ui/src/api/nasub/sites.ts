/**
 * nasub 站点域 endpoints —— 待对接的 New API 站点登记簿（「配置与运维 ·
 * 站点管理」页）。凭据只写不读：任何接口都不回显，列表里只有 credentialSet。
 */
import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

/** 平台类型：两者都是标准 New API，差别只在凭据形态。 */
export type SitePlatform = 'newapi_token' | 'newapi_login'

/** 一行站点：updatedAt 是 unix 秒；updatedName 是最近修改人（写路径冗余）。 */
export interface SiteItem {
  id: number
  name: string
  baseUrl: string
  platform: SitePlatform
  enabled: boolean
  credentialSet: boolean
  /** unix 秒 */
  updatedAt: number
  updatedName: string
  proxy: string
}

/** 新建/修改表单：凭据按 platform 收敛——token 收 token，login 收 username+password；修改时留空 = 保持原凭据。 */
export interface SiteControl {
  name: string
  baseUrl: string
  platform: SitePlatform
  token?: string
  username?: string
  password?: string
  /** 出口代理（http(s)/socks5(h)，可含账号密码；空 = 直连） */
  proxy?: string
}

/** 站点列表（服务端分页）；name 对站点名称模糊匹配，status 取 enabled / disabled（空 = 全部）。 */
export function listSites(params?: { name?: string; status?: string; pageIndex?: number; pageSize?: number }) {
  return request<ApiResponse<{ list: SiteItem[]; count: number }>>({
    url: '/api/v1/nasub/sites', method: 'get', params
  })
}

/**
 * 新建站点：现场探测凭据，失败拒绝保存；账号密码站点的登录会话随保存
 * 持久化（后续调用复用，不重复登录）。
 */
export function addSite(data: SiteControl) {
  return request<ApiResponse<SiteItem>>({
    url: '/api/v1/nasub/sites', method: 'post', data
  })
}

/** 修改站点：凭据留空保持原值；地址变更需同时提交新凭据；平台类型创建后不可修改。 */
export function updateSite(id: number, data: SiteControl) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/sites/${id}`, method: 'put', data
  })
}

/** 启停：停用立即退出推送目标清单。 */
export function setSiteStatus(id: number, enabled: boolean) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/sites/${id}/status`, method: 'post', data: { enabled }
  })
}

/** 测试连接：走认证链（复用/刷新/登录）后探测读渠道；会话落库复用。 */
export function testSite(id: number) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/sites/${id}/test`, method: 'post'
  })
}

// ---- 推送规则（每站点按渠道分类至多一条；表格按需添加，没添加的不显示）----

/** 规则清单（只含已添加的行，按启用目录 sort,id 排序）。 */
export function listSitePushRules(id: number) {
  return request<ApiResponse<{ list: SitePushRuleItem[] }>>({
    url: `/api/v1/nasub/sites/${id}/push-rules`, method: 'get'
  })
}

/** 模型明细里的一行：逐模型折扣与启停的唯一定义处。enabled = 推送该模型
 * 并按 rate 结算；disabled = 不推送（原「不推模型」由停用开关接管）；不在
 * 明细里的模型按面值正常推送。 */
export interface SiteRuleModelItem {
  model: string
  rate: number
  enabled: boolean
}

/** 一行推送规则：表格按需添加——只显示已添加的行；同站点同分类至多一条。
 * models 是模型明细（rate 0~2，0.1 = 一折，1 = 面值），逐模型折扣与启停的
 * 唯一来源。 */
export interface SitePushRuleItem {
  id: number
  channelType: string
  groupName: string
  split: number
  models: SiteRuleModelItem[]
  enabled: boolean
}

/** 添加一条规则：channelType 须在启用目录内且未添加过（重复后端拒绝）；
 * 启用状态出厂为关闭，「同意推送」走行内开关。 */
export interface SitePushRuleAddItem {
  channelType: string
  groupName: string
  split: number
  models?: SiteRuleModelItem[]
}

/** 修改一条规则的字段（分类落库即定，不在表单里）。 */
export interface SitePushRuleUpdateItem {
  groupName: string
  split: number
  models?: SiteRuleModelItem[]
}

/** 添加一条规则：同分类重复后端显式拒绝。 */
export function addSitePushRule(siteId: number, data: SitePushRuleAddItem) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/sites/${siteId}/push-rules`, method: 'post', data
  })
}

/** 修改一条已添加规则的字段。 */
export function updateSitePushRule(siteId: number, rid: number, data: SitePushRuleUpdateItem) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/sites/${siteId}/push-rules/${rid}`, method: 'put', data
  })
}

/** 启停一个分类的规则：channelType 定位（行须已添加）；
 * 启用 = 同意该渠道分类向此站点推送，立即生效。 */
export function setSitePushRuleStatus(siteId: number, channelType: string, enabled: boolean) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/sites/${siteId}/push-rules/status`, method: 'post', data: { channelType, enabled }
  })
}

/** 站点上游分组：每次经站点凭据实时拉取。 */
export function listSiteGroups(id: number) {
  return request<ApiResponse<{ groups: string[] }>>({
    url: `/api/v1/nasub/sites/${id}/groups`, method: 'get'
  })
}
