/**
 * The operation-log page under 系统管理: a read-only audit list with a detail
 * dialog. Request bodies are masked on the Go side before they land in the
 * table -- the caption says so, because a masked value that looks like a bug
 * otherwise reads as one.
 */
export default {
  // ── Search ──────────────────────────────────────────────────────
  operator: '操作者',
  operatorPlaceholder: '请输入操作者',
  url: '地址',
  urlPlaceholder: '请输入地址',

  // ── Columns / filters ──────────────────────────────────────────
  status: '状态',
  all: '全部',
  success: '成功',
  failure: '失败',

  time: '操作时间',
  latency: '耗时',
  detail: '详情',
  detailTitle: '日志详情',
  param: '请求内容（敏感字段已打码）',
  result: '返回值',
  empty: '（无）'
}
