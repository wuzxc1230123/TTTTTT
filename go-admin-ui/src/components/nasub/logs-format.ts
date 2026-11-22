import type { LogRow } from '@/api/nasub'

/**
 * Cell helpers the log pages share (LogsPanel, ChannelLogsDialog) -- the
 * new-api log-table rendering: two-line cells (value over a muted sub-line),
 * stream speed, cache tokens and first-token latency read from log.other, and
 * the color thresholds that tone those numbers. Column layout stays with the
 * components; everything computed from a row lives here.
 */

/** The keys of log.other the cells read; new-api writes the rest for itself. */
export interface LogOther {
  cache_tokens?: number
  /** First response time in milliseconds (streaming first token). */
  frt?: number
  [key: string]: unknown
}

// Rows are re-rendered per keystroke on filter typing: parse each row's other
// once, keyed on the row object itself, not per cell.
const otherCache = new WeakMap<object, LogOther>()

export function parseLogOther(row: LogRow): LogOther {
  const hit = otherCache.get(row)
  if (hit) return hit
  let out: LogOther = {}
  if (row.other) {
    try {
      const v = JSON.parse(row.other)
      if (v && typeof v === 'object' && !Array.isArray(v)) out = v as LogOther
    } catch {
      // Not JSON: the cells just fall back to their top-level fields.
    }
  }
  otherCache.set(row, out)
  return out
}

/** Local `YYYY-MM-DD HH:mm:ss` -- one line, sortable to the eye like new-api's. */
export function fmtLogTime(unix: number): string {
  const d = new Date(unix * 1000)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

/** new-api's log types (model/log.go). Consume (2) is the everyday row, so it
 *  gets no badge -- only the exceptional types (top-up, error, ...) mark time. */
const LOG_TYPES: Record<number, { key: string; tag: 'success' | 'warning' | 'info' | 'danger' }> = {
  1: { key: 'typeTopup', tag: 'warning' },
  3: { key: 'typeManage', tag: 'warning' },
  4: { key: 'typeSystem', tag: 'info' },
  5: { key: 'typeError', tag: 'danger' }
}

export function logTypeMeta(type: number) {
  return LOG_TYPES[type] ?? null
}

/** Output tokens per second for a streamed call; null when it cannot speak. */
export function streamSpeed(row: LogRow): number | null {
  return row.is_stream && row.use_time > 0 && (row.completion_tokens || 0) > 0
    ? Math.round(row.completion_tokens / row.use_time)
    : null
}

/** Cached input tokens for the sub-line under the prompt/completion pair. */
export function cacheTokens(row: LogRow): number | null {
  const n = Number(parseLogOther(row).cache_tokens) || 0
  return n > 0 ? n : null
}

/** First token latency in seconds, from other.frt (ms); null when absent. */
export function frtSec(row: LogRow): number | null {
  const frt = Number(parseLogOther(row).frt) || 0
  return frt > 0 ? frt / 1000 : null
}

/** `12.0s`, or `2m 5s` once the seconds stop fitting -- new-api's format. */
export function fmtUseTime(sec: number): string {
  if (sec < 60) return `${sec.toFixed(1)}s`
  return `${Math.floor(sec / 60)}m ${Math.round(sec % 60)}s`
}

/** `$0.0304`, `$1.5` -- dollars with the trailing zeros trimmed, six decimals
 *  under a dollar so the small rows do not all read `$0`. */
export function fmtUsd(usd: number): string {
  if (!usd || usd <= 0) return '$0'
  const v = usd >= 1 ? usd.toFixed(4) : usd.toFixed(6)
  return '$' + v.replace(/(\.\d*?)0+$/, '$1').replace(/\.$/, '')
}

/** Cell tone for the timing bars -- new-api's thresholds. */
export type Tone = 'lg-ok' | 'lg-warn' | 'lg-bad'

export function frtTone(sec: number): Tone {
  return sec < 5 ? 'lg-ok' : sec < 10 ? 'lg-warn' : 'lg-bad'
}

export function durTone(row: LogRow): Tone {
  const s = row.use_time
  const c = row.completion_tokens || 0
  if (!(s > 0)) return 'lg-ok'
  // Short calls and non-streamed short outputs have no throughput to speak of:
  // tone on raw seconds, else on output tokens per second.
  if (c < 100) return s < 10 ? 'lg-ok' : s < 30 ? 'lg-warn' : 'lg-bad'
  const tps = c / s
  return tps >= 30 ? 'lg-ok' : tps >= 15 ? 'lg-warn' : 'lg-bad'
}

/** Stable per-name avatar color -- one hue per username, new-api style. */
export function avatarStyle(name: string): { backgroundColor: string } {
  let h = 0
  for (const ch of name) h = (h * 31 + (ch.codePointAt(0) ?? 0)) % 360
  return { backgroundColor: `hsl(${h}, 55%, 45%)` }
}

export function avatarText(name: string): string {
  return (name[0] || '?').toUpperCase()
}
