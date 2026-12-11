/**
 * Menu titles, keyed by `sys_menu.menu_name`.
 *
 * Checked by scripts/check-i18n-data.mjs against the backend seed: the
 * framework menus live in go-admin's config/db.sql and the nasub menus in the
 * migration chain, whose final live rows go-admin derives into
 * scripts/menu-seed.json (TestMenuSeedManifest). Every visible menu
 * (menu_type M or C -- the button rows are permission points and never
 * render) has a non-empty menu_name, which is what makes it usable as a key.
 * Buttons are absent on purpose.
 *
 * A menu the user created themselves has no entry here, and that is a normal
 * state, not a gap: lang/backend.ts falls back to the database title. Adding a
 * language means adding a file like this one -- no schema change, no backend
 * change.
 *
 * The comment on each line is the Chinese the database actually stores, so a
 * reviewer can check a translation without opening the SQL. Translations are
 * written to read as plain product names -- the words an English-speaking
 * operator would look for -- not as word-for-word renderings of the Chinese.
 */
export default {
  // ── 总览与账户 ─────────────────────────────────────────────
  OverviewDir: 'Overview & Account', // 总览与账户
  Dashboard: 'Dashboard', // 控制台

  // ── 系统管理 ───────────────────────────────────────────────
  Admin: 'System Admin', // 系统管理
  SysUserManage: 'Users', // 用户管理
  SysRoleManage: 'Roles', // 角色管理
  SysMenuManage: 'Menu Management', // 菜单管理
  SysApiManage: 'API Management', // 接口管理
  SysOperaLogManage: 'Operation Logs', // 操作日志
  SysConfigSet: 'Settings', // 参数设置

  // ── 配置与运维 ─────────────────────────────────────────────
  NaSubAdminOpsDir: 'Config & Ops', // 配置与运维
  NaSubAdminBroadcasts: 'Broadcasts', // 播报管理
  NaSubAdminModels: 'Model Configs', // 模型配置
  NaSubAdminSites: 'Sites', // 站点管理
  NaSubAdminChannelTypes: 'Channel Types', // 渠道分类
  NaSubAdminKeys: 'Supply Keys', // 密钥管理
  NaSubAdminChannels: 'Channels', // 渠道管理
  NaSubAdminLostChannels: 'Lost Channels', // 失联渠道
  NaSubAdminAnomalies: 'Channel Alerts', // 渠道预警
  NaSubAdminLogs: 'Request Logs', // 请求日志
  NaSubPortalRequestLogs: 'My Request Logs', // 请求日志
  NaSubPortalKeys: 'My Keys', // 密钥管理
  NaSubAdminSubSuppliers: 'Sub Suppliers', // 子供应商管理
  NaSubAdminDiscountGroups: 'Discount Groups', // 折扣分组
  NaSubAdminSuppliers: 'Suppliers', // 供应商管理
  NaSubAdminSettlements: 'Settlements', // 结算记录

  // ── 渠道（供应商工作台）───────────────────────────────────
  NaSubChannelDir: 'Channels', // 渠道
  NaSubPortalUploadKeys: 'Upload Keys', // 上传密钥
  NaSubPortalSubSuppliers: 'Sub Suppliers', // 子供应商
  NaSubPortalSettlements: 'My Settlements' // 结算记录
}
