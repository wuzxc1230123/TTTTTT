/**
 * nasub 子供应商域 endpoints —— 子供应商：固定挂默认「子供应商」角色的
 * 后台登录账号。凭据（密码哈希）永不回显。两个门两套口径：管理端
 * （/nasub/sub-suppliers 的三枚）全量——**所有人的**子供应商（谁建的都
 * 列，creatorUsername 标归属），编辑/启停同样覆盖全量；工作台（portal
 * 前缀的四枚）自建——清单只含自己创建的（父子链接 = create_by），创建的
 * 唯一入口也在这边——供应商自服务发展名下子供应商，折扣分组继承创建者，
 * 结算仍各账各结。
 */
import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

/** 一行子供应商：enabled 是 status("2"/"1") 的布尔投影；roleName 服务端解析（恒为「子供应商」）；
 *  creatorUsername 是 create_by 指向的创建者用户名（管理端全量清单的归属列；建行人已删或 create_by 缺行为空串）。 */
export interface SubSupplierItem {
  id: number
  username: string
  nickName: string
  roleId: number
  roleName: string
  creatorUsername: string
  enabled: boolean
  /** unix 秒 */
  createdAt: number
}

/** 编辑表单：昵称随时可改；密码留空 = 不修改。用户名与角色不可改。 */
export interface SubSupplierUpdate {
  nickName?: string
  password?: string
}

/** 创建表单（工作台）：用户名/密码必填，昵称可选；角色固定、折扣分组继承创建者。 */
export interface SubSupplierCreate {
  username: string
  nickName?: string
  password: string
}

// ---- 管理端（「配置与运维 · 子供应商管理」页）：全量口径的运维动作 ----

/** 子供应商列表（服务端分页，**所有人的**子供应商——不看创建者，只认子供应商角色；
 *  keyword 对用户名/昵称模糊匹配，status 取 2（启用）/ 1（停用）。 */
export function listSubSuppliers(params?: { keyword?: string; status?: string; createdFrom?: string; createdTo?: string; pageIndex?: number; pageSize?: number }) {
  return request<ApiResponse<{ list: SubSupplierItem[]; count: number }>>({
    url: '/api/v1/nasub/sub-suppliers', method: 'get', params
  })
}

/** 编辑子供应商（不限创建者）：昵称与密码（留空不改）。 */
export function updateSubSupplier(id: number, data: SubSupplierUpdate) {
  return request<ApiResponse<SubSupplierItem>>({
    url: `/api/v1/nasub/sub-suppliers/${id}`, method: 'put', data
  })
}

/** 启停（不限创建者）：停用后登录链直接拒登（旧 JWT 由后端守卫挡住）。 */
export function setSubSupplierStatus(id: number, enabled: boolean) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/sub-suppliers/${id}/status`, method: 'post', data: { enabled }
  })
}

// ---- 工作台（「渠道 · 子供应商」页）：供应商自服务（自建口径） ----
// 与管理端分属两套 handler：这组范围硬限 create_by = 当前调用者，挂工作台
// 守卫，casbin 只授「供应商」角色。

/** 我的子供应商列表：范围 = 当前供应商创建且挂子供应商角色的账号；createdFrom/createdTo
 *  是创建时间窗（unix 秒字符串，datetimerange 闭区间——后端 to 端 +1s 补足毫秒）。 */
export function listPortalSubSuppliers(params?: { keyword?: string; status?: string; createdFrom?: string; createdTo?: string; pageIndex?: number; pageSize?: number }) {
  return request<ApiResponse<{ list: SubSupplierItem[]; count: number }>>({
    url: '/api/v1/nasub/portal/sub-suppliers', method: 'get', params
  })
}

/** 创建子供应商：账号固定挂「子供应商」角色、折扣分组继承创建者；回执是新建的行。 */
export function createPortalSubSupplier(data: SubSupplierCreate) {
  return request<ApiResponse<SubSupplierItem>>({
    url: '/api/v1/nasub/portal/sub-suppliers', method: 'post', data
  })
}

/** 编辑我的子供应商：昵称与密码（留空不改）；仅限自己创建的。 */
export function updatePortalSubSupplier(id: number, data: SubSupplierUpdate) {
  return request<ApiResponse<SubSupplierItem>>({
    url: `/api/v1/nasub/portal/sub-suppliers/${id}`, method: 'put', data
  })
}

/** 启停我的子供应商：停用即登录链拒登（旧 JWT 由 ActiveGuard 挡住）；仅限自己创建的。 */
export function setPortalSubSupplierStatus(id: number, enabled: boolean) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/portal/sub-suppliers/${id}/status`, method: 'post', data: { enabled }
  })
}
