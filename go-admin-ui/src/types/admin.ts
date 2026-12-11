/**
 * Domain types for the admin module.
 *
 * Fields are named as the Go side sends them. Most are optional because the
 * list endpoint returns a subset of what the detail endpoint does, and the same
 * type describes a row, a loaded record and a form being filled in.
 */

/** A user, as returned by /api/v1/sys-user. */
export interface SysUser {
  userId?: number
  username?: string
  nickName?: string
  password?: string
  phone?: string
  email?: string
  sex?: string
  /** '1' disabled, '2' enabled. A string, not a boolean -- the backend's choice. */
  status?: string
  avatar?: string
  remark?: string
  deptId?: number
  postId?: number
  roleId?: number
  dept?: { deptId?: number, deptName?: string }
  createdAt?: string
}

/** Filters the user list accepts, on top of the paging keys. */
export interface SysUserQuery {
  username?: string
  phone?: string
  status?: string
  /** Set by clicking the department tree, in the `/id/` path form the API wants. */
  deptId?: string
}

/**
 * A role. `dataScope`/`deptIds` describe the department-scope grant, whose
 * admin UI is gone; the backend still accepts the fields, so forms pass them
 * through untouched.
 */
export interface SysRole {
  roleId?: number
  roleName?: string
  roleKey?: string
  roleSort?: number
  dataScope?: string
  status?: string
  remark?: string
  menuIds?: number[]
  deptIds?: number[]
  createdAt?: string
}

export interface SysRoleQuery {
  roleName?: string
  roleKey?: string
  status?: string
}

/** A menu entry. The route table is generated from these; see stores/permission. */
export interface SysMenu {
  menuId?: number
  menuName?: string
  parentId?: number
  /** 'M' directory, 'C' page, 'F' button-level permission. */
  menuType?: string
  path?: string
  component?: string
  icon?: string
  sort?: number
  /** '0' shown, anything else hidden. Compared loosely -- the backend sends strings. */
  visible?: string
  isFrame?: string
  noCache?: boolean
  /** Permission code, in the 模块:资源:操作 form. */
  permission?: string
  /** Display title, which is what the tree shows -- menuName is the route name. */
  title?: string
  action?: string
  /** Ids of the backend routes this menu grants; `sysApi` is the same set, expanded. */
  apis?: number[]
  sysApi?: SysApi[]
  children?: SysMenu[]
  createdAt?: string
}

export interface SysMenuQuery {
  /** The tree is searched by display title, not by route name. */
  title?: string
  menuName?: string
  visible?: string
}

/** A registered backend route, managed under 接口管理. */
export interface SysApi {
  id?: number
  path?: string
  handle?: string
  title?: string
  type?: string
  action?: string
  createdAt?: string
}

export interface SysApiQuery {
  title?: string
  path?: string
  action?: string
  /** 'SYS' for infrastructure routes, 'BUS' for the grantable ones. */
  type?: string
}

/** 一条操作日志（sys_opera_log）：框架字段 title/method 运行时未填，不必出现在页面。 */
export interface SysOperaLog {
  id?: number
  operName?: string
  requestMethod?: string
  operUrl?: string
  operIp?: string
  /** '1' 成功 / '2' 失败（业务状态，非 HTTP 码） */
  status?: string
  operTime?: string
  /** 请求体前 32KB，敏感字段写入侧已打码 */
  operParam?: string
  /** 响应体，落库截断 100 字符 */
  jsonResult?: string
  /** time.Duration 文本，如 "12.5ms" */
  latencyTime?: string
  userAgent?: string
  createdAt?: string
}

export interface SysOperaLogGetPageReq {
  operName?: string
  operUrl?: string
  /** '' 全部 / '1' 成功 / '2' 失败 */
  status?: string
  /** 操作时间窗（unix 秒，左闭右开，均可省） */
  start?: number
  end?: number
}
