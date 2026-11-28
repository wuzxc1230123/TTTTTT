/**
 * 时间轴口径（对齐 new-api 数据看板 lib/time.ts 的 formatChartTime）：
 * 小时 → `MM-DD HH:00`，天 → `MM-DD`，周 → `MM-DD - MM-DD`（7 天窗口起止）。
 * 范围联动同 new-api 的 TIME_RANGE_BY_GRANULARITY：小时默认 24 小时，天默认
 * 7 天，周默认 29 天；小时档可选 24/36/48 小时，天/周档预设 7/14/29 天。
 * 纯函数，无组件依赖。
 */

export type TimeGranularity = 'hour' | 'day' | 'week'

export type BoardRow = { hour: number; model: string; count: number; tokens: number; quota_usd: number }

/** 小时粒度的范围预设（小时），上限受后端序列窗口（48h）约束。 */
export const HOUR_RANGE_PRESETS = [24, 36, 48]

/** 天/周粒度的范围预设（天）。 */
export const DAY_RANGE_PRESETS = [7, 14, 29]

/** 粒度切换时的默认范围：小时 24、天 7、周 29（new-api 联动口径）。 */
export const DEFAULT_RANGE: Record<TimeGranularity, number> = { hour: 24, day: 7, week: 29 }

const DAY_MS = 86_400_000
const HOUR_MS = 3_600_000

/** 本地日历日的零点（毫秒）。 */
export function dayStart(ms: number): number {
  const d = new Date(ms)
  d.setHours(0, 0, 0, 0)
  return d.getTime()
}

/** 含今天在内的最近 n 个日历日的起点（毫秒）。 */
export function lastNDaysStart(n: number, now = Date.now()): number {
  return dayStart(now - (n - 1) * DAY_MS)
}

const p2 = (v: number) => String(v).padStart(2, '0')

function mmdd(ms: number): string {
  const d = new Date(ms)
  return `${p2(d.getMonth() + 1)}-${p2(d.getDate())}`
}

/** 一个桶的轴标签：对齐 new-api 的 formatChartTime。 */
export function axisLabel(bucketTsSeconds: number, granularity: TimeGranularity): string {
  const ms = bucketTsSeconds * 1000
  if (granularity === 'hour') {
    const d = new Date(ms)
    return `${mmdd(ms)} ${p2(d.getHours())}:00`
  }
  if (granularity === 'week') {
    return `${mmdd(ms)} - ${mmdd(ms + 6 * DAY_MS)}`
  }
  return mmdd(ms)
}

/** 天序列裁到最近 n 个日历日。 */
export function filterDays(rows: BoardRow[], days: number, now = Date.now()): BoardRow[] {
  const from = lastNDaysStart(days, now)
  return rows.filter(r => r.hour >= from / 1000)
}

/**
 * 小时窗口：以当前整点桶为最新桶向前铺满 windowHours 小时，含两端共
 * windowHours+1 个整点（秒）——与后端 splitUsage 的 hourStart 口径一致。
 * 小时轴用它补零成连续时间轴（对齐 new-api 数据看板），序列为空时不铺。
 */
export function hourSlots(windowHours: number, now = Date.now()): number[] {
  const newest = Math.floor(now / HOUR_MS) * (HOUR_MS / 1000)
  return Array.from(
    { length: windowHours + 1 },
    (_, i) => newest - (windowHours - i) * 3600
  )
}

/** 小时序列裁到小时窗口内：停摆站保留的旧包可能带着几天前的小时桶，
 *  不裁会把「近 24 小时」的小时轴串到过去；顺带丢弃时钟偏差的未来桶。 */
export function clipHours(rows: BoardRow[], windowHours: number, now = Date.now()): BoardRow[] {
  const slots = hourSlots(windowHours, now)
  const from = slots[0]
  const to = slots[slots.length - 1]
  return rows.filter(r => r.hour >= from && r.hour <= to)
}

/**
 * 天序列按 7 天一窗折成周桶（范围起点锚定，与 new-api 的周标签一致）：
 * 桶时间戳取窗口起点，标签由 axisLabel 补区间。
 */
export function foldWeeks(rows: BoardRow[], days: number, now = Date.now()): BoardRow[] {
  const trimmed = filterDays(rows, days, now)
  const start = lastNDaysStart(days, now)
  const byWeek = new Map<number, BoardRow>()
  for (const r of trimmed) {
    const index = Math.floor((r.hour * 1000 - start) / (7 * DAY_MS))
    const weekStart = start + index * 7 * DAY_MS
    const key = weekStart / 1000
    const f = byWeek.get(key)
    if (f) {
      f.count += r.count
      f.tokens += r.tokens
      f.quota_usd += r.quota_usd
    } else {
      byWeek.set(key, { ...r, hour: key })
    }
  }
  return [...byWeek.values()].sort((a, b) => a.hour - b.hour)
}
