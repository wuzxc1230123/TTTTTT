import { test, expect } from '@playwright/test'
import { authenticate, installApiMocks } from './fixtures'
import { json } from './support/crud'

/**
 * 工作台「渠道 · 子供应商」页（供应商自服务面）：菜单树给供应商挂
 * 「渠道 → 子供应商」；面板 = 清单（keyword/状态过滤，走工作台 GET
 * /nasub/portal/sub-suppliers，只回自己创建的）+ 工具栏「创建子供应商」
 * （POST 同路径，用户名/密码必填、昵称可选）+ 行内编辑（PUT :id，密码留
 * 空不改）+ 状态开关（POST :id/status）。与管理端子供应商页共用 handler，
 * 两个门各挂各的——本页的口径是「创建入口在工作台」。
 */

const supplierMenuTree = {
  code: 200,
  data: [
    {
      path: '/nasub-channel',
      component: 'Layout',
      visible: '0',
      menuName: 'NaSubChannelDir',
      title: '渠道',
      icon: 'swap',
      noCache: false,
      children: [
        {
          path: '/nasub/portal/sub-suppliers',
          component: '/nasub/portal/sub-suppliers/index',
          visible: '0',
          menuName: 'NaSubPortalSubSuppliers',
          title: '子供应商',
          icon: 'peoples',
          noCache: false,
          children: null
        }
      ]
    }
  ]
}

const subRows = [
  { id: 1, username: 'oper1', nickName: '子供一号', roleId: 3, roleName: '子供应商', enabled: true, createdAt: 1765300000 },
  { id: 2, username: 'oper2', nickName: '', roleId: 3, roleName: '子供应商', enabled: false, createdAt: 1765300100 }
]

test.describe('the portal sub-suppliers page', () => {
  test('renders the list for the supplier menu, creates a sub-supplier, and toggles one', async({ page, context }) => {
    await authenticate(context)
    await installApiMocks(page)
    // 具体路由后注册，压过 installApiMocks 的兜底（Playwright 逆序匹配）
    await page.route('**/api/v1/menurole*', async route => {
      await route.fulfill(json(supplierMenuTree))
    })
    const listCalls: string[] = []
    await page.route('**/api/v1/nasub/portal/sub-suppliers?*', async route => {
      listCalls.push(route.request().url())
      await route.fulfill(json({ code: 200, msg: 'ok', data: { list: subRows, count: 2 }}))
    })
    const creates: string[] = []
    await page.route('**/api/v1/nasub/portal/sub-suppliers', async route => {
      if (route.request().method() !== 'POST') return route.fallback()
      creates.push(route.request().postData() ?? '')
      await route.fulfill(json({ code: 200, msg: 'ok', data: { ...subRows[0], id: 9, username: 'newbie', nickName: '新人' }}))
    })
    const statusCalls: string[] = []
    await page.route('**/api/v1/nasub/portal/sub-suppliers/*/status', async route => {
      statusCalls.push(route.request().postData() ?? '')
      await route.fulfill(json({ code: 200, msg: 'ok', data: null }))
    })

    await page.goto('/#/nasub/portal/sub-suppliers')
    await page.waitForSelector('.sub-portal-panel')

    // 侧边栏挂出「渠道 → 子供应商」
    const menu = page.getByRole('menubar')
    await expect(menu).toContainText('渠道')
    await expect(menu).toContainText('子供应商')

    // 清单：走工作台端点（默认状态过滤 = 启用），两行数据齐列
    const panel = page.locator('.sub-portal-panel')
    await expect(panel.locator('.el-table__row')).toHaveCount(2)
    await expect(panel).toContainText('oper1')
    await expect(panel).toContainText('子供一号')
    expect(listCalls[0]).toContain('status=2')

    // 创建：弹窗填用户名/密码（昵称留空）→ 上送后弹窗收起、清单重拉
    await panel.getByRole('button', { name: /创建子供应商/ }).click()
    const dialog = page.locator('.el-dialog', { hasText: '创建子供应商' })
    await expect(dialog).toBeVisible()
    await dialog.getByRole('textbox', { name: '用户名' }).fill('newbie')
    await dialog.getByRole('textbox', { name: '密码' }).fill('pass1234')
    await dialog.getByRole('button', { name: /确\s*定/ }).click()
    await expect(dialog).not.toBeVisible()
    expect(creates).toHaveLength(1)
    expect(JSON.parse(creates[0])).toEqual({ username: 'newbie', nickName: undefined, password: 'pass1234' })
    expect(listCalls.length).toBeGreaterThan(1)

    // 启停：第二行（停用）开起来 → POST :id/status
    const row2 = panel.locator('.el-table__row').nth(1)
    await row2.locator('.el-switch').click()
    await expect.poll(() => statusCalls.length).toBe(1)
    expect(JSON.parse(statusCalls[0])).toEqual({ enabled: true })
  })
})
