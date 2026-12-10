/**
 * nasub 供应商域 endpoints —— 供应商（管理员创建的后台登录账号，固定挂
 * 默认「供应商」角色，创建时必选折扣分组，清单只含自己创建的）。凭据
 * （密码哈希）永不回显。
 */
import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

/** 一行供应商：enabled 是 status("2"/"1") 的布尔投影；roleName 服务端解析
 * （恒为「供应商」）；discountGroup* 是档案上的折扣分组绑定与组名。 */
export interface SupplierItem {
  id: number
  username: string
  nickName: string
  roleId: number
  roleName: string
  discountGroupId: number
  discountGroupName: string
  enabled: boolean
  /** unix 秒 */
  createdAt: number
}

/** 创建表单：角色由服务端固定为默认「供应商」，表单里没有角色位；折扣
 * 分组必选（服务端校验存在且启用）。 */
export interface SupplierCreate {
  username: string
  nickName?: string
  password: string
  discountGroupId: number
}

/** 编辑表单：昵称随时可改；密码留空 = 不修改；折扣分组可换（同样须存在
 * 且启用）。用户名与角色不可改。 */
export interface SupplierUpdate {
  nickName?: string
  password?: string
  discountGroupId: number
}

/** 供应商列表（服务端分页，仅当前管理员创建且挂供应商角色的）；keyword
 * 对用户名/昵称模糊匹配，status 取 2（启用）/ 1（停用）。 */
export function listSuppliers(params?: { keyword?: string; status?: string; createdFrom?: string; createdTo?: string; pageIndex?: number; pageSize?: number }) {
  return request<ApiResponse<{ list: SupplierItem[]; count: number }>>({
    url: '/api/v1/nasub/suppliers', method: 'get', params
  })
}

/** 创建供应商：同时登记供应商档案（Level 1 + 分组绑定）；状态直接启用。 */
export function addSupplier(data: SupplierCreate) {
  return request<ApiResponse<SupplierItem>>({
    url: '/api/v1/nasub/suppliers', method: 'post', data
  })
}

/** 编辑供应商：昵称、密码（留空不改）与折扣分组。 */
export function updateSupplier(id: number, data: SupplierUpdate) {
  return request<ApiResponse<SupplierItem>>({
    url: `/api/v1/nasub/suppliers/${id}`, method: 'put', data
  })
}

/** 启停：停用后登录链直接拒登（旧 JWT 由后端守卫挡住）。 */
export function setSupplierStatus(id: number, enabled: boolean) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/suppliers/${id}/status`, method: 'post', data: { enabled }
  })
}
