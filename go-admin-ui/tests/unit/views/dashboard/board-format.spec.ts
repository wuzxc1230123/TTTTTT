import { describe, expect, it, beforeEach, afterAll } from 'vitest'
import { setLocale, currentLocale } from '@/lang'
import {
  formatCompact, formatCount, formatUsd
} from '@/views/dashboard/board/format'

/**
 * 控制台指标卡的展示口径（对齐参考看板：2,900.92万 / 118.88万 / 6.79亿）。
 * 单位后缀读自语言包：zh 用万/亿，en 用 B/M/K，分别锁定。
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
})

describe('formatUsd / formatCount', () => {
  beforeEach(async() => { await setLocale('zh-CN') })

  it('美元两位小数千分位', () => {
    expect(formatUsd(1_317_434.85)).toBe('$1,317,434.85')
    expect(formatUsd(0)).toBe('$0.00')
  })

  it('不足一分的非零金额展开到 6 位小数', () => {
    expect(formatUsd(0.0003)).toBe('$0.000300')
    expect(formatUsd(0.0009)).toBe('$0.000900')
    expect(formatUsd(0.009999)).toBe('$0.009999')
    expect(formatUsd(0.01)).toBe('$0.01')
  })

  it('计数整数千分位', () => {
    expect(formatCount(20_297.32)).toBe('20,297')
    expect(formatCount(37_141)).toBe('37,141')
  })
})
