import { test, expect } from '@playwright/test'
import { authenticate, installApiMocks } from './fixtures'
import { json } from './support/crud'

/**
 * 每日播报弹窗：跑马灯播报条退场后的新播报面。有未确认的生效播报，登录进
 * 布局就弹「今日播报」，点「确认」记账收摊；同一浏览器当天再进（reload）
 * 账本挡住，不再弹。
 */

const broadcasts = [
  { id: 1, title: '例行维护', content: '今晚 02:00-03:00 停机维护', enabled: true, createdAt: 1700000000 },
  { id: 2, title: '新模型上线', content: '', enabled: true, createdAt: 1700000100 }
]

const LEDGER_KEY = 'nasub.broadcast.confirmed'

test.describe('the daily broadcast dialog', () => {
  test('pops once on first visit, and Confirm keeps it quiet across a reload', async({ page, context }) => {
    await authenticate(context)
    await installApiMocks(page)
    // 具体路由后注册，压过 installApiMocks 的 **/api/v1/** 兜底（Playwright 逆序匹配）
    await page.route('**/api/v1/nasub/broadcasts/active*', async route => {
      await route.fulfill(json({ code: 200, msg: 'ok', data: { list: broadcasts }}))
    })

    await page.goto('/#/dashboard')
    await page.waitForSelector('.el-menu')

    // 常驻横幅不在了，弹窗顶上来，两条播报都列在窗里
    await expect(page.locator('.broadcast-bar')).toHaveCount(0)
    const dialog = page.locator('.el-dialog', { hasText: '今日播报' })
    await expect(dialog).toBeVisible()
    await expect(dialog).toContainText('例行维护')
    await expect(dialog).toContainText('新模型上线')

    // 点确认：弹窗收起，账本按今天 + 全部 id 落 localStorage
    await dialog.locator('button', { hasText: '确认' }).click()
    await expect(dialog).not.toBeVisible()
    const ledger = await page.evaluate(key => JSON.parse(localStorage.getItem(key) || 'null'), LEDGER_KEY)
    expect(ledger.day, '账本记的是今天').toBeTruthy()
    expect(ledger.ids).toEqual(expect.arrayContaining([1, 2]))

    // 当天再进（同浏览器同一份 localStorage）：不再弹
    await page.reload()
    await page.waitForSelector('.el-menu')
    await expect(page.locator('.el-dialog', { hasText: '今日播报' })).toHaveCount(0)
  })
})
