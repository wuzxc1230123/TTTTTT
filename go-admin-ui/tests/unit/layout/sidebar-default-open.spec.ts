import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { createPinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'
import Sidebar from '@/layout/components/Sidebar/index.vue'
import { useAppStore } from '@/stores/app'
import { usePermissionStore } from '@/stores/permission'
import {
  rendersAsMenuItem, resolveMenuPath, submenuIndexes
} from '@/layout/components/Sidebar/submenuIndexes'

/**
 * 侧边栏「所有菜单默认展开」。
 *
 * submenuIndexes 在 el-menu 创建那一刻把每个目录的 index 交给
 * default-openeds；它与 SidebarItem 的渲染判定（rendersAsMenuItem 镜像
 * hasOneShowingChild 的模板条件）必须一致——哪边分叉，这里挂真实侧边栏的
 * 用例就会失败。
 */

/** 与 e2e fixtures 的菜单树同构：两个目录根，各带两个叶子。 */
const menuTree = [
  {
    path: '/admin',
    meta: { title: '系统管理', icon: 'star' },
    children: [
      { path: 'sys-user', meta: { title: '用户管理', icon: 'user' }, children: [] },
      { path: 'sys-role', meta: { title: '角色管理', icon: 'star' }, children: [] }
    ]
  },
  {
    path: '/nasub',
    meta: { title: '供货管理', icon: 'link' },
    children: [
      { path: 'lost-channels', meta: { title: '失联渠道', icon: 'link' }, children: [] },
      { path: 'pools', meta: { title: '站点管理', icon: 'star' }, children: [] }
    ]
  }
]

/** 两层嵌套：目录里套目录再套叶子（菜单管理里用户自建的形状）。 */
const nestedTree = [
  {
    path: '/top',
    meta: { title: '顶层' },
    children: [
      { path: 'leaf', meta: { title: '直属叶子' }, children: [] },
      {
        path: '/maint',
        meta: { title: '维护目录' },
        children: [
          { path: '/top/role', meta: { title: '角色' }, children: [] },
          { path: '/top/api', meta: { title: '接口' }, children: [] }
        ]
      }
    ]
  }
]

describe('submenuIndexes 纯函数', () => {
  it('resolveMenuPath 拼接父子路径，外链原样返回', () => {
    expect(resolveMenuPath('/admin', 'sys-user')).toBe('/admin/sys-user')
    // 子路由写绝对路径时以它为准（path.resolve 语义，与 SidebarItem 一致）
    expect(resolveMenuPath('/admin', '/maint')).toBe('/maint')
    expect(resolveMenuPath('/admin', 'https://a.com/x')).toBe('https://a.com/x')
    expect(resolveMenuPath('https://a.com', 'x')).toBe('https://a.com')
  })

  it('rendersAsMenuItem 与 SidebarItem 模板条件一致', () => {
    // 无可见子路由：父级自己顶上，画成一行菜单项
    expect(rendersAsMenuItem({ path: '/x', children: [] })).toBe(true)
    expect(rendersAsMenuItem({ path: '/x', children: null })).toBe(true)
    // 唯一可见子路由没有 children 属性（constantRoutes 的叶子形状）：子路由出头
    expect(rendersAsMenuItem({
      path: '/x', children: [{ path: 'y' }]
    })).toBe(true)
    // 唯一可见子路由带 children: []（generaMenu 给每个叶子都写了空数组，
    // 模板 !children 对空数组为 false）：仍画子菜单——单子目录正是
    // "默认展开"要照顾的形状
    expect(rendersAsMenuItem({
      path: '/x', children: [{ path: 'y', children: [] }]
    })).toBe(false)
    // 唯一可见子路由自己还有子路由：仍画子菜单（两层嵌套）
    expect(rendersAsMenuItem({
      path: '/x', children: [{ path: 'y', children: [{ path: 'z', children: [] }] }]
    })).toBe(false)
    // 两个以上可见子路由：子菜单
    expect(rendersAsMenuItem({ path: '/x', children: [{ path: 'y' }, { path: 'z' }] })).toBe(false)
    // 隐藏子路由不参与计数
    expect(rendersAsMenuItem({
      path: '/x', children: [{ path: 'y', hidden: true }, { path: 'z' }]
    })).toBe(true)
    // alwaysShow 强制画子菜单，即使只有一个可见子路由
    expect(rendersAsMenuItem({
      path: '/x', alwaysShow: true, children: [{ path: 'y', children: [] }]
    })).toBe(false)
  })

  it('收集每个会被渲染的子菜单 index，外层在前', () => {
    expect(submenuIndexes(menuTree)).toEqual(['/admin', '/nasub'])
    // 两层嵌套：两层都收，外层在前；子路由写绝对路径时以它为准
    // （path.resolve 语义，与 SidebarItem 的 resolvePath 一致）
    expect(submenuIndexes(nestedTree)).toEqual(['/top', '/maint'])
    // 隐藏整棵子树不收
    expect(submenuIndexes([
      { path: '/hide', hidden: true, children: [{ path: 'x', children: [] }] },
      ...menuTree
    ])).toEqual(['/admin', '/nasub'])
    // 空菜单 → 空清单
    expect(submenuIndexes([])).toEqual([])
  })
})

describe('侧边栏默认展开', () => {
  // Sidebar 的 activeMenu 读 this.$route：挂一个 memory-history 路由即可
  async function mountSidebar(routes: unknown[]) {
    const pinia = createPinia()
    usePermissionStore(pinia).setSidebarRouters(routes as never)
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/:pathMatch(.*)*', component: { template: '<div/>' }}]
    })
    router.push('/admin/sys-user')
    await router.isReady()
    return mount(Sidebar, { global: { plugins: [ElementPlus, pinia, router] }})
  }

  it('default-openeds 拿到全部目录，DOM 一进来就是 is-opened', async() => {
    const wrapper = await mountSidebar([
      { path: '/dashboard', children: [{ path: 'dashboard', meta: { title: '首页' }}] },
      ...menuTree
    ])
    expect(wrapper.findComponent({ name: 'ElMenu' }).props('defaultOpeneds'))
      .toEqual(['/admin', '/nasub'])
    expect(wrapper.findAll('.el-sub-menu.is-opened')).toHaveLength(2)
    // 叶子不经任何点击即可见
    for (const title of ['用户管理', '角色管理', '失联渠道', '站点管理']) {
      expect(wrapper.text()).toContain(title)
    }
  })

  it('两层嵌套的目录同样默认展开', async() => {
    const wrapper = await mountSidebar(nestedTree)
    expect(wrapper.findAll('.el-sub-menu.is-opened')).toHaveLength(2)
    expect(wrapper.text()).toContain('角色')
  })

  it('没有目录时 default-openeds 为空', async() => {
    const wrapper = await mountSidebar([
      { path: '/dashboard', children: [{ path: 'dashboard', meta: { title: '首页' }}] }
    ])
    expect(wrapper.findComponent({ name: 'ElMenu' }).props('defaultOpeneds')).toEqual([])
    expect(wrapper.findAll('.el-sub-menu')).toHaveLength(0)
  })

  it('折叠再展开后恢复全展开', async() => {
    const pinia = createPinia()
    usePermissionStore(pinia).setSidebarRouters(menuTree as never)
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/:pathMatch(.*)*', component: { template: '<div/>' }}]
    })
    router.push('/admin/sys-user')
    await router.isReady()
    const wrapper = mount(Sidebar, { global: { plugins: [ElementPlus, pinia, router] }})

    const app = useAppStore(pinia)
    // 折叠（el-menu 清空展开态）
    app.toggleSideBar()
    await wrapper.vm.$nextTick()
    await wrapper.vm.$nextTick()
    expect(wrapper.findAll('.el-sub-menu.is-opened')).toHaveLength(0)

    // 展开回来：默认的"全展开"要补回去（补开不得因个别 index 未登记而中断）
    app.toggleSideBar()
    for (let i = 0; i < 5; i++) await wrapper.vm.$nextTick()
    await new Promise(resolve => setTimeout(resolve, 450))
    await wrapper.vm.$nextTick()
    expect(wrapper.findAll('.el-sub-menu.is-opened')).toHaveLength(2)
  })
})
