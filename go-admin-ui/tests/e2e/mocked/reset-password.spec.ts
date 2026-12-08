import { test, expect } from '@playwright/test'
import { authenticate, installApiMocks } from './fixtures'

/**
 * 修改密码入口收进头像下拉：个人中心条目退场，修改密码弹窗登场。
 *
 * 弹窗必须亮出登录账号（改的是谁的密码，一眼可查），三条口令按个人中心
 * 页签同一套校验，落到 PUT /api/v1/user/pwd/set。导航栏头像旁同时亮出
 * 登录账号——账号是谁不再只有点头像才知道。
 */

test.describe('change password from the avatar dropdown', () => {
  test('navbar shows the account, 个人中心 is gone, and the dialog lands on pwd/set', async({ page, context }) => {
    await authenticate(context)
    const { calls } = await installApiMocks(page)

    await page.goto('/#/admin/sys-role')
    await page.waitForSelector('.el-menu')

    // 头像旁亮出登录账号（getinfo mock 的 userName）
    await expect(page.locator('.avatar-wrapper .user-account')).toHaveText('e2e-admin')

    // 下拉里是修改密码，个人中心不复存在
    await page.hover('.avatar-container')
    const items = page.locator('.el-dropdown-menu__item')
    await expect(items.filter({ hasText: '修改密码' })).toHaveCount(1)
    await expect(items.filter({ hasText: '个人中心' })).toHaveCount(0)

    await items.filter({ hasText: '修改密码' }).click()

    const dialog = page.locator('.el-dialog', { hasText: '修改密码' })
    await expect(dialog).toBeVisible()

    // 登录账号一行来自 getinfo 的 userName
    await expect(dialog.locator('.reset-pwd-account')).toHaveText('e2e-admin')

    // 校验先挡一道：两次输入不一致时不落接口
    const inputs = dialog.locator('input[type="password"]')
    await inputs.nth(0).fill('oldPass123')
    await inputs.nth(1).fill('newPass123')
    await inputs.nth(2).fill('different456')
    await dialog.locator('button', { hasText: '确 定' }).click()
    await expect(dialog.locator('.el-form-item__error').filter({ hasText: '两次输入的密码不一致' })).toBeVisible()
    expect(calls.extra.pwdSet, '校验不过不落接口').toBe(0)

    // 改一致后落 PUT /api/v1/user/pwd/set
    await inputs.nth(2).fill('newPass123')
    await dialog.locator('button', { hasText: '确 定' }).click()
    await expect(page.locator('.el-message', { hasText: '密码修改成功' })).toBeVisible()

    expect(calls.extra.pwdSet).toBe(1)
    const body = JSON.parse(calls.extra.pwdSetBody || '{}')
    expect(body).toEqual({ oldPassword: 'oldPass123', newPassword: 'newPass123' })

    // 成功后弹窗收起
    await expect(dialog).not.toBeVisible()
  })
})
