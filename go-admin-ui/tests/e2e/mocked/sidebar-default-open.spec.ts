import { test, expect } from '@playwright/test'
import { authenticate, installApiMocks } from './fixtures'

/**
 * 所有菜单默认展开。
 *
 * default-openeds 只在 el-menu 创建那一刻被读一次，之后不再跟进菜单树——
 * 所以这里既断言首屏就是展开的，也断言折叠/展开侧边栏、手动收起目录之后
 * 状态符合"默认全开"的约定。 unique-opened（手风琴）已摘除：打开一个目录
 * 不许收起其余的。
 */
const twoRoots = {
  code: 200,
  data: [
    {
      path: '/admin',
      component: 'Layout',
      visible: '0',
      menuName: 'AdminRoot',
      title: '系统管理',
      icon: 'star',
      noCache: false,
      children: [
        {
          path: 'sys-user',
          component: '/admin/sys-user/index',
          visible: '0',
          menuName: 'SysUserManage',
          title: '用户管理',
          icon: 'user',
          noCache: false,
          children: null
        },
        {
          path: 'sys-role',
          component: '/admin/sys-role/index',
          visible: '0',
          menuName: 'SysRoleManage',
          title: '角色管理',
          icon: 'star',
          noCache: false,
          children: null
        }
      ]
    },
    {
      path: '/nasub',
      component: 'Layout',
      visible: '0',
      menuName: 'NasubRoot',
      title: '供货管理',
      icon: 'link',
      noCache: false,
      children: [
        {
          path: 'lost-channels',
          component: '/nasub/admin/lost-channels/index',
          visible: '0',
          menuName: 'NaSubAdminLostChannels',
          title: '失联渠道',
          icon: 'link',
          noCache: false,
          children: null
        },
        {
          path: 'pools',
          component: '/nasub/pools/index',
          visible: '0',
          menuName: 'NaSubPools',
          title: '站点管理',
          icon: 'star',
          noCache: false,
          children: null
        }
      ]
    }
  ]
}

/** Registered after installApiMocks, which is what makes it win: Playwright matches routes in reverse. */
const serveTwoRoots = (page: import('@playwright/test').Page) =>
  page.route('**/api/v1/menurole*', route => route.fulfill({
    status: 200,
    contentType: 'application/json',
    body: JSON.stringify(twoRoots)
  }))

test.describe('sidebar menus default to expanded', () => {
  test.beforeEach(async({ page, context }) => {
    await authenticate(context)
    await installApiMocks(page)
    await serveTwoRoots(page)
    await page.setViewportSize({ width: 1440, height: 900 })
  })

  test('every directory starts open, leaves visible without clicks', async({ page }) => {
    await page.goto('/#/admin/sys-user')
    await page.waitForSelector('.el-menu')

    await expect(page.locator('.sidebar-container .el-sub-menu.is-opened')).toHaveCount(2)
    for (const title of ['用户管理', '角色管理', '失联渠道', '站点管理']) {
      await expect(page.locator('.sidebar-container').getByText(title, { exact: true })).toBeVisible()
    }
  })

  test('closing one directory leaves the others open (no accordion)', async({ page }) => {
    await page.goto('/#/admin/sys-user')
    await page.waitForSelector('.el-menu')
    await expect(page.locator('.sidebar-container .el-sub-menu.is-opened')).toHaveCount(2)

    // 收起 系统管理：供货管理 必须仍是展开的
    await page.locator('.el-sub-menu__title', { hasText: '系统管理' }).click()
    await expect(page.locator('.sidebar-container .el-sub-menu', { hasText: '系统管理' }))
      .not.toHaveClass(/is-opened/)
    await expect(page.locator('.sidebar-container .el-sub-menu', { hasText: '供货管理' }))
      .toHaveClass(/is-opened/)

    // 再点开：两个都回到展开态
    await page.locator('.el-sub-menu__title', { hasText: '系统管理' }).click()
    await expect(page.locator('.sidebar-container .el-sub-menu.is-opened')).toHaveCount(2)
  })

  test('collapsing and expanding the rail restores the open state', async({ page }) => {
    await page.goto('/#/admin/sys-user')
    await page.waitForSelector('.el-menu')
    await expect(page.locator('.sidebar-container .el-sub-menu.is-opened')).toHaveCount(2)

    // 折叠成 54px 窄条：展开态被 el-menu 清空
    await page.locator('#hamburger-container').click()
    await expect(page.locator('.sidebar-container .el-menu--collapse')).toBeVisible()
    await expect(page.locator('.sidebar-container .el-sub-menu.is-opened')).toHaveCount(0)

    // 展开回来：默认的"全展开"要补回去
    await page.locator('#hamburger-container').click()
    await expect(page.locator('.sidebar-container .el-sub-menu.is-opened')).toHaveCount(2)
    await expect(page.locator('.sidebar-container').getByText('角色管理', { exact: true })).toBeVisible()
  })
})
