import { reactive } from 'vue'

import { issueProof } from '@/api/nasub'
/** 后端拒绝 proof 的固定文案（middleware errNoProof）——识别"缓存令牌已失效"。
 *  导出给直发后回退补验的调用方（供应商免 proof 的动作先用空令牌尝试）。 */
export const PROOF_REJECTED = '需要先验证身份'

export interface ProofState {
  visible: boolean
  loading: boolean
  /** 会话窗口内缓存的令牌；空 = 无缓存（下次动作要重新验证）。 */
  token: string
  /** 缓存到期时刻（毫秒）；token 非空且未到点才复用。 */
  expiresAt: number
}

/**
 * nasub 敏感操作的二次密码验证（X-NaSub-Proof）。
 *
 * 后端把 proof 做成会话窗口（extend.nasub.proofttl，默认 300 秒）：一次
 * 密码验证签发的令牌在窗口内对同一 purpose 可复用。这里按返回的
 * expires_in 缓存令牌（提前 5 秒视为过期，免得边界上"检查时有效、
 * 提交时失效"），连续配置不再逐动作弹密码窗。
 *
 * 一个实例绑定一个 purpose；原先五个页面各自复制的 proof 弹窗 +
 * withProof/proofRun 逻辑收编到这里。被服务端拒绝（改密/重启/窗口
 * 提前失效）时作废缓存并重新弹窗，用户重输一次密码动作自动重跑。
 * 弹窗本体是 components/nasub/ProofDialog.vue（密码是弹窗本地态，
 * 经 confirm 事件回传 proofRun）。
 */
export function useProof(purpose: string) {
  const proof = reactive<ProofState>({
    visible: false, loading: false, token: '', expiresAt: 0
  })

  let pending: ((token: string) => void | Promise<void>) | null = null

  const cachedToken = (): string =>
    proof.token && Date.now() < proof.expiresAt ? proof.token : ''

  /** 作废缓存令牌；下次受保护动作会重新弹密码窗。 */
  const clear = () => {
    proof.token = ''
    proof.expiresAt = 0
  }

  const prompt = (run: (token: string) => void | Promise<void>) => {
    pending = run
    proof.visible = true
  }

  const execute = async(token: string, run: (token: string) => void | Promise<void>) => {
    try {
      await run(token)
    } catch(e) {
      // 令牌在缓存窗口内被服务端拒绝：作废缓存重验，用户重输密码后
      // 动作自动重跑。其他错误由请求拦截器统一提示，这里不吞。
      if (String((e as Error)?.message || '').includes(PROOF_REJECTED)) {
        clear()
        prompt(run)
        return
      }
      throw e
    }
  }

  /** 触发一个受保护动作：窗口内有缓存令牌直接执行，否则弹密码窗。 */
  const withProof = (run: (token: string) => void | Promise<void>) => {
    const token = cachedToken()
    if (token) {
      void execute(token, run)
      return
    }
    clear()
    prompt(run)
  }

  /** 弹窗"验证并继续"（密码由 ProofDialog 随事件传入）：签发令牌、
   *  缓存、执行挂起的动作。 */
  const proofRun = async(password: string) => {
    proof.loading = true
    try {
      const res = await issueProof({ purpose, password })
      const data = (res.data ?? {}) as { proof?: string; expires_in?: number }
      proof.token = data.proof ?? ''
      proof.expiresAt = Date.now() + Math.max(0, (data.expires_in ?? 300) - 5) * 1000
      proof.visible = false
      const run = pending
      pending = null
      if (run && proof.token) void execute(proof.token, run)
    } finally {
      proof.loading = false
    }
  }

  return { proof, withProof, proofRun, clear }
}

export type UseProofReturn = ReturnType<typeof useProof>
