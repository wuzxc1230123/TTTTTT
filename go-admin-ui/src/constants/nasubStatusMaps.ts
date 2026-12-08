/**
 * nasub 领域状态 → 展示（i18n 键 + el-tag type）的静态映射集中地。
 *
 * 与 rateApplyStatus.ts 同一口径：数值/枚举与后端约定一致，文案键指向
 * lang/{zh-CN,en-US}/nasub.ts。只收「状态机」型映射——数值→含义的契约
 * 值得一处可查；一次性的布尔/阈值配色三元（成功/失败、次数阈值）留在
 * 各页模板里，不值得为一行配色加一层间接。
 */

/** el-tag 的 type 字面量（集中别名，映射函数签名引用它）。 */
export type NasubTagType = 'primary' | 'success' | 'warning' | 'danger' | 'info'

// ── 供应商类型（sys_user 侧 p.level）：1 供应商 / 2 总代 / 3 子供应商 ──
// 0 = 旧数据按供应商读。
export function supplierLevelKey(level: number): string {
  return level === 2 ? 'nasub.users.level2' : level === 3 ? 'nasub.users.level3' : 'nasub.users.level1'
}
export function supplierLevelTag(level: number): NasubTagType {
  return level === 2 ? 'warning' : level === 3 ? 'info' : 'primary'
}

// ── 生效折扣的来路（nasub_user_rate.source）：0 分组价 / 1 申请审批 /
// 2 管理员设定 / 3 总代家族折扣 ──
export function rateSourceKey(s: number): string {
  return s === 1 ? 'nasub.userRates.srcApply'
    : s === 2 ? 'nasub.userRates.srcAdmin'
      : s === 3 ? 'nasub.userRates.srcFamily'
        : 'nasub.userRates.srcGroup'
}
export function rateSourceTag(s: number): NasubTagType {
  return s === 1 ? 'primary'
    : s === 2 ? 'warning'
      : s === 3 ? 'danger'
        : 'info'
}

// ── 失联来源（投放同步推导）：push_pending 推送未送达 / external 站点外部
// 变更 / auto_disabled 自动停用 / batch_diverged 与批次意图分叉 / key_stale
// 换钥未送达（其余全收敛，只剩仍在跑旧钥的站点）──
export function lostSourceKey(s: string): string {
  const key = ({ push_pending: 'sourcePushPending', external: 'sourceExternal',
    auto_disabled: 'sourceAutoDisabled', batch_diverged: 'sourceBatchDiverged',
    key_stale: 'sourceKeyStale' } as Record<string, string>)[s]
  return `nasub.channels.${key || 'sourceUnknown'}`
}
export function lostSourceTag(s: string): NasubTagType {
  switch (s) {
    case 'push_pending': return 'warning'
    case 'external': return 'danger'
    case 'batch_diverged': return 'primary'
    case 'key_stale': return 'danger'
    default: return 'info'
  }
}

// ── 代理池协议配色：socks 系一色、http 系一色，扫一眼能分出池子构成 ──
export function proxySchemeTag(scheme: string): NasubTagType {
  return scheme === 'http' || scheme === 'https' ? 'success' : 'primary'
}
