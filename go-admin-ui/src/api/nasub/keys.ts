/**
 * nasub 上传密钥 endpoints（供应商工作台「渠道 · 上传密钥」页）。一次
 * 提交 = 标签（可空自动生成）+ 密钥文本；服务端按「启用站点 × 启用规则
 * × 可推模型」展开渠道任务异步推送，回执只说计划，不等于已建成。分类
 * 候选走 /upload-options、筛选全量分类目录走 /channel-type-options（都是
 * 工作台自己的门——channel-types 是管理面，SupplierGuard 挡供应商）。
 */
import request from '@/utils/request'
import type { ApiResponse, PageResult } from '@/types/api'

/** 上号选项：一个接得了单的分类（启用站点 × 启用规则 × 有可推模型 × 有
 * 类型码）。groups/models 是命中并集（分组胶囊与模型范围的候选源）；typeCode
 * 给前端出该分类的密钥模板口径（占位/格式/校验）。 */
export interface SupplyKeyUploadOption {
  value: string
  name: string
  typeCode: number
  groups?: string[]
  models?: string[]
}

/** 上号选项（上传页分类候选）：只回接得了单的分类，不是管理目录。 */
export function listSupplyKeyOptions() {
  return request<ApiResponse<SupplyKeyUploadOption[]>>({
    url: '/api/v1/nasub/upload-options', method: 'get'
  })
}

/** 全量分类目录的一行（管理目录 ChannelTypeView 的工作台投影）。 */
export interface ChannelTypeCatalogItem {
  id: number
  value: string
  name: string
  sort: number
  enabled: boolean
  typeCode: number
}

/** 全量分类目录（工作台「密钥管理」页分类筛选候选）：启用 + 停用全出，
 * 按 sort,id 排序——不是 /upload-options 那张上号白名单，筛选看的是历史
 * 提交，分类退场也要能筛。工作台自己的门（/channel-types 是管理面，
 * SupplierGuard 挡供应商），后端与管理面 List 同一处理器。 */
export function listChannelTypeCatalog() {
  return request<ApiResponse<ChannelTypeCatalogItem[]>>({
    url: '/api/v1/nasub/channel-type-options', method: 'get'
  })
}

/** 回执里一个命中的站点规则：keys 把密钥将按 split 聚批建渠道。 */
export interface SupplyKeyMatch {
  siteId: number
  siteName: string
  group: string
  split: number
  models: number
  keys: number
}

/** 回执里一个被排除的站点（规则未启用 / 无可推模型）。 */
export interface SupplyKeySkip {
  siteId: number
  siteName: string
  reason: string
}

export interface SupplyKeyCreateResult {
  label: string
  replayed: boolean
  keyCount: number
  tasks: number
  matches: SupplyKeyMatch[]
  skipped: SupplyKeySkip[]
}

/** 上传表单：mode single 整段一把（多行 JSON 凭据除外），batch 逐行拆；
 * tpm/rpm 是速率保护上限（0 = 不限，随渠道 setting 冻结下发）；region 是
 * 部署地区（仅 Vertex 分类：纯区域字符串或 {"default":...,"模型":"区域"}
 * JSON，随渠道 other 冻结下发）。 */
export interface SupplyKeyCreatePayload {
  channelType: string
  label: string
  mode: 'single' | 'batch'
  key: string
  requestId: string
  group?: string
  models?: string[]
  tpm?: number
  rpm?: number
  region?: string
  remark?: string
}

/** 上传密钥。推送是异步的，端点即时返回受理回执（不再等站点建渠道，
 * 超时按普通请求口径即可）。 */
export function uploadKeys(data: SupplyKeyCreatePayload) {
  return request<ApiResponse<SupplyKeyCreateResult>>({
    url: '/api/v1/nasub/keys', method: 'post', data
  })
}

/** 一行提交（按 submitId 聚合）：tasks 是渠道任务总数，pending/created/
 * failed 是推进计数（现查现算）；logCount/used* 是同步抄回的用量聚合。 */
export interface SupplyKeyItem {
  keysMasked?: string[]
  pushModels?: string[]
  submitId: string
  label: string
  channelType: string
  keyCount: number
  tasks: number
  pending: number
  created: number
  failed: number
  /** unix 秒 */
  createdAt: number
  /** 换钥时间（0 = 未换过） */
  keyUpdatedAt: number
  /** 最后更新时间（密钥行与渠道子表行取大，unix 秒；0 = 未动过） */
  updatedAt: number
  /** 1 启用 / 2 停用（同批共享） */
  status: number
  /** 本批密钥主表行 id（生命周期操作定位） */
  keyIds: number[]
  logCount: number
  usedPromptTokens: number
  usedCompletionTokens: number
  /** 站点原始配额合计 */
  usedQuota: number
  /** 名下渠道消耗汇总（美元，日志口径、与结算账单同源）：请求日志按站点
   * 折美元合计，60 秒同步一轮；聚批渠道的用量在日志里按渠道归属，不按行
   * 重复累计；日志保留 30 天，口径即近 30 天 */
  channelUsedUsd: number
  /** 提交者用户 id（工作台恒为调用者家族，后台全库） */
  ownerUserId: number
  /** 提交人用户名（用户已删给 u<id>） */
  ownerName: string
}

/** 我的密钥清单（服务端分页）：label 模糊、channelType 精确；默认只查
 *  自己的提交，family=true 放开到家族（自己+名下子供应商——子供应商管理
 *  弹窗用），owner/ownerName 在家族内收窄；start/end 时间范围（unix 秒，
 *  左闭右开，批次最后更新时间=密钥行与渠道子表行取大）。 */
export function listSupplyKeys(params: {
  pageIndex?: number
  pageSize?: number
  channelType?: string
  label?: string
  owner?: number
  ownerName?: string
  family?: boolean
  status?: number
  timeDesc?: boolean
  start?: number
  end?: number
}) {
  return request<ApiResponse<PageResult<SupplyKeyItem>>>({
    url: '/api/v1/nasub/keys', method: 'get', params
  })
}

/** 家族成员：自己排首位，其后名下子供应商。「请求日志」「密钥管理」两页
 *  的提交人筛选项由它供给（子供应商的家族只有自己，页面按此隐藏筛选项）。 */
export interface FamilyMember {
  userId: number
  username: string
  /** 1 供应商 / 3 子供应商 */
  level: number
}

/** 我的家族成员清单（提交人筛选项）。 */
export function listPortalFamily() {
  return request<ApiResponse<FamilyMember[]>>({
    url: '/api/v1/nasub/portal/family', method: 'get'
  })
}

/** 渠道子表状态：removed = 已从站点撤下（行保留供日志归属）。 */
export type SupplyKeyChannelState = 'pending' | 'pushing' | 'created' | 'failed' | 'removed'

/** 一行渠道子表（一个密钥任务在一个站点上的现状）。cachedStatus 是站点
 * 侧现状快照（0 未知/1 启用/2 手动禁用/3 自动禁用），remoteDeleted =
 * 站点侧已删除——本地意图与站点现状不一致即页面点名。 */
export interface SupplyKeyChannelItem {
  id: number
  supplyKeyId: number
  siteId: number
  siteName: string
  state: SupplyKeyChannelState
  groupName: string
  /** 冻结名单的模型个数 */
  models: number
  /** 冻结名单的模型名（模型测试弹窗的清单源） */
  modelNames?: string[]
  split: number
  newapiChannelId: number | null
  channelName: string
  attempts: number
  lastError: string
  /** unix 秒 */
  updatedAt: number

  /** 本行密钥的脱敏展示（首 4 + **** + 尾 4；解不开为空串） */
  keyMasked: string
  /** 请求成败计数（日志口径，30 天保留期即窗口）：成功数消费日志、失败
   * 数错误日志；聚批渠道的行与同伴行同值 */
  reqSuccess: number
  reqFailed: number
  /** 成功率百分数 0~100（两计数都为 0 时为 0，页面按总数显示 —） */
  successRate: number

  wantStatus: number
  statusDirty: boolean
  /** 已摘出站点钥串（聚批渠道的逐钥停用） */
  excluded: boolean
  keysDirty: boolean
  configDirty: boolean
  cachedStatus: number
  cachedUsedQuota: number
  stateReadStatus: 'healthy' | 'idle' | 'deep_idle' | 'problem' | 'moribund' | 'dead'
  /** 该站点渠道的消耗折美元（日志口径：请求日志按 (站点, 渠道) 聚合，180
   * 秒同步一轮、与结算账单同源）；聚批渠道共享同一站点渠道，行上的数是
   * 整渠道的消耗；日志保留 30 天，口径即近 30 天 */
  usedUsd: number
  remoteDeleted: boolean
}

/** 一次提交的渠道任务明细（服务端分页）：state 过滤，空 = 全部。 */
export function listKeyChannels(submitId: string, params: {
  pageIndex?: number
  pageSize?: number
  state?: string
}) {
  return request<ApiResponse<PageResult<SupplyKeyChannelItem>>>({
    url: `/api/v1/nasub/keys/${submitId}/channels`, method: 'get', params
  })
}

/** 一行请求日志（一次成功请求的用量）：quota 是站点原始整数，quotaUsd
 * 按站点的换算单位折算（未取过按 new-api 默认 500000）；聚批（split>1）
 * 渠道的用量整批记在批次首行。 */
export interface SupplyKeyLogItem {
  siteName: string
  modelName: string
  promptTokens: number
  completionTokens: number
  quota: number
  quotaUsd: number
  useTime: number
  /** 站点请求时间（unix 秒） */
  createdAt: number
}

/** 一次提交的请求日志（服务端分页，最新在前）：modelName 精确过滤，
 * siteId 站点过滤。 */
export function listKeyLogs(submitId: string, params: {
  pageIndex?: number
  pageSize?: number
  modelName?: string
  siteId?: number
}) {
  return request<ApiResponse<PageResult<SupplyKeyLogItem>>>({
    url: `/api/v1/nasub/keys/${submitId}/logs`, method: 'get', params
  })
}

/** 密钥/渠道启停的同步结果：落完意图当场下发站点的成败与原因（未同步
 * 到的站由对账轮按退避续推，意图不丢）。 */
export interface KeyStatusResult {
  /** true = 全部站点已当场收到（脏标清、快照同步） */
  synced: boolean
  /** 未同步到的站点原因（站点繁忙/停用/同步失败，多站分号分隔） */
  message: string
}

/** 密钥停用/启用：意图落库后当场下发各站点（聚批逐钥摘出/接回、独占
 * 渠道渠道级 SetStatus）；某站失败退回异步续推。 */
export function setKeyStatus(id: number, enabled: boolean) {
  return request<ApiResponse<KeyStatusResult>>({
    url: '/api/v1/nasub/keys/status', method: 'post', data: { id, enabled }
  })
}

/** 换钥：本地重封新钥，对账轮下发站点 SetKey（聚批渠道整串重写）。 */
export function changeKeyContent(id: number, key: string) {
  return request<ApiResponse<unknown>>({
    url: '/api/v1/nasub/keys/content', method: 'put', data: { id, key }
  })
}

/** 渠道测试：对一个渠道子行跑 new-api 的渠道测试（失败是结果不是错误）；
 * model 空 = 站点自选测试模型，指定则测指定模型（模型测试弹窗逐模型调用）。 */
export function testKeyChannel(channelRowId: number, model?: string) {
  return request<ApiResponse<{ ok: boolean; msg: string; seconds: number }>>({
    url: '/api/v1/nasub/keys/channel-test', method: 'post', data: { channelRowId, model: model || undefined }
  })
}

/** 一轮提交级测试的快照：start 立即回骨架（done=false 无结论，target 随骨
 * 架即给），status 轮询到 done=true 出成败——ok=false 时 msg 是失败原因
 * （站点理由或传输错）；seconds 是站点报回的耗时（done 前恒 0）。 */
export interface SubmitTestReport {
  testId: string
  submitId: string
  target: string
  done: boolean
  ok: boolean
  msg: string
  seconds: number
}

/** 发起提交级渠道测试（异步两段式）：后台挑该提交已建成渠道中冻结模型
 * 名单最多的一行测一次（站点自选模型），立即回任务号；测试在后台跑。 */
export function startKeySubmitTest(submitId: string) {
  return request<ApiResponse<SubmitTestReport>>({
    url: '/api/v1/nasub/keys/channel-test/start', method: 'post', data: { submitId }
  })
}

/** 轮询提交级渠道测试结果（2s 一拍；任务不存在/过期会报错）。 */
export function pollKeySubmitTest(submitId: string, testId: string) {
  return request<ApiResponse<SubmitTestReport>>({
    url: '/api/v1/nasub/keys/channel-test/status', method: 'get', params: { submitId, testId }
  })
}
