import type { AxiosError, AxiosResponse } from 'axios'
import type { ApiResponse } from '@/types/api'

/**
 * The response interceptor, which is where the two contracts everything else is
 * written against are actually enforced:
 *
 *   1. a resolved response means code === 200
 *   2. a rejection the user has already seen carries `reported: true`
 *
 * Both were stated in prose in src/types/api.ts and in every composable's docs,
 * and neither had a test -- which is how the 6401 branch came to resolve with
 * `false` and the catch-all came to reject with a bare string.
 *
 * The interceptor handlers are captured from a stubbed axios instance and called
 * directly, so this exercises the real logic without a network or a server.
 */

type Fulfilled = (r: AxiosResponse<ApiResponse>) => unknown
type Rejected = (e: AxiosError) => unknown

// hoisted: vi.mock is lifted above ordinary declarations, so the factory below
// would otherwise close over a binding that is still in its temporal dead zone
const captured = vi.hoisted(() => ({} as {
  fulfilled?: Fulfilled, rejected?: Rejected,
  requested?: (config: { headers: Record<string, unknown> }) => { headers: Record<string, unknown> }
}))
const requestSpy = vi.hoisted(() => vi.fn())

vi.mock('axios', () => ({
  default: {
    create: () => ({
      request: requestSpy,
      interceptors: {
        request: { use: (onFulfilled: NonNullable<typeof captured.requested>) => { captured.requested = onFulfilled } },
        response: {
          use: (onFulfilled: Fulfilled, onRejected: Rejected) => {
            captured.fulfilled = onFulfilled
            captured.rejected = onRejected
          }
        }
      }
    })
  }
}))

const resetToken = vi.hoisted(() => vi.fn())
const updateToken = vi.hoisted(() => vi.fn())
vi.mock('@/stores/user', () => ({
  useUserStore: () => ({ token: 'tok', resetToken, updateToken })
}))
vi.mock('@/utils/auth', () => ({ getToken: () => 'tok' }))

const message = vi.hoisted(() => vi.fn())
const confirm = vi.hoisted(() => vi.fn(() => Promise.resolve('confirm')))
vi.mock('element-plus', () => ({
  ElMessage: message,
  ElMessageBox: { confirm }
}))

// Importing for the side effect of registering the interceptors
import '@/utils/request'

/** An axios response carrying the given envelope. */
const envelope = (body: Partial<ApiResponse>, headers: Record<string, string> = {}): AxiosResponse<ApiResponse> => ({
  data: { code: 200, msg: 'ok', data: null, ...body } as ApiResponse,
  status: 200,
  statusText: 'OK',
  headers,
  config: {}
} as AxiosResponse<ApiResponse>)

describe('request response interceptor', () => {
  beforeEach(() => {
    message.mockClear()
    confirm.mockClear()
    resetToken.mockClear()
  })

  it('resolves with the envelope, not the axios response', async() => {
    const out = await Promise.resolve(captured.fulfilled!(envelope({ code: 200, data: { id: 1 }, msg: 'ok' })))

    // Callers read `.data` off this, so it has to be the body
    expect(out).toEqual({ code: 200, data: { id: 1 }, msg: 'ok' })
    expect(message).not.toHaveBeenCalled()
  })

  describe('every non-200 rejects, with a real Error carrying the message', () => {
    // A bare string leaves error.message undefined, which renders an empty toast
    // in any caller following the `error?.message || fallback` pattern.
    it.each([
      [400, '参数错误'],
      [403, '没有权限'],
      [500, '服务器开小差了'],
      [10001, '业务失败']
    ])('code %i', async(code, msg) => {
      const error = await Promise.resolve(captured.fulfilled!(envelope({ code, msg })))
        .catch((e: Error) => e)

      expect(error).toBeInstanceOf(Error)
      expect((error as Error).message).toBe(msg)
      expect(message).toHaveBeenCalledWith(expect.objectContaining({ type: 'error', message: msg }))
    })

    it('falls back to a message when the server sends none', async() => {
      const error = await Promise.resolve(captured.fulfilled!(envelope({ code: 500, msg: '' })))
        .catch((e: Error) => e)
      expect((error as Error).message).toBe('error')
    })
  })

  describe('session expiry', () => {
    it('401 rejects and offers a way back to login', async() => {
      const error = await Promise.resolve(captured.fulfilled!(envelope({ code: 401, msg: '' })))
        .catch((e: Error) => e)

      expect(error).toBeInstanceOf(Error)
      expect(confirm).toHaveBeenCalledTimes(1)
      expect(resetToken).toHaveBeenCalled()
    })

    // This branch used to `return false`, which resolves -- so an expired session
    // surfaced as a silently empty table and threw wherever `.data` was read.
    it('6401 rejects rather than resolving', async() => {
      const settled = await Promise.resolve(captured.fulfilled!(envelope({ code: 6401, msg: '' })))
        .then(() => 'resolved', (e: Error) => e)

      expect(settled).toBeInstanceOf(Error)
      expect(resetToken).toHaveBeenCalled()
    })
  })

  describe('sliding renewal (New-Token response header)', () => {
    beforeEach(() => {
      updateToken.mockClear()
    })

    // 后端滑动重签(common/middleware/sliding_token.go)在 token 过半衰期时
    // 经响应头下发新 token,拦截器必须静默换新 —— 这是活跃用户不撞 6401 的
    // 全部机制;调用地必须在读取 body code 之前,与 401/6401 分支互斥。
    it('swaps in the re-signed token when the header is present', async() => {
      const out = await Promise.resolve(
        captured.fulfilled!(envelope({ code: 200 }, { 'new-token': 'tok-2' }))
      )

      expect(updateToken).toHaveBeenCalledWith('tok-2')
      expect(out).toEqual({ code: 200, msg: 'ok', data: null })
    })

    it('touches nothing when the header is absent', async() => {
      await Promise.resolve(captured.fulfilled!(envelope({ code: 200 })))

      expect(updateToken).not.toHaveBeenCalled()
    })

    it('keeps working on an expired session that also carries no header', async() => {
      await Promise.resolve(captured.fulfilled!(envelope({ code: 6401 })))
        .catch(() => 'rejected')

      expect(updateToken).not.toHaveBeenCalled()
      expect(resetToken).toHaveBeenCalled()
    })
  })

  describe('reported flag', () => {
    // "The interceptor already told the user, do not report it again" is the
    // rule; this is what makes it checkable instead of aspirational.
    it.each([[401], [6401], [403], [500]])('marks the rejection from code %i', async(code) => {
      const error = await Promise.resolve(captured.fulfilled!(envelope({ code, msg: 'x' })))
        .catch((e: Error & { reported?: boolean }) => e)

      expect((error as { reported?: boolean }).reported).toBe(true)
    })

    it('sends a fresh X-Request-Id with every request', () => {
      const first = captured.requested!({ headers: {}})
      const second = captured.requested!({ headers: {}})

      expect(first.headers['X-Request-Id']).toEqual(expect.any(String))
      expect((first.headers['X-Request-Id'] as string).length).toBeGreaterThanOrEqual(16)
      expect(second.headers['X-Request-Id']).not.toBe(first.headers['X-Request-Id'])
    })

    it('names the request id on a server-side failure, so the line can be found in the server log', async() => {
      // axios 把请求头交回来时是 AxiosHeaders：只认 .get（不区分大小写）
      const error = await Promise.resolve(captured.rejected!({
        message: 'Request failed with status code 502',
        config: { headers: { get: (name: string) => (name.toLowerCase() === 'x-request-id' ? '3f2a1b9c-1111-4222-8333-444455556666' : undefined) }}
      } as unknown as AxiosError)).catch((e: Error & { reported?: boolean; requestId?: string }) => e)

      expect((error as { requestId?: string }).requestId).toBe('3f2a1b9c-1111-4222-8333-444455556666')
      expect(message).toHaveBeenCalledWith(
        expect.objectContaining({ message: 'Request failed with status code 502（请求号 3f2a1b9c）' })
      )
    })

    it('a request that never left the browser has no server line to point at: no id', async() => {
      const error = await Promise.resolve(captured.rejected!({
        message: 'Network Error',
        config: { headers: { 'X-Request-Id': '3f2a1b9c-1111-4222-8333-444455556666' }}
      } as unknown as AxiosError)).catch((e: Error & { reported?: boolean; requestId?: string }) => e)

      expect((error as { requestId?: string }).requestId).toBeUndefined()
      expect(message).toHaveBeenCalledWith(
        expect.objectContaining({ message: '服务器连接异常，请检查服务器！' })
      )
    })

    it('the same failure on a polling loop is still announced once: the id does not defeat the dedupe', async() => {
      const fail = (rid: string) => Promise.resolve(captured.rejected!({
        message: 'Request failed with status code 502',
        config: { headers: { 'X-Request-Id': rid }}
      } as unknown as AxiosError)).catch((e: Error) => e)

      await fail('aaaaaaaa-0000-4000-8000-000000000001')
      await fail('bbbbbbbb-0000-4000-8000-000000000002')

      expect(message).toHaveBeenCalledTimes(1)
    })

    it('marks a transport failure too', async() => {
      const error = await Promise.resolve(captured.rejected!({ message: 'Network Error' } as AxiosError))
        .catch((e: Error & { reported?: boolean }) => e)

      expect((error as { reported?: boolean }).reported).toBe(true)
      expect(message).toHaveBeenCalledWith(
        expect.objectContaining({ message: '服务器连接异常，请检查服务器！' })
      )
    })
  })
})
