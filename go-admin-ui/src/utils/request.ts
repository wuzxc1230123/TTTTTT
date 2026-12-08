import axios from 'axios'
import type { AxiosError, AxiosRequestConfig, AxiosResponse } from 'axios'
import { ElMessageBox, ElMessage } from 'element-plus'
import { useUserStore } from '@/stores/user'
import { getToken } from '@/utils/auth'
// No component instance here, so the global composer is the way in; it is a
// Composition-mode instance, so t() stays reactive to a language switch.
import { i18n } from '@/lang'
import { translateBackendMessage } from '@/utils/errorI18n'
import type { ApiResponse } from '@/types/api'

/**
 * The HTTP client, and the contract every caller is written against:
 *
 *   1. A resolved response ALWAYS means code === 200. Every other code rejects.
 *   2. A rejection carrying `reported: true` has already been shown to the user
 *      by this file. Callers catch it to restore their own state, but must not
 *      show a second message.
 *
 * See src/types/api.ts, which the composables and the api modules build on.
 */

/** An error this file has already put in front of the user. */
export interface ReportedError extends Error {
  reported?: true
}

const reported = <E extends Error>(error: E): E & { reported: true } =>
  Object.assign(error, { reported: true as const })

/**
 * Narrows what a `catch` binding holds.
 *
 * TypeScript types a caught value as `unknown`, correctly -- anything can be
 * thrown. Everything this application catches comes from the interceptor above
 * and is an Error, but a stray throw would not be, so this keeps a message
 * either way rather than asserting.
 */
export const asReportedError = (error: unknown): ReportedError =>
  error instanceof Error ? error : new Error(String(error))

const service = axios.create({
  baseURL: process.env.VUE_APP_BASE_API,
  // withCredentials: true, // send cookies when cross-domain requests
  timeout: 10000
})

/** One id per request, sent as X-Request-Id. The server's request-id middleware
 * keeps whatever the client sends and its access log names the request by it,
 * so an error shown with this id can be found in the server log with a grep. */
const newRequestId = (): string =>
  typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
    ? crypto.randomUUID()
    : Date.now().toString(16) + Math.random().toString(16).slice(2)

/** The id this request went out with. axios hands back an AxiosHeaders (read it
 * through .get, which ignores case); a test or an older adapter may hand back a
 * plain object. */
const requestIdOf = (config?: { headers?: unknown }): string | undefined => {
  const headers = config?.headers as (Record<string, unknown> & { get?: (name: string) => unknown }) | undefined
  if (!headers) return undefined
  const value = typeof headers.get === 'function' ? headers.get('X-Request-Id') : headers['X-Request-Id']
  return typeof value === 'string' && value ? value : undefined
}

service.interceptors.request.use(
  config => {
    config.headers['X-Request-Id'] = newRequestId()
    if (useUserStore().token) {
      config.headers['Authorization'] = 'Bearer ' + getToken()

      // FormData 必须跳过：axios 的 transformRequest 见到 application/json
      // 会把 FormData 序列化成 JSON，文件字段变成字符串 "null"，请求体只剩
      // 十几字节，文件根本到不了服务端。跳过后 axios 会清空该头，由浏览器
      // 自行写入带 boundary 的 multipart/form-data。
      if (!(config.data instanceof FormData)) {
        config.headers['Content-Type'] = 'application/json'
      }
    }
    return config
  },
  (error: AxiosError) => {
    // The AxiosError object carries config.headers (Authorization):
    // never logged, not even in dev.
    return Promise.reject(error)
  }
)

/** Offers the user a way back to the login page, then reloads.
 * 防重入：过期瞬间后台刷新的多个请求会同时 401，各自弹一个框叠罗汉；
 * 已有一个在等用户时就不再弹（拒绝重登录后允许下一次过期再提示）。 */
let reloginPrompting = false
const promptRelogin = () => {
  if (reloginPrompting) return
  reloginPrompting = true
  useUserStore().resetToken()
  ElMessageBox.confirm(
    i18n.global.t('common.sessionExpiredPrompt'),
    i18n.global.t('common.systemNotice'),
    {
      confirmButtonText: i18n.global.t('common.relogin'),
      cancelButtonText: i18n.global.t('common.cancel'),
      type: 'warning'
    }
  ).then(() => {
    location.reload() // 为了重新实例化vue-router对象 避免bug
  }).finally(() => {
    reloginPrompting = false
  })
}

service.interceptors.response.use(
  (response: AxiosResponse<ApiResponse>) => {
    const { code, msg } = response.data

    // 滑动续期：token 过半衰期时后端在响应头下发重签的新 token（go-admin
    // common/middleware/sliding_token.go），在此静默换新，活跃用户不会撞上
    // 6401。无状态 JWT：并发请求各自带回的新 token 均独立有效，覆盖写
    // （last-write-wins）无竞态；本拦截器是唯一能见到原始 AxiosResponse 的
    // 地方，调用方只拿 body。后端仅在认证通过后才下发，与下面的 401/6401
    // 分支互斥。
    const newToken = response.headers?.['new-token']
    if (typeof newToken === 'string' && newToken) {
      useUserStore().updateToken(newToken)
    }

    if (code === 401) {
      // 只认登录页路径：整个 URL 含 query（如 ?name=mylogin-channel）时
      // indexOf('login') 会误判成"正在登录页"，会话真过期反而走静默
      // resetToken+reload，用户被无提示踢出。
      if (location.pathname === '/login') {
        useUserStore().resetToken()
        location.reload() // 为了重新实例化vue-router对象 避免bug
      } else {
        promptRelogin()
      }
      return Promise.reject(reported(new Error('Unauthorized')))
    }

    if (code === 6401) {
      promptRelogin()
      return Promise.reject(reported(new Error(i18n.global.t('common.sessionExpired'))))
    }

    if (code !== 200) {
      // 稳定错误码随响应头下发（service/errcode.go 注册表反查）：前端按 code
      // 做英文映射，文案演进不再破坏翻译。
      const errCode = String(response.headers?.['x-nasub-error-code'] ?? '')
      showToastDeduped(msg, errCode || undefined, code === 400 || code === 403 ? 5 * 1000 : 3 * 1000)
      const rejected = reported(new Error(msg || 'error')) as ReportedError & { errCode?: string }
      if (errCode) rejected.errCode = errCode
      return Promise.reject(rejected)
    }

    // The one place the axios contract is deliberately bent: callers receive the
    // `{ code, data, msg }` envelope, not the AxiosResponse wrapping it. The cast
    // lives here, next to the line that does it, rather than in a parallel .d.ts
    // that could drift out of step with this file -- which it had.
    return response.data as unknown as AxiosResponse
  },
  (error: AxiosError) => {
    const offline = error.message === 'Network Error'
    const message = offline ? i18n.global.t('common.networkError') : error.message
    // 请求号随提示给出：浏览器发出的 X-Request-Id 就是服务端访问日志里那一行
    // 的标识，截图里的这一串能让运维直接 grep 出这条请求。断网时请求根本没
    // 到服务端，没有可查的行，不出号。完整 id 挂在 rejection 上（requestId）。
    const requestId = offline ? undefined : requestIdOf(error.config)

    // HTTP 层错误（网络断开/超时/5xx）没有业务 errCode：实参按签名归位
    // （message, errCode, duration）——曾把 5000 传进 errCode 槽、duration
    // 缺省，5s 时长没生效还拿数字查 code 表。
    showToastDeduped(message, undefined, 5 * 1000, requestId)
    return Promise.reject(reported(requestId ? Object.assign(error, { requestId }) : error))
  }
)

// 同一文案 10 秒内只弹一次：30s/5min 的轮询（渠道列表、播报条拉取）在后端
// 不可用期间曾把同一个错误每拍重弹一次，把屏幕变成报警器。不同文案不受
// 影响；10 秒后同一文案可再弹（问题仍在时用户应持续可见）。去重按不含请求
// 号的文案算：请求号每条都不同，带着它去重等于不去重。
let lastToastMsg = ''
let lastToastAt = 0
const showToastDeduped = (rawMessage: string, errCode: string | undefined, duration: number, requestId?: string) => {
  // en-US 下按稳定错误码（首选）或已知中文文案映射换英文；未收录的原样展示。
  const message = translateBackendMessage(rawMessage, errCode)
  const now = Date.now()
  if (message && message === lastToastMsg && now - lastToastAt < 10_000) return
  lastToastMsg = message
  lastToastAt = now
  // 提示里给前 8 位：grep 得到那一行，又不用人去念 36 个字符
  const shown = requestId
    ? message + '（' + i18n.global.t('common.requestId', { id: requestId.slice(0, 8) }) + '）'
    : message
  ElMessage({ message: shown, type: 'error', duration })
}

/**
 * Issues a request and resolves with the response envelope.
 *
 * Typed as the payload rather than as AxiosResponse because that is what the
 * interceptor above hands back. The type argument describes the envelope:
 *
 *   request<ApiResponse<PageResult<SysUser>>>({ url, method: 'get', params })
 *
 * Only this call form is exposed. `service.get(...)` and friends would be
 * unwrapped the same way but nothing uses them, and leaving them off keeps one
 * shape for the api modules to follow.
 */
const request = <T = unknown>(config: AxiosRequestConfig): Promise<T> =>
  service.request(config) as unknown as Promise<T>

export default request
