import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

/** Configuration endpoints. The CRUD list page is gone; what is left is the
 * by-key runtime read and the settings form's read/write pair. */

/** Looks up a single value by key -- how pages read a setting. */
export function getConfigKey(configKey: string) {
  return request<ApiResponse<{ configValue: string }>>({
    url: '/api/v1/configKey/' + configKey,
    method: 'get'
  })
}

/** The application-wide settings block behind the 系统配置 screen. */
export function getSetConfig(query?: Record<string, unknown>) {
  return request<ApiResponse<Record<string, string>>>({
    url: '/api/v1/set-config',
    method: 'get',
    params: query
  })
}

/** One setting, as the endpoint's body element. */
export interface SetConfigEntry {
  configKey: string
  configValue: string
}

/**
 * Takes a list, not an object. Update2Set binds `[]dto.GetSetSysConfigReq`, and
 * the type here used to say Record<string, unknown> while its only caller sent
 * an array all along.
 */
export function updateSetConfig(data: SetConfigEntry[]) {
  return request<ApiResponse<null>>({
    url: '/api/v1/set-config',
    method: 'put',
    data
  })
}
