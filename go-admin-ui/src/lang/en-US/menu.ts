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
  // ── 顶级分组 ───────────────────────────────────────────────
  NaSubAdmin: 'Overview', // 总览与账户
  NaSubAdminChannelDir: 'Channels', // 渠道管理
  NaSubAdminBillingDir: 'Billing', // 消费与结算
  NaSubAdminOpsDir: 'Config & Ops', // 配置与运维
  Admin: 'System Admin', // 系统管理
  NaSubPortal: 'Channels', // 渠道管理(供应商门户)
  NaSubPortalBillingDir: 'Billing', // 消费与结算(供应商门户)
  NaSubPortalAccountDir: 'Overview', // 总览与账户(供应商门户)

  // ── 总览与账户 ─────────────────────────────────────────────
  NaSubUsers: 'Suppliers', // 供应商管理
  SysUserManage: 'Users', // 用户管理
  SysRoleManage: 'Roles', // 角色管理

  // ── 渠道管理 ───────────────────────────────────────────────
  NaSubAdminChannels: 'Channel List', // 渠道管理
  NaSubAdminUpload: 'Upload Keys', // 上传密钥
  NaSubTemplates: 'Channel Templates', // 渠道模板(隐藏)

  // ── 消费与结算 ─────────────────────────────────────────────
  NaSubSettlementLog: 'Settlement Logs', // 结账日志
  NaSubRateApplies: 'Rate Approvals', // 折扣审批
  NaSubAdminRequestLogs: 'Usage Logs', // 消费日志

  // ── 配置与运维 ─────────────────────────────────────────────
  NaSubTypeModels: 'Model Config', // 模型配置
  NaSubChannelGroups: 'Channel Groups', // 渠道分组
  NaSubPools: 'Sites', // 站点管理
  NaSubAdminProxyPool: 'Proxy Pools', // 代理池
  NaSubAdminLostChannels: 'Lost Channels', // 失联渠道
  NaSubAdminBroadcasts: 'Broadcasts', // 播报管理

  // ── 系统管理 ───────────────────────────────────────────────
  SysApiManage: 'API Management', // 接口管理
  SysConfigSet: 'Settings', // 参数设置
  SysMenuManage: 'Menu Management', // 菜单管理
  NaSubAdminAnomalies: 'Sync Anomalies', // 同步异常
  NaSubAdminAuditLogs: 'Operation Logs', // 操作日志

  // ── 供应商门户 ─────────────────────────────────────────────
  NaSubPortalUpload: 'Add Supply', // 添加供货
  NaSubPortalChannels: 'My Channels', // 我的渠道
  NaSubPortalRateApplies: 'Rate Requests', // 折扣申请
  NaSubPortalRequestLogs: 'Usage Logs', // 消费日志
  NaSubPortalSubs: 'Sub-Suppliers' // 子供应商管理
}
