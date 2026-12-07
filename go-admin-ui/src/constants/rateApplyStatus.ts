/**
 * 折扣申请状态的展示映射（工作台「折扣申请」与后台「折扣审批」共用）。
 * 数值与后端 rateapplies 的 status 一致：1 待审批 / 2 通过 / 3 驳回 / 4 已作废。
 * 两页各写一份曾经过期——配色与文案改一处另一处不知道。
 */

/** 状态 → i18n 键（nasub.rates.*）。 */
export function rateApplyStatusKey(status: number): string {
  if (status === 2) return 'nasub.rates.approved'
  if (status === 3) return 'nasub.rates.rejected'
  if (status === 4) return 'nasub.rates.voided'
  return 'nasub.rates.pending'
}

/** 状态 → el-tag type。 */
export function rateApplyStatusTag(status: number): 'success' | 'danger' | 'info' | 'warning' {
  if (status === 2) return 'success'
  if (status === 3) return 'danger'
  if (status === 4) return 'info'
  return 'warning'
}
