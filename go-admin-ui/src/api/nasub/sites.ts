/**
 * nasub 站点域 endpoints —— 待对接的 New API 站点登记簿（「配置与运维 ·
 * 站点管理」页）。凭据只写不读：任何接口都不回显，列表里只有 credentialSet。
 */
import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

/** 平台类型：两者都是标准 New API，差别只在凭据形态。 */
export type SitePlatform = 'newapi_token' | 'newapi_login'

/** 可选模块 API 的稳定键（与探测能力组同字面）：勾了的模块一定探测、运行时才调用；
 * 必要模块（status/auth/pushWrite）不在此列，始终可用不进勾选框。 */
export type SiteModule = 'logRead' | 'stateRead' | 'board' | 'catalog'

/** 结算方式：log = 按同步日志明细 × 折扣链逐模型出账（现行）；
 * quota_daily = 每日额度差值——结算消耗 = 今天收盘 − 昨天收盘，折扣按
 * 规则模型解析后的最大值，明细一行 = 最大折扣的模型。建站选定后不可改。 */
export type SiteSettleMode = 'log' | 'quota_daily'

/** 一行站点：updatedAt 是 unix 秒；updatedName 是最近修改人（写路径冗余）。 */
export interface SiteItem {
  id: number
  name: string
  baseUrl: string
  platform: SitePlatform
  enabled: boolean
  credentialSet: boolean
  settleMode: SiteSettleMode
  /** 启用的可选模块键（展示用；空数组 = 后端视为全开） */
  modules: SiteModule[]
  /** unix 秒 */
  updatedAt: number
  updatedName: string
}

/** 新建/修改表单：凭据按 platform 收敛——token 收 token，login 收 username+password；修改时留空 = 保持原凭据。
 * settleMode 建站选定后不可改（修改带不同值后端拒绝）；modules 不传（undefined）= 保持原值，传空数组 = 全开。 */
export interface SiteControl {
  name: string
  baseUrl: string
  platform: SitePlatform
  token?: string
  username?: string
  password?: string
  settleMode?: SiteSettleMode
  modules?: SiteModule[]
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

/** 修改站点：凭据留空保持原值；地址或平台类型变更需同时提交新凭据（类型切换按新形态探测，地址不变则站点侧缓存/游标/归属保留）。 */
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

/** 一行探测结果：key 是稳定接口键（前端映射文案）；group 是所属降级组；
 * detail 是后端摘要（成功 = 计数/版本等事实，失败 = 固定文案）。warn =
 * 缺席可降级或备胎接管的行；skipped = 认证未过或无可探对象未执行；
 * pending = 异步探测还没轮到（骨架行）。 */
export interface SiteProbeRow {
  key:
    | 'status' | 'auth' | 'channels' | 'channelDetail' | 'channelSearch' | 'groups'
    | 'models' | 'logs' | 'logExport' | 'logStat' | 'quotaData'
    | 'pushCreate' | 'pushFind' | 'pushUpdate' | 'pushCleanup'
  group:
    | 'status' | 'auth' | 'logRead' | 'catalog' | 'stateRead' | 'board' | 'pushWrite'
  ok: boolean
  warn: boolean
  skipped: boolean
  pending: boolean
  detail: string
  /** 毫秒 */
  ms: number
}

/** 降级组裁决：pass 全绿 / degrade 主挂备胎接住 / fail 全组不可用（报错）
 * / skip 认证未过整组未执行。 */
export interface SiteProbeGroup {
  key: 'status' | 'auth' | 'logRead' | 'catalog' | 'stateRead' | 'board' | 'pushWrite'
  verdict: 'pass' | 'degrade' | 'fail' | 'skip'
  detail: string
}

/**
 * 异步全接口探测两段式（探测动辄十几秒，页面不等）：
 * start 发起后台探测，立即返回任务号 + 全 pending 骨架报告；
 * poll 取当前快照（rows 渐进填充），done=true 时 groups 给组裁决。
 */
export function startSiteTest(id: number) {
  return request<ApiResponse<{ probeId: string; list: SiteProbeRow[]; groups: SiteProbeGroup[] }>>({
    url: `/api/v1/nasub/sites/${id}/test`, method: 'post'
  })
}

export function pollSiteTest(id: number, probeId: string) {
  return request<ApiResponse<{ done: boolean; list: SiteProbeRow[]; groups: SiteProbeGroup[] }>>({
    url: `/api/v1/nasub/sites/${id}/test/status`, method: 'get', params: { probeId }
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
