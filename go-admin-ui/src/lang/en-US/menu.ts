/**
 * Menu titles, keyed by `sys_menu.menu_name`.
 *
 * Generated against config/db.sql: every visible menu (menu_type M or C -- the
 * button rows are permission points and never render) has a non-empty, unique
 * menu_name, which is what makes it usable as a key. Buttons are absent on
 * purpose.
 *
 * A menu the user created themselves has no entry here, and that is a normal
 * state, not a gap: lang/backend.ts falls back to the database title. Adding a
 * language means adding a file like this one -- no schema change, no backend
 * change.
 *
 * The comment on each line is the Chinese the database actually stores, so a
 * reviewer can check a translation without opening the SQL.
 */
export default {
  Admin: 'System', // 系统管理
  SysUserManage: 'User Management', // 用户管理
  SysMenuManage: 'Menu Management', // 菜单管理
  SysRoleManage: 'Role Management', // 角色管理
  SysApiManage: 'API Management', // 接口管理
  SysConfigSet: 'Settings' // 参数设置
}
