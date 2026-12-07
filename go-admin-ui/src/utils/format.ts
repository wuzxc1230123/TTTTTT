/**
 * 时间展示的统一出口。nasub 页面曾经各自复制同一段实现、另有几处直接
 * toLocaleString()——同一列时间两种长相。都改从这里拿。
 */

/** 时间戳 → YYYY-MM-DD HH:mm（结算/台账时间都只记到分钟）。空值返回空串。 */
export function fmtMinute(v: number | string | Date): string {
  if (!v) return ''
  const d = new Date(v)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

/** 同上但带秒（审计日志的落库时间记到秒）。 */
export function fmtSecond(v: number | string | Date): string {
  if (!v) return ''
  const d = new Date(v)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

/** 折扣/汇率的统一展示：最多四位小数、去掉尾零（0.3000 → 0.3），1 原样。
 *  此前 admin 侧多处直接渲染裸 float（0.30000000000000004 会漏到界面上）。 */
export function formatRate(v: number | null | undefined): string {
  if (v === null || v === undefined || Number.isNaN(v)) return '—'
  return String(Number(Number(v).toFixed(4)))
}

/** 金额的统一展示：固定五位小数（nasub 资金列的存储口径），空值 '—'。 */
export function money(v: number | null | undefined): string {
  if (v === null || v === undefined || Number.isNaN(v)) return '—'
  return Number(v).toFixed(5)
}
