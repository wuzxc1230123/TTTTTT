/**
 * Words that appear on more than one page.
 *
 * Kept small on purpose: an entry here that only one page uses is harder to
 * find than one sitting next to that page's other text, and
 * scripts/check-i18n-usage.mjs reports it as dead. Add a word here when the
 * second page needs it, not in anticipation.
 *
 * Every Chinese value must be byte-for-byte what the interface renders today --
 * PRD R5. The 309 Chinese assertions in the e2e suite are the check, and they
 * are not being touched.
 */
export default {
  confirm: '确定',
  cancel: '取消',
  notice: '提示',
  reset: '重置',
  search: '搜索',
  refresh: '刷新',
  actions: '操作',
  close: '关闭',
  empty: '暂无数据',
  selectPlaceholder: '请选择',
  loading: '加载中',

  // The product name as a message rather than a hardcoded string. The three
  // render sites (sidebar logo, login page, browser tab title) fall back to it
  // when sys_config carries no name; the Chinese value is byte-identical to the
  // string those sites hardcoded before.
  appName: 'AI 供应商系统',

  // The toolbar and row actions every list page repeats, and the column every
  // one of them ends with. All five admin pages migrated so far carry each of
  // these; sys-role and sys-config carry 导出 as well.
  add: '新增',
  edit: '修改',
  delete: '删除',
  export: '导出',
  createdAt: '创建时间',

  // The dialog footer's pair, which is NOT the same string as confirm/cancel
  // above: Element Plus's own message box renders 确定/取消, while the footer of
  // a two-character Chinese button is spaced by convention. The e2e suite
  // matches on both spellings, so collapsing them would change what renders.
  // English has no such convention, so both spellings translate to one word.
  dialogConfirm: '确 定',
  dialogCancel: '取 消',
  dialogBack: '上一步',

  // What the nasub list pages toast after a dialog save or a row delete, the
  // save button's word, and the row-delete popconfirm; the English tree
  // carries the same set.
  save: '保存',
  deleteConfirm: '确认删除？',
  addSuccess: '新增成功',
  editSuccess: '修改成功',
  deleteSuccess: '删除成功',

  // What utils/request.ts says when a request cannot be completed. They sit
  // here rather than in a module of their own because the interceptor has no
  // component instance and no page to belong to -- it speaks for every one of
  // them.
  systemNotice: '系统提示',
  relogin: '重新登录',
  sessionExpired: '登录状态已过期',
  sessionExpiredPrompt: '登录状态已过期，您可以继续留在该页面，或者重新登录',
  networkError: '服务器连接异常，请检查服务器！',
  // Shown after a server-side failure: the id the server's access log names the
  // request by, so a screenshot is enough to find the line.
  requestId: '请求号 {id}',

  // What the router guard reports when the menu cannot be built -- stores/
  // permission.ts throws it, src/permission.js turns it into a toast. Same
  // reason as the block above: the guard runs before any page exists.
  menuLoadFailed: '菜单数据加载异常',

  // Shown by components/AppNotInstalled when the menu names a component this
  // build does not contain. Same nature as menuLoadFailed above -- it belongs
  // to route resolution rather than to any one page, so there is no directory
  // under src/views for it to mirror.
  appNotInstalled: '该功能所属的应用未安装',

  // The guard's last resort, for a throw that carried no message of its own.
  // 'Has Error' is what renders today in both languages -- it is a placeholder
  // left in the original code, not copy, and R5 keeps the Chinese value equal
  // to what ships. Writing a real Chinese sentence here is a copy change, not a
  // translation, so it is deliberately left alone.
  unknownError: 'Has Error'
}
