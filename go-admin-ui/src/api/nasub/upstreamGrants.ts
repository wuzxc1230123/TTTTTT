import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

/**
 * 上游域名特批名单（方案决策点 D5，后台）：管理员逐 host 特批 Azure / AWS
 * 官方域之外的上游地址，事由留痕，授予与撤销都写审计。特批只放宽「官方
 * 域」白名单，粘贴校验的走私语法与内网/回环拒绝原样生效。
 */

/** 一条特批：host 小写裸域名，note 事由。 */
export interface UpstreamGrant {
  id: number
  host: string
  note: string
  createdAt: number
}

/** 现行特批清单（软删的撤销记录在审计里，不在清单）。 */
export function listUpstreamGrants() {
  return request<ApiResponse<UpstreamGrant[]>>({
    url: '/api/v1/nasub/upstream-grants', method: 'get'
  })
}

/** 登记一条特批（重复提交同 host 更新事由）。 */
export function grantUpstreamHost(host: string, note: string) {
  return request<ApiResponse<UpstreamGrant>>({
    url: '/api/v1/nasub/upstream-grants', method: 'post', data: { host, note }
  })
}

/** 撤销特批（软删，审计留痕）。 */
export function revokeUpstreamHost(id: number) {
  return request<ApiResponse<null>>({
    url: `/api/v1/nasub/upstream-grants/${id}`, method: 'delete'
  })
}
