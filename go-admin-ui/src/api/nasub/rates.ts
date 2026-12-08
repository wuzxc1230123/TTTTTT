/**
 * <域> endpoints —— 从 api/nasub/index.ts 按域拆出（barrel 保持原导入路径）。
 */
import request from '@/utils/request'
import type { ApiResponse, PageResult } from '@/types/api'

// ---- 折扣申请（特殊折扣：按渠道分组申请，管理员审批） ----

/** 折扣申请的一行（admin 全量列表与 portal「我的申请」共用）。 */
export interface RateApplyView {
  id: number
  /** 申请的渠道分组 id（折扣与「渠道分组」挂钩）。 */
  channelGroupId: number
  /** 分组名（分组已删时为空，展示兜底 #id）。 */
  groupName: string
  /** 分组的渠道类型（new-api 渠道号，展示标签用）。 */
  channelType: number
  ownerUserId: number
  username: string
  nickName: string
  /** 申请折扣。 */
  rate: number
  /** 该 (申请人, 分组) 当前的生效折扣（自己最新通过的申请 > 总代家族折扣 > 分组折扣 > 1）。 */
  effectiveRate: number
  reason: string
  /** 1 待审批 / 2 已通过 / 3 已驳回 / 4 已作废。 */
  status: number
  /** 行的来路：1 供应商申请 / 2 管理员直调。 */
  source?: number
  /** 审批/作废备注：驳回理由、分组调价作废、管理员撤销。 */
  reviewNote?: string
  reviewedByName: string
  createdAt: number
  reviewedAt?: number
}

// ---- 折扣申请（特殊折扣：按渠道分组申请，管理员审批） ----

/** 折扣申请列表（后台全量）：状态/分组/账号筛选。 */
export function listRateApplies(params?: {
  status?: number; username?: string; group_id?: number; pageIndex?: number; pageSize?: number
}) {
  return request<ApiResponse<PageResult<RateApplyView>>>({ url: '/api/v1/nasub/rate-applies', method: 'get', params })
}

/** 审批：action = approve | reject；note 为审批备注（驳回理由）。 */
export function reviewRateApply(id: number, action: 'approve' | 'reject', note?: string) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/rate-applies/${id}/review`, method: 'post',
    data: { action, note: note || undefined }
  })
}

/** 折扣弹窗的一行（供应商管理页）：一个启用分组在该用户身上的折扣全景。
 *  rate 是当前实际计价的生效折扣（自己最新通过的申请 > 总代家族折扣 >
 *  分组折扣 > 1，与账单同规则）；source 标明来路——0 按分组价 / 1 供应
 *  商申请 / 2 管理员设定 / 3 总代家族（此时「恢复分组价」动不了这条折扣，
 *  要在总代身上操作）。 */
export interface UserRateGroupRow {
  groupId: number
  groupName: string
  /** 分组的渠道类型（new-api 渠道号，展示标签用）。 */
  channelType: number
  /** 分组折扣（渠道分组页配置）。 */
  refRate: number
  /** 当前生效折扣。 */
  rate: number
  /** 0 分组价 / 1 供应商申请 / 2 管理员设定 / 3 总代家族。 */
  source: number
  pending: boolean
  /** 该用户待审批申请的折扣（最新一条；pending 时有效）。 */
  pendingRate?: number
  /** 最新通过行（自己名下）的说明与时间，给操作者留上下文。 */
  applyReason?: string
  applyAt?: number
}

/** 用户折扣视图分页查询参数：groupId 收窄到单个启用分组（缺省 = 全部）。 */
export interface UserRatesQuery {
  pageIndex?: number
  pageSize?: number
  groupId?: number
}

/** 用户折扣视图：启用分组一行一条，服务端分页（管理员按用户查看）。 */
export function getUserRates(id: number, params?: UserRatesQuery) {
  return request<ApiResponse<{ list: UserRateGroupRow[]; count: number; pageIndex: number; pageSize: number }>>({
    url: `/api/v1/nasub/users/${id}/rates`, method: 'get', params
  })
}

/** 设定用户折扣（管理员直调）：落一条已通过记录，自下一张账单起生效。 */
export function setUserRate(id: number, data: { groupId: number; rate: number; note?: string }) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/users/${id}/rates`, method: 'put', data })
}

/** 恢复用户分组价：作废该 (用户,分组) 全部已通过记录，回落分组折扣。 */
export function resetUserRate(id: number, groupId: number) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/users/${id}/rates/${groupId}`, method: 'delete' })
}

/** 折扣信息的一行（工作台）：名下启用中渠道（经模板绑定）挂着的启用分组。
 *  rate 是当前实际计价的生效折扣（自己的最新通过申请 > 总代家族折扣 >
 *  分组折扣，与账单同规则）；无特殊折扣时 rate = refRate。pending：该分组
 *  还有待审批的申请——通过前账单仍按 rate 走，pendingRate 是那条申请的
 *  折扣（最新一条），展示在待审批标记旁。 */
export interface RateGroupRow {
  groupId: number
  groupName: string
  /** 分组的渠道类型（new-api 渠道号，展示标签用）。 */
  channelType: number
  /** 分组折扣（渠道分组页配置）。 */
  refRate: number
  /** 当前生效折扣。 */
  rate: number
  pending: boolean
  /** 待审批申请的折扣（最新一条；pending 时有效）。 */
  pendingRate?: number
}

/** 启用分组的折扣信息（工作台）：名下渠道绑定的启用分组一行一条，全量返回。 */
export function listOwnRateGroups(params?: { pageIndex?: number; pageSize?: number }) {
  return request<ApiResponse<PageResult<RateGroupRow>>>({ url: '/api/v1/nasub/portal/rate-applies/groups', method: 'get', params })
}

/** 我的折扣申请（工作台）：每行带该分组当前的生效折扣；状态/分组筛选。 */
export function listOwnRateApplies(params?: { status?: number; group_id?: number; pageIndex?: number; pageSize?: number }) {
  return request<ApiResponse<PageResult<RateApplyView>>>({ url: '/api/v1/nasub/portal/rate-applies', method: 'get', params })
}

/** 发起折扣申请：分组须启用中且名下有渠道（经模板）绑定；同分组再次提交时自动作废旧的待审批申请。 */
export function createRateApply(data: { channelGroupId: number; rate: number; reason?: string }) {
  return request<ApiResponse<{ id: number; voided?: number }>>({ url: '/api/v1/nasub/portal/rate-applies', method: 'post', data })
}
