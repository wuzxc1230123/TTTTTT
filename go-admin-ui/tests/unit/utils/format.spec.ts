import { describe, it, expect } from 'vitest'
import { formatCny, money } from '@/utils/format'

/**
 * 金额展示的两个口径：
 * - money（美元）：固定五位小数——nasub 资金列的存储口径；
 * - formatCny（结算金额）：后端 decimal(18,6)，固定两位会把 0.01407 抹成
 *   0.01（小账单上三成的差）——量化到六位、去尾零、至少两位。
 */
describe('金额展示', () => {
  it('formatCny：六位量化、去尾零、至少两位', () => {
    expect(formatCny(0.0042 * 0.5 * 6.7)).toBe('0.01407') // 用户的口径例：0.00420×0.5×6.7
    expect(formatCny(12.3)).toBe('12.30')
    expect(formatCny(5)).toBe('5.00')
    expect(formatCny(0)).toBe('0.00')
    expect(formatCny(0.0000001)).toBe('0.00') // 六位量化后归零
    expect(formatCny(null)).toBe('—')
    expect(formatCny(undefined)).toBe('—')
  })

  it('money：固定五位小数', () => {
    expect(money(0.0042)).toBe('0.00420')
    expect(money(3.5)).toBe('3.50000')
    expect(money(null)).toBe('—')
  })
})
