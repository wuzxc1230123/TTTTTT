import { test, expect } from '@playwright/test'
import { authenticate, installApiMocks } from './fixtures'
import { json } from './support/crud'

/**
 * 管理端「配置与运维 · 子供应商」页（全量口径）：菜单树给管理员挂
 * 「配置与运维 → 子供应商」；面板 = 清单（keyword/状态过滤，走管理端 GET
 * /nasub/sub-suppliers——**所有人的**子供应商，谁建的都列）+ 创建者一列
 * 标归属（空值画「—」）+ 行内编辑（PUT :id，密码留空不改）+ 状态开关
 * （POST :id/status）。与管理端口径对应的是工作台自建口径（见
 * portal-sub-suppliers.spec.ts：只回自己创建的）；本页无创建入口。
 */

const adminMenuTree = {
  code: 200,
  data: [
    {
      path: '/nasub-admin',
      component: 'Layout',
      visible: '0',
      menuName: 'NaSubAdminDir',
      title: '配置与运维',
      icon: 'swap',
      noCache: false,
      children: [
        {
          path: '/nasub/admin/sub-suppliers',
          component: '/nasub/admin/sub-suppliers/index',
          visible: '0',
          menuName: 'NaSubAdminSubSuppliers',
          title: '子供应商',
          icon: 'peoples',
          noCache: false,
          children: null
        }
      ]
    }
  ]
}

// 两家的子供应商都进清单（管理端全量口径）；第三行建行人已删——归属列
// 画「—」
const subRows = [
  { id: 1, username: 'oper1', nickName: '子供一号', roleId: 3, roleName: '子供应商', creatorUsername: 'supp1', enabled: true, createdAt: 1765300000 },
  { id: 2, username: 'oper2', nickName: '', roleId: 3, roleName: '子供应商', creatorUsername: 'supp9', enabled: true, createdAt: 1765300100 },
  { id: 3, username: 'oper3', nickName: '孤儿账号', roleId: 3, roleName: '子供应商', creatorUsername: '', enabled: false, createdAt: 1765300200 }
]

test.describe('the admin sub-suppliers page', () => {
  test('renders everyone\'s sub-suppliers with creator column, and toggles one', async({ page, context }) => {
    await authenticate(context)
    await installApiMocks(page)
    // 具体路由后注册，压过 installApiMocks 的兜底（Playwright 逆序匹配）
    await page.route('**/api/v1/menurole*', async route => {
      await route.fulfill(json(adminMenuTree))
    })
    const listCalls: string[] = []
    await page.route('**/api/v1/nasub/sub-suppliers?*', async route => {
      const url = new URL(route.request().url())
      listCalls.push(route.request().url())
      // 服务端口径：status 过滤（2 启用 / 1 停用，空 = 全部）
      const status = url.searchParams.get('status') ?? ''
      const rows = subRows.filter(r => status === '' || (status === '2') === r.enabled)
      await route.fulfill(json({ code: 200, msg: 'ok', data: { list: rows, count: rows.length }}))
    })
    const statusCalls: string[] = []
    await page.route('**/api/v1/nasub/sub-suppliers/*/status', async route => {
      statusCalls.push(route.request().postData() ?? '')
      await route.fulfill(json({ code: 200, msg: 'ok', data: null }))
    })

    await page.goto('/#/nasub/admin/sub-suppliers')
    await page.waitForSelector('.sub-account-panel')

    // 侧边栏挂出「配置与运维 → 子供应商」
    const menu = page.getByRole('menubar')
    await expect(menu).toContainText('配置与运维')
    await expect(menu).toContainText('子供应商')

    // 清单：走管理端端点（默认状态过滤 = 启用），启用行齐列；创建者一列
    // 标归属（两家的都在 + 建行人已删画「—」的停在停用面不进默认过滤）
    const panel = page.locator('.sub-account-panel')
    const rows = panel.locator('.el-table__row')
    await expect(rows).toHaveCount(2)
    await expect(rows.nth(0)).toContainText('oper1')
    await expect(rows.nth(0)).toContainText('supp1')
    await expect(rows.nth(1)).toContainText('oper2')
    await expect(rows.nth(1)).toContainText('supp9')
    expect(listCalls[0]).toContain('status=2')

    // 管理端没有创建入口：工具栏无「创建子供应商」按钮
    await expect(panel.getByRole('button', { name: /创建子供应商/ })).toHaveCount(0)

    // 启停：别人建的行（oper2，creatorUsername=supp9）管理端也开关得动 →
    // POST /nasub/sub-suppliers/:id/status
    await rows.nth(1).locator('.el-switch').click()
    await expect.poll(() => statusCalls.length).toBe(1)
    expect(JSON.parse(statusCalls[0])).toEqual({ enabled: false })
  })
})
