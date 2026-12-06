import { test, expect } from '@playwright/test'
import { authenticate, installApiMocks, userInfo } from './fixtures'
import { captureBodies } from './support/crud'

/**
 * The role page: the list, the edit dialog (data scope, the menu tree, the
 * text fields) and the switch. The data-scope dialog these tests once covered
 * is gone with the department tree it picked from; the scope is a select in
 * the edit dialog now.
 */
test.describe('sys-role', () => {
  test.beforeEach(async({ context }) => {
    await authenticate(context)
  })

  test('lists roles', async({ page }) => {
    await installApiMocks(page)

    await page.goto('/#/admin/sys-role')
    await page.waitForSelector('.el-table')

    await expect(page.locator('.el-table__row')).toHaveCount(2)
    await expect(page.getByRole('cell', { name: '系统管理员' })).toBeVisible()
  })

  test('sends paging keys with the list request', async({ page }) => {
    const { calls } = await installApiMocks(page)

    await page.goto('/#/admin/sys-role')
    await page.waitForSelector('.el-table')

    expect(calls.role.list).toBeGreaterThan(0)
    const sent = calls.role.listQueries.at(-1) ?? ''
    expect(sent).toContain('pageIndex=1')
    expect(sent).toContain('pageSize=')
  })

  test('deleting a row asks first, then reloads', async({ page }) => {
    const { calls } = await installApiMocks(page)

    // The remove permission is granted only here: the shared fixtures omit it
    // because the app-shell spec proves v-permisaction hides the button
    // without it. Registered after installApiMocks, or its own getinfo route
    // -- registered later, so matched first -- answers instead.
    await page.route('**/api/v1/getinfo*', route => route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        code: 200,
        data: { ...userInfo.data, permissions: [...userInfo.data.permissions, 'admin:sysRole:remove'] }
      })
    }))

    await page.goto('/#/admin/sys-role')
    await page.waitForSelector('.el-table')
    const before = calls.role.list

    await page.getByRole('row', { name: /普通角色/ }).getByRole('button', { name: '删除' }).click()
    await page.locator('.el-message-box').getByRole('button', { name: '确定' }).click()

    await expect.poll(() => calls.role.remove).toBe(1)
    await expect.poll(() => calls.role.list).toBeGreaterThan(before)
  })

  test('saving an edit reaches the update endpoint', async({ page }) => {
    const { calls } = await installApiMocks(page)

    await page.goto('/#/admin/sys-role')
    await page.waitForSelector('.el-table')

    await page.getByRole('row', { name: /普通角色/ }).getByRole('button', { name: '修改' }).click()
    const dialog = page.getByRole('dialog').filter({ hasText: '修改角色' })
    await expect(dialog).toBeVisible()
    await dialog.getByRole('button', { name: '确 定' }).click()

    await expect.poll(() => calls.role.update).toBe(1)
    await expect(dialog).toBeHidden()
  })

  test('saving an edit hands back the menus the role came with', async({ page }) => {
    const { calls } = await installApiMocks(page)
    const bodies = await captureBodies(page, /\/api\/v1\/role\/\d+/, 'PUT')

    await page.goto('/#/admin/sys-role')
    await page.waitForSelector('.el-table')

    // 普通角色 holds 系统管理 (1) and not 用户管理 (2) under it. A linked tree
    // ticked the child along with the parent, and saving read that tick back:
    // the role left the dialog with a menu it was never given.
    await page.getByRole('row', { name: /普通角色/ }).getByRole('button', { name: '修改' }).click()
    const dialog = page.getByRole('dialog').filter({ hasText: '修改角色' })
    await expect(dialog).toBeVisible()
    await dialog.getByRole('button', { name: '确 定' }).click()

    await expect.poll(() => calls.role.update).toBe(1)
    expect(JSON.parse(bodies[0]).menuIds).toEqual([1])
  })

  test('ticking a folder reaches what is below it, and so does unticking it', async({ page }) => {
    const { calls } = await installApiMocks(page)
    const bodies = await captureBodies(page, /\/api\/v1\/role\/\d+/, 'PUT')

    await page.goto('/#/admin/sys-role')
    await page.waitForSelector('.el-table')

    await page.getByRole('row', { name: /普通角色/ }).getByRole('button', { name: '修改' }).click()
    const dialog = page.getByRole('dialog').filter({ hasText: '修改角色' })
    await expect(dialog).toBeVisible()
    const tree = dialog.locator('.el-tree')
    await tree.locator('.el-tree-node__expand-icon').first().click()

    // Held: 系统管理. Ticking its child adds the child alone; the parent is
    // already held, and nothing above a tick is ticked by the click itself.
    await tree.locator('.el-tree-node__content').nth(1).locator('.el-checkbox').click()
    await tree.locator('.el-tree-node__content').first().locator('.el-checkbox').click()

    await dialog.getByRole('button', { name: '确 定' }).click()
    await expect.poll(() => calls.role.update).toBe(1)
    expect(JSON.parse(bodies[0]).menuIds).toEqual([])
  })

  test('a new role is created with a data scope', async({ page }) => {
    const { calls } = await installApiMocks(page)
    const bodies = await captureBodies(page, /\/api\/v1\/role(\?|$)/, 'POST')

    await page.goto('/#/admin/sys-role')
    await page.waitForSelector('.el-table')

    // The endpoint rejects a role without one; the form used not to send it.
    await page.getByRole('button', { name: '新增' }).click()
    const dialog = page.getByRole('dialog').filter({ hasText: '添加角色' })
    await expect(dialog).toBeVisible()
    await dialog.getByPlaceholder('请输入角色名称').fill('新角色')
    await dialog.getByPlaceholder('请输入权限字符').fill('new_role')
    await dialog.getByRole('button', { name: '确 定' }).click()

    await expect.poll(() => calls.role.create).toBe(1)
    // A role starts narrow: widening it is a deliberate choice.
    expect(JSON.parse(bodies[0]).dataScope).toBe('5')
  })

  test('editing loads the record and locks the identity fields', async({ page }) => {
    await installApiMocks(page)

    await page.goto('/#/admin/sys-role')
    await page.waitForSelector('.el-table')

    await page.getByRole('row', { name: /普通角色/ }).getByRole('button', { name: '修改' }).click()

    const dialog = page.getByRole('dialog').filter({ hasText: '修改角色' })
    await expect(dialog).toBeVisible()
    await expect(dialog.getByPlaceholder('请输入角色名称')).toHaveValue('普通角色')
    // Renaming a role or its key would orphan the permissions already granted
    await expect(dialog.getByPlaceholder('请输入角色名称')).toBeDisabled()
    await expect(dialog.getByPlaceholder('请输入权限字符')).toBeDisabled()
  })

  test('the super admin is told there is nothing to assign', async({ page }) => {
    await installApiMocks(page)

    await page.goto('/#/admin/sys-role')
    await page.waitForSelector('.el-table')

    // roleKey 'admin' holds everything implicitly
    await page.getByRole('row', { name: /系统管理员/ }).getByRole('button', { name: '修改' }).click()

    const dialog = page.getByRole('dialog').filter({ hasText: '修改角色' })
    await expect(dialog).toContainText('系统超级管理员无需此操作')
  })

  test('toggling status asks first and reverts on cancel', async({ page }) => {
    await installApiMocks(page)

    await page.goto('/#/admin/sys-role')
    await page.waitForSelector('.el-table')

    const row = page.getByRole('row', { name: /普通角色/ })
    await row.locator('.el-switch').click()

    const confirm = page.locator('.el-message-box')
    await expect(confirm).toBeVisible()
    await confirm.getByRole('button', { name: '取消' }).click()

    // Put back, so the switch matches what the server still holds
    await expect(row.locator('.el-switch')).not.toHaveClass(/is-checked/)
  })
})
