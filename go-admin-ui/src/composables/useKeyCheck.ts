import { computed, type ComputedRef, type Ref } from 'vue'

import {
  awsClaudeProxyStats, azureKeyStats, openaiKeyStats, scanKeys, type AzureKeyStats
} from '@/constants/channelKeyMode'

/** 密钥校验器：类型注册表声明的那一种（azure 三段式 / openai 只数行 /
 *  aws claude_proxy 验 密钥,BaseURL + 白名单）。 */
export type KeyValidator = 'azure' | 'openai' | 'awsClaudeProxy'

export interface KeyCheckInput {
  /** 密钥框里的原文。 */
  raw: Ref<string>
  /** 聚合口径（批量上传）：多行多把，至多 maxAggregated 把；false = 单个上传，一把。 */
  aggregated: ComputedRef<boolean>
  /** Vertex 服务账号 JSON：一行一个完整对象，不是一把密钥一行。 */
  vertexJson: ComputedRef<boolean>
  /** 所选类型（形态）声明的校验器；undefined = 不校验格式。 */
  validator: ComputedRef<KeyValidator | undefined>
  /** 聚合口径的把数上限（与后端同口径）。 */
  maxAggregated?: number
  /** 首个坏行的报错文案走 i18n。 */
  t: (key: string, named?: Record<string, unknown>) => string
}

export interface KeyCheck {
  /** 几把密钥（空行、半截 JSON 不计）。 */
  count: ComputedRef<number>
  /** 能否提交：至少一把、聚合不超上限、声明的校验器没有报格式错误。 */
  ok: ComputedRef<boolean>
  /** 校验器的逐行统计（可上传 / 格式错误 / 共几行 + 首个坏行）；没有校验器
   *  或一把都没有时为 null。 */
  stats: ComputedRef<AzureKeyStats | null>
  /** 统计行是否带「格式错误」项：openai 只数行，没有格式概念。 */
  hasFormat: ComputedRef<boolean>
  /** 首个坏行的报错文案（没有坏行为空串）：aws claude_proxy 区分「缺
   *  BaseURL」与「不在白名单」，其余（azure 三段式）用统一句式。 */
  errorText: ComputedRef<string>
}

/**
 * 密钥原文的就地判读：数得出几把、能不能提交、按校验器的逐行统计与首个
 * 坏行的报错。形状校验与后端的 parseAzureKey / parseAwsClaudeProxyKey 同
 * 口径；聚合一致性仍由后端把关。原文、Tab 口径与 Vertex 口径由调用方持有。
 */
export function useKeyCheck(input: KeyCheckInput): KeyCheck {
  const max = input.maxAggregated ?? 50

  const count = computed(() => {
    if (!input.raw.value.trim()) return 0
    // 单个上传 = 一把密钥（Vertex JSON 也是一段完整对象）
    if (!input.aggregated.value) return 1
    if (input.vertexJson.value) {
      let n = 0
      for (const line of input.raw.value.split(/\r?\n/)) {
        const s = line.trim()
        if (!s) continue
        try {
          JSON.parse(s)
          n++
        } catch { /* 半截输入不计 */ }
      }
      return n
    }
    return scanKeys(input.raw.value).count
  })

  const stats = computed<AzureKeyStats | null>(() => {
    const v = input.validator.value
    if (!v || count.value === 0) return null
    return v === 'azure' ? azureKeyStats(input.raw.value)
      : v === 'awsClaudeProxy' ? awsClaudeProxyStats(input.raw.value)
        : openaiKeyStats(input.raw.value)
  })

  const ok = computed(() =>
    count.value > 0 && (input.aggregated.value ? count.value <= max : true) &&
    // 类型声明了实时校验器：有格式错误才拦
    (!stats.value || stats.value.bad === 0))

  const hasFormat = computed(() => input.validator.value !== 'openai')

  const errorText = computed(() => {
    const kc = stats.value
    if (!kc || kc.firstBad === 0) return ''
    if (input.validator.value === 'awsClaudeProxy') {
      return input.t(kc.firstBadKind === 'whitelist' ? 'nasub.upload.awsBadLineWhitelist' : 'nasub.upload.awsBadLineShape', { n: kc.firstBad })
    }
    return input.t('nasub.upload.azureBadLine', { n: kc.firstBad })
  })

  return { count, ok, stats, hasFormat, errorText }
}
