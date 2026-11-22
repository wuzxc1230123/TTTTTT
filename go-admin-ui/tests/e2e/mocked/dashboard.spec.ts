import { test, expect } from '@playwright/test'
import { authenticate, installApiMocks } from './fixtures'

/**
 * The landing page everyone sees after signing in: a welcome card and the
 * role's shortcuts, nothing else. The usage board (and with it every canvas)
 * is gone, so what matters here is the page staying that way: no chart
 * payloads, the right shortcut set per role, and the greeting resolving.
 */
test.describe('the dashboard (welcome page)', () => {
  test.beforeEach(async({ page, context }) => {
    await authenticate(context)
    await installApiMocks(page)
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto('/#/dashboard')
    await expect(page.locator('.welcome-card')).toBeVisible({ timeout: 15000 })
  })

  test('greets the signed-in user', async({ page }) => {
    // The greeting is time-of-day + store name; assert the shape, not the hour.
    await expect(page.locator('.welcome-title')).toContainText(/，\S+/)
  })

  test('has no chart payloads left', async({ page }) => {
    // The usage board was removed on purpose; nothing on this page should
    // draw, fetch stats, or regress into one.
    await expect(page.locator('canvas')).toHaveCount(0)
    await expect(page.locator('.board-card')).toHaveCount(0)
  })

  test('the admin sees the module and system shortcuts', async({ page }) => {
    // fixtures.ts signs in as role admin, so the admin sections render:
    // the module's pages, then the system's.
    await expect(page.getByText('上号管理')).toBeVisible()
    await expect(page.getByText('系统管理')).toBeVisible()
    await expect(page.locator('.shortcut-card')).toHaveCount(10)
  })

  test('shortcut cards navigate', async({ page }) => {
    await page.locator('.shortcut-card').first().click()
    await expect(page).not.toHaveURL(/dashboard/)
  })
})
