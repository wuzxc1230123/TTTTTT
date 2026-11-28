import { describe, expect, it, beforeEach, afterAll } from 'vitest'
import { setLocale, currentLocale } from '@/lang'
import {
  formatAxisUsd, formatCompact, formatCount, formatUsd, vendorOf
} from '@/views/dashboard/board/format'

/**
 * 看板的展示口径（对齐参考看板：2,900.92万 / $1,317,434.85 / 6.79亿），
 * 与模型→厂商的前缀归类——「按厂商」视图的堆叠单元。单位后缀与「其他」
 * 桶名读自语言包：zh 用万/亿，en 用 B/M/K，分别锁定。
 */
describe('formatCompact（万/亿缩写，zh-CN）', () => {
  beforeEach(async() => { await setLocale('zh-CN') })
  afterAll(async() => { if (currentLocale() !== 'zh-CN') await setLocale('zh-CN') })

  it('≥1亿 折成亿，去尾零', () => {
    expect(formatCompact(249_831_000_000)).toBe('2498.31亿')
    expect(formatCompact(679_000_000)).toBe('6.79亿')
    expect(formatCompact(200_000_000)).toBe('2亿')
  })

  it('≥1万 折成万', () => {
    expect(formatCompact(29_009_200)).toBe('2900.92万')
    expect(formatCompact(37_141)).toBe('3.71万')
  })

  it('万以下千分位', () => {
    expect(formatCompact(9_717)).toBe('9,717')
    expect(formatCompact(0)).toBe('0')
  })

  it('非有限数归零', () => {
    expect(formatCompact(Number.NaN)).toBe('0')
  })

  it('厂商兜底桶读语言包（zh）', () => {
    expect(vendorOf('some-new-model')).toBe('其他')
    expect(vendorOf('')).toBe('其他')
  })
})

describe('formatCompact（B/M/K 缩写，en-US）', () => {
  beforeEach(async() => { await setLocale('en-US') })
  afterAll(async() => { await setLocale('zh-CN') })

  it('≥1e9 折成 B，≥1e6 折成 M', () => {
    expect(formatCompact(2_498_310_000_000)).toBe('2498.31B')
    expect(formatCompact(6_790_000)).toBe('6.79M')
    expect(formatCompact(37_141)).toBe('37.14K')
    expect(formatCompact(9717)).toBe('9.72K')
  })

  it('厂商兜底桶读语言包（en）', () => {
    expect(vendorOf('some-new-model')).toBe('Others')
  })
})

describe('formatUsd / formatCount / formatAxisUsd', () => {
  beforeEach(async() => { await setLocale('zh-CN') })

  it('美元两位小数千分位', () => {
    expect(formatUsd(1_317_434.85)).toBe('$1,317,434.85')
    expect(formatUsd(0)).toBe('$0.00')
  })

  it('不足一分的非零金额展开到 6 位小数（与实时账单口径一致）', () => {
    expect(formatUsd(0.0003)).toBe('$0.000300')
    expect(formatUsd(0.0009)).toBe('$0.000900')
    expect(formatUsd(0.009999)).toBe('$0.009999')
    expect(formatUsd(0.01)).toBe('$0.01')
  })

  it('计数整数千分位', () => {
    expect(formatCount(20_297.32)).toBe('20,297')
    expect(formatCount(37_141)).toBe('37,141')
  })

  it('坐标轴金额走缩写', () => {
    expect(formatAxisUsd(70_000)).toBe('$7万')
    expect(formatAxisUsd(0)).toBe('$0')
  })

  it('坐标轴小额金额展开 6 位小数并去尾零', () => {
    expect(formatAxisUsd(0.0003)).toBe('$0.0003')
    expect(formatAxisUsd(0.0015)).toBe('$0.0015')
    expect(formatAxisUsd(0.01)).toBe('$0.01')
  })
})

describe('vendorOf（模型→厂商）', () => {
  beforeEach(async() => { await setLocale('zh-CN') })
  it('常见前缀归类', () => {
    expect(vendorOf('claude-sonnet-4-5')).toBe('Anthropic')
    expect(vendorOf('gpt-5.1')).toBe('OpenAI')
    expect(vendorOf('o3-mini')).toBe('OpenAI')
    expect(vendorOf('gemini-2.5-pro')).toBe('Google')
    expect(vendorOf('deepseek-chat')).toBe('DeepSeek')
    expect(vendorOf('qwen-max')).toBe('Qwen')
    expect(vendorOf('glm-4.7')).toBe('Zhipu')
    expect(vendorOf('kimi-k2')).toBe('Moonshot')
  })

  it('未知模型归入其他（与服务端 Top-20 折叠桶同名）', () => {
    expect(vendorOf('some-new-model')).toBe('其他')
    expect(vendorOf('')).toBe('其他')
  })
})
