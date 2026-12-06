import path from 'path'
import { isExternal } from '@/utils/validate'

/**
 * 侧边栏渲染时读取的那部分路由记录；stores/permission.ts 的 AppRoute 满足它。
 *
 * @typedef {Object} SidebarRoute
 * @property {string} path
 * @property {boolean} [hidden]
 * @property {boolean} [alwaysShow]
 * @property {boolean} [noShowingChildren]
 * @property {SidebarRoute[]|null} [children]
 */

/**
 * 菜单项在 el-menu 里的 index：把自身 path 接到父级传下来的 base-path 上，
 * 任一侧是外链地址则原样返回。
 *
 * SidebarItem 的 resolvePath 就是它。子菜单的 index 必须与 SidebarItem 交给
 * el-sub-menu 的那一个逐字相同，所以路径拼接只此一处。
 *
 * @param {string} basePath
 * @param {string} routePath
 * @returns {string}
 */
export function resolveMenuPath(basePath, routePath) {
  if (isExternal(routePath)) return routePath
  if (isExternal(basePath)) return basePath
  return path.resolve(basePath, routePath)
}

/**
 * 路由是否被画成一行可点的菜单项（替它的子路由出头），而不是装着子路由的
 * 子菜单。
 *
 * 判定与 SidebarItem 模板上那个 v-if 一致：唯一可见的子路由自己不再带子
 * 路由，或者父级根本没有可显示的子路由（父级自己顶上）；alwaysShow 则强画
 * 作子菜单。注意 children 是空数组时并不算"不带子路由"——generaMenu 给每个
 * 路由都写了 children: []，单子路由的目录因此照常画成两层。
 *
 * 这是一份镜像而不是共用：SidebarItem 的判定在渲染途中顺带产出
 * onlyOneChild，抽不出来。tests/unit/layout/sidebar.spec.ts 拿同一批路由树
 * 挂载真实的侧边栏，两边一旦分叉它就失败。
 *
 * @param {SidebarRoute} item
 * @returns {boolean}
 */
export function rendersAsMenuItem(item) {
  if (item.alwaysShow) return false
  const showing = (item.children || []).filter(child => !child.hidden)
  if (showing.length === 0) return true
  if (showing.length > 1) return false
  const only = showing[0]
  return !only.children || !!only.noShowingChildren
}

/**
 * 侧边栏会渲染的每一个子菜单的 index，外层在前——交给 el-menu 的
 * default-openeds，让所有目录一进来就是展开的。
 *
 * default-openeds 只在 el-menu 创建那一刻被读一次，所以要赶在那之前从路由
 * 树上算出来，不能等各个子菜单挂载后再收集。
 *
 * @param {SidebarRoute[]} routes
 * @returns {string[]}
 */
export function submenuIndexes(routes) {
  const indexes = []
  const walk = (item, basePath) => {
    if (item.hidden || rendersAsMenuItem(item)) return
    indexes.push(resolveMenuPath(basePath, item.path))
    for (const child of item.children || []) {
      walk(child, resolveMenuPath(basePath, child.path))
    }
  }
  routes.forEach(route => walk(route, route.path))
  return indexes
}
