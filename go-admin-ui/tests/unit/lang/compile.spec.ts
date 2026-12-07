import { describe, it, expect } from 'vitest'
import { createI18n } from 'vue-i18n'
import zhCN from '@/lang/zh-CN'
import enUS from '@/lang/en-US'

/**
 * 语言包的每条消息都要能过 vue-i18n 的消息编译器。`|` 是复数分隔符、
 * `{...}` 是插值占位、`@` 是链接修饰符——文案要显示这些字面量必须用
 * `{'|'}` 一类的字面量转义。Azure 三段式密钥提示曾因裸的 `|` 和
 * `{资源名}` 让上号页选类型即整块白屏（渲染期 SyntaxError），这里是
 * 同一类问题的总闸：任何键、任何语言，编译不过就是失败。
 */

const flatKeys = (tree: Record<string, unknown>, prefix = ''): string[] =>
  Object.entries(tree).flatMap(([k, v]) =>
    v !== null && typeof v === 'object'
      ? flatKeys(v as Record<string, unknown>, `${prefix}${k}.`)
      : [`${prefix}${k}`])

const locales: Array<[string, Record<string, unknown>]> = [
  ['zh-CN', zhCN as unknown as Record<string, unknown>],
  ['en-US', enUS as unknown as Record<string, unknown>]
]

// 只暴露测试要用的 t：整棵消息树的字面量类型会让 vue-i18n 的 schema 推导
// 爆栈（TS2589），显式窄返回挡在边界上（t 在 global 上，不在实例顶层）。
const makeI18n = (locale: string, tree: Record<string, unknown>): { t: (key: string) => string } => {
  const inst = createI18n({ legacy: false, locale, messages: { [locale]: tree as never }})
  return { t: (key: string) => inst.global.t(key) }
}

describe('语言包消息可编译（vue-i18n 特殊字符已转义）', () => {
  for (const [locale, tree] of locales) {
    it(`${locale}: 逐条编译渲染不抛错`, () => {
      const i18n = makeI18n(locale, tree)
      const keys = flatKeys(tree)
      expect(keys.length).toBeGreaterThan(100) // 树真的展平了，不是空转
      const broken: string[] = []
      for (const key of keys) {
        try {
          i18n.t(key)
        } catch(e) {
          broken.push(`${key}: ${(e as Error).message}`)
        }
      }
      expect(broken).toEqual([])
    })
  }

  it('Azure 三段式提示按字面量渲染：竖线与花括号原样可见，条款逐行排布', () => {
    const i18n = makeI18n('zh-CN', locales[0]![1])
    const hint = i18n.t('nasub.channels.tf.azureKeyHint')
    expect(hint).toContain('Resource|ApiKey|ApiVersion')
    expect(hint).toContain('{resource}')
    expect(hint).toContain('\n• 资源名：')
    expect(hint).toContain('\n• 只填地区：')
    expect(i18n.t('nasub.templates.baseUrlInChannelHint')).toContain('资源段|密钥|API版本')
  })
})
