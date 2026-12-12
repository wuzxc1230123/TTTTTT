import { i18n, currentLocale } from '@/lang'

/**
 * 控制台指标卡的展示口径：中文习惯的万/亿缩写（英文界面用 B/M/K）、美元
 * 金额与计数。纯函数；单位后缀读自语言包（zh-CN 对齐参考看板的
 * 2,900.92万 / 6.79亿）。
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
 *  6 位小数——测试站的消耗只有 $0.0003 一档，两位小数会把它抹成 $0.00。 */
export function formatUsd(n: number): string {
  if (!Number.isFinite(n)) return '$0.00'
  if (n !== 0 && Math.abs(n) < 0.01) return '$' + thousandsRound(n, 6)
  return '$' + thousandsRound(n, 2)
}

/** 千分位整数（请求数这类计数）。 */
export function formatCount(n: number): string {
  if (!Number.isFinite(n)) return '0'
  return thousandsRound(n, 0)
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
