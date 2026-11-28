import { test, expect } from '@playwright/test'
import { authenticate, installApiMocks } from './fixtures'
import { json } from './support/crud'

/**
 * The landing page everyone sees after signing in: the platform data board.
 * Its numbers come from one cached-package endpoint the page polls (the
 * worker syncs the sites; the page never does), so what matters here is the
 * cards rendering from that package, the distribution chart drawing, and the
 * site switch staying client-side — zero extra board fetches.
 */
test.describe('the dashboard (platform board)', () => {
  let boardFetches: number

  test.beforeEach(async({ page, context }) => {
    boardFetches = 0
    await authenticate(context)
    await installApiMocks(page)
    await page.setViewportSize({ width: 1440, height: 900 })
    page.on('request', request => {
      if (request.url().includes('/nasub/board')) boardFetches++
    })
    await page.goto('/#/dashboard')
    await expect(page.locator('.board-panel')).toBeVisible({ timeout: 15000 })
  })

  test('renders the six metric cards from the cached package', async({ page }) => {
    // 万/亿缩写是展示口径的一部分（对齐参考看板）：34.56万 / $131,743.48 / 24.98亿。
    await expect(page.locator('.stat-card')).toHaveCount(6)
    await expect(page.locator('.stat-card').nth(0)).toContainText('34.56万')
    await expect(page.locator('.stat-card').nth(1)).toContainText('$131,743.48')
    await expect(page.locator('.stat-card').nth(2)).toContainText('24.98亿')
    await expect(page.locator('.stat-card').nth(5)).toContainText('3,714')
  })

  test('draws the spend distribution chart', async({ page }) => {
    // echarts 是动态加载的懒 chunk；轴标签来自 mock 包的两个小时桶。
    await expect(page.locator('.board-chart canvas')).toBeVisible({ timeout: 15000 })
    await expect(page.locator('.chart-card')).toContainText('总计')
  })

  test('switching a site is client-side: no extra board fetch', async({ page }) => {
    const before = boardFetches
    await page.locator('.site-select').click()
    await page.getByRole('option', { name: /主站/ }).click()
    // The single-site view shows that site's own numbers (fixture: 主站 rpm 2,030)。
    await expect(page.locator('.stat-card').nth(3)).toContainText('2,030')
    await expect(page.locator('.site-select')).toContainText('主站')
    expect(boardFetches).toBe(before)
  })

  test('marks the offline site in the selector', async({ page }) => {
    await page.locator('.site-select').click()
    await expect(page.getByRole('option', { name: /备用站/ })).toContainText('离线')
    await page.keyboard.press('Escape')
  })

  test('the timeline switches granularity without extra board fetches', async({ page }) => {
    // new-api 口径：小时默认近 24 小时（档位 24/36/48），切天联动近 7 天。
    // 切换纯前端聚合，board 请求仍是初始的 1 次（echarts 画在 canvas 里，
    // 轴标签进不了 DOM，所以用范围选择器的状态证粒度切换）。
    const before = boardFetches
    // el-radio-button 的原生 input 被样式 span 覆盖，点可见的 inner 文本
    const toggleLabel = (text: string) =>
      page.locator('.chart-toggles .el-radio-button__inner').filter({ hasText: text }).first()
    const rangeSelect = page.locator('.range-select input')
    await toggleLabel('天').click()
    await page.waitForTimeout(800)
    expect(boardFetches).toBe(before)
    await expect(rangeSelect).toBeEnabled()
    await toggleLabel('小时').click()
    await page.waitForTimeout(500)
    await expect(rangeSelect).toBeEnabled()
    await expect(page.locator('.range-select')).toContainText('近 24 小时')
    expect(boardFetches).toBe(before)
  })

  test('the hour view clips buckets beyond the selected window', async({ page }) => {
    // 停摆站续传的旧包带着几天前的小时桶：小时档必须裁掉窗口外的桶——
    // 总计只数窗口内的 $4+$3=$7，$99 的旧桶不得计入。
    const hourNow = Math.floor(Date.now() / 1000 / 3600) * 3600
    await page.route('**/api/v1/nasub/board*', async route => {
      await route.fulfill(json({ code: 200, msg: 'ok', data: {
        generated_at: 1, unchanged: false,
        package: {
          generated_at: 1, window_hours: 48,
          sites: [{
            pool_id: 1, name: '主站', up: true, stale: false,
            requests: 3, tokens: 3, quota_usd: 7, rpm: 0, tpm: 0, online_accounts: 0,
            series: [
              { hour: hourNow - 72 * 3600, model: 'gpt-5.1', count: 1, tokens: 1, quota_usd: 99 },
              { hour: hourNow - 2 * 3600, model: 'gpt-5.1', count: 1, tokens: 1, quota_usd: 4 },
              { hour: hourNow, model: 'claude-sonnet-4-5', count: 1, tokens: 1, quota_usd: 3 }
            ],
            daily: []
          }],
          totals: { requests: 3, tokens: 3, quota_usd: 7, rpm: 0, tpm: 0, online_accounts: 0 }
        }
      }}))
    })
    // beforeEach 已在同 URL 上加载过一次；goto 同地址是同文档跳转不会重新
    // 拉包，reload 才会让上面的拦截接管 board 响应。
    await page.reload()
    await expect(page.locator('.chart-card')).toContainText('$7.00', { timeout: 15000 })
  })
})
