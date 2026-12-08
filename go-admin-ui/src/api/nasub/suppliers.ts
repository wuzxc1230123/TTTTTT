/**
 * 供应商/子供应商账号 endpoints —— 从 api/nasub/index.ts 按域拆出。
 */
import axios from 'axios'

import request from '@/utils/request'
import { useUserStore } from '@/stores/user'
import { getToken } from '@/utils/auth'
import type { ApiResponse, PageResult } from '@/types/api'

// ---- 供应商 ----

export interface SupplierView {
  userId: number
  username: string
  nickName: string
  status: string
  createBy: number
  /** 供应商类型：1 供应商 / 2 总代 / 3 子供应商（0/缺省按供应商读）。 */
  level: number
  madeAt: number
  /** 名下渠道数（含软删）；总代行 = 家族合计（自己+子供应商）。 */
  channels: number
  /** 总消耗（美元）= 名下渠道用量读数合计×额度单价（含软删，对账单「全周期已用」同源）；总代行 = 家族合计。 */
  usedUsd: number
}

/** Supplier list, server-paged; username and nickname match fuzzily, level 1/2/3 filters the tier. */
export function listSuppliers(params?: Record<string, unknown>) {
  return request<ApiResponse<PageResult<SupplierView>>>({ url: '/api/v1/nasub/users', method: 'get', params })
}

/** Creates the account and marks it a supplier in one step (workspace role);
 *  level 1 供应商 / 2 总代，子供应商由总代在工作台创建。 */
export function createSupplier(data: { username: string; password: string; nickName: string; level?: number }) {
  return request<ApiResponse<{ id: number }>>({ url: '/api/v1/nasub/users', method: 'post', data })
}

/** 修改供应商账号：昵称必填；密码空 = 不改；level 0 = 不变、1↔2 可互转
 *  （联动工作台角色），3 子供应商的类型不可改。 */
export function updateSupplier(id: number, data: { nickName: string; password?: string; level?: number }) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/users/${id}`, method: 'put', data })
}

/** 子供应商列表（总代工作台）：名下（create_by 链）level=3 的子供应商，
 *  渠道数/已用/已结/待结按总代的结账水位（与总代结算弹窗同口径）。 */
export function listSubSuppliers(params?: Record<string, unknown>) {
  return request<ApiResponse<PageResult<SupplierView>>>({ url: '/api/v1/nasub/portal/subs', method: 'get', params })
}

/** 总代创建子供应商：建号（工作台角色，归属本总代）+ level=3 档案，一步完成。 */
export function createSubSupplier(data: { username: string; password: string; nickName: string }) {
  return request<ApiResponse<{ id: number }>>({ url: '/api/v1/nasub/portal/subs', method: 'post', data })
}

/** 总代修改自己的子供应商：昵称必填，密码空 = 不改；类型不可改。 */
export function updateSubSupplier(id: number, data: { nickName: string; password?: string }) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/portal/subs/${id}`, method: 'put', data })
}

/** 供应商账号启停（管理面）：翻 sys_user.status——框架登录按 status='2' 过滤，
 *  停用即登录被拒；已签发的旧 JWT 由后端工作台路由的 ActiveGuard 拦下。 */
export function setSupplierStatus(id: number, enabled: boolean) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/users/${id}/status`, method: 'post', data: { enabled }})
}

/** 总代启停自己的子供应商（工作台面）；停用即登录被拒。 */
export function setSubSupplierStatus(id: number, enabled: boolean) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/portal/subs/${id}/status`, method: 'post', data: { enabled }})
}

/**
 * Download one supplier's period statement as CSV: the route sits behind the
 * JWT middleware, and window.open cannot carry the Authorization header, so
 * this fetches with the same header the shared client sends and hands back
 * the blob for the caller to save.
 */
export async function downloadStatement(id: number, params: { start: number; end: number }): Promise<Blob> {
  const headers: Record<string, string> = {}
  if (useUserStore().token) {
    headers.Authorization = 'Bearer ' + getToken()
  }
  const res = await axios.get(process.env.VUE_APP_BASE_API + `/api/v1/nasub/users/${id}/statement`, {
    params, responseType: 'blob', headers
  })
  const blob = res.data as Blob
  if (blob.type && !blob.type.includes('csv')) {
    const text = await blob.text()
    let msg = text
    try {
      msg = (JSON.parse(text) as { msg?: string }).msg || text
    } catch {
      // not a JSON envelope; the raw text is the message
    }
    throw new Error(msg)
  }
  return blob
}
