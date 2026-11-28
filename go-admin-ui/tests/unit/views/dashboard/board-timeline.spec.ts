import { describe, expect, it } from 'vitest'
import {
  DAY_RANGE_PRESETS, DEFAULT_RANGE, HOUR_RANGE_PRESETS, axisLabel, clipHours,
  dayStart, filterDays, foldWeeks, hourSlots, lastNDaysStart
} from '@/views/dashboard/board/timeline'

/**
 * 时间轴口径（对齐 new-api 数据看板的 formatChartTime 与范围联动）：
 * 小时 `MM-DD HH:00`、天 `MM-DD`、周 `MM-DD - MM-DD`；粒度切换的默认范围
 * 1/7/29 天，范围预设 7/14/29。全部按本地日历日。
 */
const DAY = 86_400_000

describe('axisLabel（new-api 格式）', () => {
  const ts = new Date('2026-11-28T16:00:00').getTime() / 1000

  it('小时带 HH:00', () => {
    expect(axisLabel(ts, 'hour')).toBe('11-28 16:00')
  })

  it('天只到日', () => {
    expect(axisLabel(ts, 'day')).toBe('11-28')
  })

  it('周带 7 天窗口起止', () => {
    expect(axisLabel(ts, 'week')).toBe('11-28 - 12-04')
  })
})

describe('dayStart / lastNDaysStart', () => {
  it('对齐本地零点', () => {
    const ms = new Date('2026-11-28T16:35:12').getTime()
    expect(dayStart(ms)).toBe(new Date('2026-11-28T00:00:00').getTime())
  })

  it('近 7 天的起点是 6 天前的零点', () => {
    const now = new Date('2026-11-28T10:00:00').getTime()
    expect(lastNDaysStart(7, now)).toBe(new Date('2026-11-22T00:00:00').getTime())
  })
})

describe('filterDays / foldWeeks', () => {
  const now = new Date('2026-11-28T12:00:00').getTime()
  const rows = [
    { hour: dayStart(now - 1 * DAY) / 1000, model: 'gpt-5.1', count: 1, tokens: 1, quota_usd: 1 },
    { hour: dayStart(now - 5 * DAY) / 1000, model: 'gpt-5.1', count: 2, tokens: 2, quota_usd: 2 },
    { hour: dayStart(now - 12 * DAY) / 1000, model: 'gpt-5.1', count: 4, tokens: 4, quota_usd: 4 },
    { hour: dayStart(now - 40 * DAY) / 1000, model: 'gpt-5.1', count: 8, tokens: 8, quota_usd: 8 }
  ]

  it('裁到最近 n 个日历日', () => {
    expect(filterDays(rows, 7, now)).toHaveLength(2)
    expect(filterDays(rows, 29, now)).toHaveLength(3)
  })

  it('周桶 7 天一窗、窗口起点锚定范围起点', () => {
    const weeks = foldWeeks(rows, 29, now)
    // 29 天 = 5 个周窗；-1d 与 -5d 同属第 4 窗（金额累加 3），-12d 落第 3 窗
    expect(weeks).toHaveLength(2)
    const start = lastNDaysStart(29, now)
    expect(weeks[0].hour).toBe((start + 2 * 7 * DAY) / 1000)
    expect(weeks[0].quota_usd).toBe(4)
    expect(weeks[1].hour).toBe((start + 3 * 7 * DAY) / 1000)
    expect(weeks[1].quota_usd).toBe(3)
  })

  it('周桶金额跨行累加', () => {
    const two = [
      ...rows.slice(0, 1),
      { hour: dayStart(now - 2 * DAY) / 1000, model: 'gpt-5.1', count: 3, tokens: 3, quota_usd: 5 }
    ]
    const weeks = foldWeeks(two, 7, now)
    expect(weeks).toHaveLength(1)
    expect(weeks[0].quota_usd).toBe(6)
  })
})

describe('hourSlots / clipHours（小时窗口）', () => {
  const now = new Date('2026-11-28T03:07:00').getTime()

  it('小时槽以当前整点为最新桶，铺满近 24 小时（含两端 25 桶）', () => {
    const slots = hourSlots(24, now)
    expect(slots).toHaveLength(25)
    expect(slots[24]).toBe(new Date('2026-11-28T03:00:00').getTime() / 1000)
    expect(slots[0]).toBe(new Date('2026-11-27T03:00:00').getTime() / 1000)
  })

  it('小时序列裁掉窗口外的停摆旧桶与未来桶', () => {
    const newest = hourSlots(24, now)[24]
    const rows = [
      { hour: newest - 3 * 3600, model: 'gpt-5.1', count: 1, tokens: 1, quota_usd: 1 },
      { hour: newest - 72 * 3600, model: 'gpt-5.1', count: 1, tokens: 1, quota_usd: 9 },
      { hour: newest + 3600, model: 'gpt-5.1', count: 1, tokens: 1, quota_usd: 2 }
    ]
    const clipped = clipHours(rows, 24, now)
    expect(clipped).toHaveLength(1)
    expect(clipped[0].quota_usd).toBe(1)
  })

  it('空序列裁完仍是空', () => {
    expect(clipHours([], 24, now)).toHaveLength(0)
  })
})

describe('范围预设与联动（切换粒度的档位）', () => {
  it('小时档 24/36/48、天/周档 7/14/29，默认值 24/7/29', () => {
    expect(HOUR_RANGE_PRESETS).toEqual([24, 36, 48])
    expect(DAY_RANGE_PRESETS).toEqual([7, 14, 29])
    expect(DEFAULT_RANGE).toEqual({ hour: 24, day: 7, week: 29 })
  })

  it('36/48 小时窗口铺更多的整点桶', () => {
    const now = new Date('2026-11-28T03:07:00').getTime()
    expect(hourSlots(48, now)).toHaveLength(49)
    expect(hourSlots(48, now)[0]).toBe(new Date('2026-11-26T03:00:00').getTime() / 1000)
    expect(hourSlots(36, now)).toHaveLength(37)
  })

  it('clipHours 按所选窗口裁剪（48h 保留 30h 前的桶）', () => {
    const now = new Date('2026-11-28T03:07:00').getTime()
    const newest = hourSlots(48, now)[48]
    const rows = [
      { hour: newest - 30 * 3600, model: 'gpt-5.1', count: 1, tokens: 1, quota_usd: 2 },
      { hour: newest - 50 * 3600, model: 'gpt-5.1', count: 1, tokens: 1, quota_usd: 9 }
    ]
    expect(clipHours(rows, 48, now)).toHaveLength(1)
    expect(clipHours(rows, 24, now)).toHaveLength(0)
  })
})
