/**
 * nasub 播报域 endpoints —— 从 api/nasub/index.ts 按域拆出（barrel 保持原
 * 导入路径）。nasub 收缩后本文件只剩播报一组。
 */
import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

// ---- 播报（「配置与运维 · 播报管理」+ 每日播报弹窗）----

/** 一行播报：每日弹窗按 id 倒序取用（最新在前），enabled=false 即撤下。 */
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

/** 生效播报（弹窗数据源，登录即可调）：启用的全部，倒序，截前 50 条。 */
export function listActiveBroadcasts() {
  return request<ApiResponse<{ list: BroadcastItem[] }>>({
    url: '/api/v1/nasub/broadcasts/active', method: 'get'
  })
}

/** 发布播报：标题必填（≤64 字），正文可选（≤255 字）；发布即进弹窗队列。 */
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

/** 启停：停用立即从弹窗撤下；启用回到倒序队列原位。 */
export function setBroadcastStatus(id: number, enabled: boolean) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/broadcasts/${id}/status`, method: 'post', data: { enabled }
  })
}
