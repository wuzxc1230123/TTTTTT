import { describe, it, expect, beforeEach, afterEach } from 'vitest'
import { i18n } from '@/lang'
import { translateBackendMessage } from '@/utils/errorI18n'

/**
 * 后端业务错误文案的映射表：键唯一、值非空；翻译只在 en-US 生效（zh-CN
 * 原样返回），未收录的消息原样回退——宁缺毋滥，翻错比不翻更糟。
 */
describe('backend error message translation', () => {
  // 翻译按当前 locale 生效：本套断言以 en-US 跑，跑完恢复默认语言。
  beforeEach(() => {
    i18n.global.locale.value = 'en-US'
  })
  afterEach(() => {
    i18n.global.locale.value = 'zh-CN'
  })

  it('translates known static messages to English', () => {
    const sample: [string, string][] = [
      ['用户不存在', 'Account not found'],
      ['勾选的账单不存在、不属于该供应商或已结算', 'Selected bills not found, not owned by this supplier, or already settled'],
      ['折扣须在 0 至 1000 之间（1 = 按面额结算）', 'Rate must be within (0, 1000]; 1 = face value'],
      ['账号已停用，请联系管理员', 'Account disabled — contact an administrator']
    ]
    for (const [zh, en] of sample) {
      expect(translateBackendMessage(zh)).toBe(en)
    }
  })

  it('falls back to the original for unknown or dynamic messages', () => {
    expect(translateBackendMessage('某条未收录的消息')).toBe('某条未收录的消息')
    expect(translateBackendMessage('')).toBe('')
  })

  it('prefers the stable error code when present', () => {
    // code 命中即按码翻译——即使中文文案与 zh 表不一致（后端演进后的新文案）
    expect(translateBackendMessage('用户已被停用，无法登录', 'user.not_found')).toBe('Account not found')
    // 未收录的 code 回退中文串映射
    expect(translateBackendMessage('用户不存在', 'unknown.code')).toBe('Account not found')
    expect(translateBackendMessage('未收录消息', 'unknown.code')).toBe('未收录消息')
  })

  it('keeps zh-CN untouched', () => {
    i18n.global.locale.value = 'zh-CN'
    expect(translateBackendMessage('用户不存在')).toBe('用户不存在')
    expect(translateBackendMessage('用户不存在', 'user.not_found')).toBe('用户不存在')
  })
})
