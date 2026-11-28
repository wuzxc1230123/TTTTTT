import { i18n, currentLocale } from '@/lang'

/**
 * 平台数据看板的展示口径：中文习惯的万/亿缩写（英文界面用 B/M/K）、美元
 * 金额与模型→厂商归类。纯函数；单位后缀与「其他」桶名读自语言包（zh-CN
 * 对齐参考看板的 2,900.92万 / $1,317,434.85 / 6.79亿）。
 */

const boardText = (key: string): string => i18n.global.t(`dashboard.board.${key}`)

/** 万/亿缩写（zh）：≥1亿 → x.xx亿，≥1万 → x.xx万；英文界面按 B/M/K 缩写。 */
export function formatCompact(n: number): string {
  if (!Number.isFinite(n)) return '0'
  if (currentLocale() === 'zh-CN') {
    if (Math.abs(n) >= 1e8) return trimZeros((n / 1e8).toFixed(2)) + boardText('unitYi')
    if (Math.abs(n) >= 1e4) return trimZeros((n / 1e4).toFixed(2)) + boardText('unitWan')
    return thousands(n)
  }
  if (Math.abs(n) >= 1e9) return trimZeros((n / 1e9).toFixed(2)) + boardText('unitB')
  if (Math.abs(n) >= 1e6) return trimZeros((n / 1e6).toFixed(2)) + boardText('unitM')
  if (Math.abs(n) >= 1e3) return trimZeros((n / 1e3).toFixed(2)) + boardText('unitK')
  return thousands(n)
}

/** 美元金额：$1,317,434.85（两位小数千分位）。不足一分的非零金额展开到
 *  6 位小数（与「实时账单」的口径一致）——测试站的消耗只有 $0.0003 一档，
 *  两位小数会把它抹成 $0.00。 */
export function formatUsd(n: number): string {
  if (!Number.isFinite(n)) return '$0.00'
  if (n !== 0 && Math.abs(n) < 0.01) return '$' + thousandsRound(n, 6)
  return '$' + thousandsRound(n, 2)
}

/** 千分位整数（RPM、在线账号这类计数）。 */
export function formatCount(n: number): string {
  if (!Number.isFinite(n)) return '0'
  return thousandsRound(n, 0)
}

/** 图表 y 轴/悬浮提示的金额：$ + 万/亿缩写；不足一分的非零金额展开到
 *  6 位小数并去尾零，轴标签读得出小额消耗。 */
export function formatAxisUsd(n: number): string {
  if (!Number.isFinite(n) || n === 0) return '$0'
  if (Math.abs(n) < 0.01) return '$' + trimSmall(n.toFixed(6))
  return '$' + formatCompact(n)
}

/** 去掉定点字符串小数尾部的零（0.000300 → 0.0003、1.500000 → 1.5）。 */
function trimSmall(s: string): string {
  return s.replace(/(\.\d*?)0+$/, '$1').replace(/\.$/, '')
}

function thousands(n: number): string {
  return thousandsRound(n, Number.isInteger(n) ? 0 : 2)
}

function thousandsRound(n: number, digits: number): string {
  const fixed = n.toFixed(digits)
  const [int, frac] = fixed.split('.')
  const grouped = int.replace(/\B(?=(\d{3})+(?!\d))/g, ',')
  return frac ? `${grouped}.${frac}` : grouped
}

function trimZeros(s: string): string {
  return s.endsWith('.00') ? s.slice(0, -3)
    : s.endsWith('0') ? s.slice(0, -1)
      : s
}

/**
 * 模型名 → 厂商（按前缀归类，「按厂商」视图的堆叠单元）。未识别的归入
 * 「其他」桶——与服务端超 Top-20 的折叠桶同名，两侧视觉上一致。厂商名
 * 是品牌名，各语言一致，不入语言包。
 */
const VENDOR_RULES: Array<[RegExp, string]> = [
  [/^(claude|anthropic)/, 'Anthropic'],
  [/^(gpt|o[134](-|$)|chatgpt|davinci|text-|openai|codex)/, 'OpenAI'],
  [/^(gemini|gemma|palm|imagen|veo)/, 'Google'],
  [/^deepseek/, 'DeepSeek'],
  [/^(qwen|qwq)/, 'Qwen'],
  [/^(glm|chatglm|codegeex)/, 'Zhipu'],
  [/^(moonshot|kimi)/, 'Moonshot'],
  [/^grok/, 'xAI'],
  [/^(mistral|mixtral|codestral|magistral|pixtral|ministral)/, 'Mistral'],
  [/^(llama|meta-llama)/, 'Meta'],
  [/^ernie/, 'Baidu'],
  [/^hunyuan/, 'Tencent'],
  [/^(doubao|seed-)/, 'ByteDance'],
  [/^(minimax|abab|hailuo)/, 'MiniMax'],
  [/^step-/, 'StepFun'],
  [/^(spark|descript)/, 'iFlytek'],
  [/^(command|embed-english)/, 'Cohere'],
  [/^(nova|titan)/, 'Amazon'],
  [/^groq/, 'Groq'],
  [/^(perplexity|sonar)/, 'Perplexity']
]

/** 归不进任何厂商的模型桶（读语言包，zh 与服务端折叠桶同名）。 */
export const otherVendor = (): string => boardText('otherVendor')

export function vendorOf(model: string): string {
  const name = (model || '').toLowerCase()
  for (const [re, vendor] of VENDOR_RULES) {
    if (re.test(name)) return vendor
  }
  return otherVendor()
}
