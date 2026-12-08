import { test, expect, type Page } from '@playwright/test'
import { authenticate, enableLayoutSettings, installApiMocks } from './fixtures'

/**
 * Calls the real module in the page.
 *
 * The path is a dev-server URL rather than a module specifier -- `@/` is a
 * build-time alias and means nothing to the browser -- so it is passed in as a
 * value. That also keeps TypeScript from trying to resolve it as an import.
 */
const apply = (page: Page, hex: string) =>
  page.evaluate(async([path, colour]) => {
    const module = await import(/* @vite-ignore */ path) as { applyThemeColor: (h: string) => void }
    module.applyThemeColor(colour)
  }, ['/src/utils/theme-color.ts', hex])

/**
 * The primary colour reaches the components, without touching the network.
 *
 * The unit test covers the arithmetic; this covers the part that made the old
 * mechanism worth replacing. That one fetched element-plus's whole stylesheet
 * from unpkg and string-replaced colours in it -- so it needed a CDN this
 * project forbids, and it only rewrote <style> tags, which a production build
 * does not have.
 */
test.describe('the theme colour', () => {
  test.beforeEach(async({ page, context }) => {
    await authenticate(context)
    await installApiMocks(page)
    // The picker lives in the settings drawer, whose navbar entry the shipped
    // config keeps off; the spec needs it back.
    await enableLayoutSettings(page)
  })

  test('repaints the components, and asks the network for nothing', async({ page }) => {
    const external: string[] = []
    page.on('request', request => {
      const url = request.url()
      if (!url.startsWith('http://localhost') && !url.startsWith('data:')) external.push(url)
    })

    await page.goto('/#/admin/sys-user')
    const button = page.locator('.el-button--primary').first()
    await expect(button).toBeVisible({ timeout: 15000 })

    const before = await button.evaluate(el => getComputedStyle(el).backgroundColor)

    await apply(page, '#ff0000')

    await expect(button).toHaveCSS('background-color', 'rgb(255, 0, 0)')
    expect(before).not.toBe('rgb(255, 0, 0)')

    // The whole point: no unpkg, no CDN, nothing off-host. The page load is
    // covered too -- App.vue used to fetch Baidu Analytics on mount, which
    // this only passed by naming that host as an exception.
    expect(external, 'reached for an external host').toEqual([])
  })

  test('recomputes its tints when the appearance changes', async({ page }) => {
    // Tints mix toward the ground, and the dark theme's ground is not white. A
    // colour computed for light and left alone reads washed out on dark.
    await page.goto('/#/admin/sys-user')
    await expect(page.locator('.el-table').first()).toBeVisible({ timeout: 15000 })

    await apply(page, '#000000')
    const light = await page.evaluate(() =>
      document.documentElement.style.getPropertyValue('--el-color-primary-light-5'))

    await page.evaluate(() => document.documentElement.classList.add('dark'))
    await expect.poll(async() => page.evaluate(() =>
      document.documentElement.style.getPropertyValue('--el-color-primary-light-5'))
    ).not.toBe(light)
  })

  test('clearing the picker brings the shipped colour back', async({ page }) => {
    const primary = async() => (await page.evaluate(() =>
      document.documentElement.style.getPropertyValue('--el-color-primary'))).toUpperCase()

    await page.goto('/#/admin/sys-user')
    await page.locator('#layout-settings').click()

    const picker = page.locator('.theme-picker .el-color-picker__trigger')
    const panel = page.locator('.theme-picker-dropdown')
    await picker.click()
    await panel.locator('.el-color-predefine__color-selector').nth(1).click()
    await panel.getByRole('button', { name: '确定' }).click()
    // 预设第二位与出厂主色随品牌换肤同步更新(ThemePicker predefine /
    // element-variables.scss):第二位现在是松石青 #0F7C7A,出厂主色是
    // 科技蓝 #1668DC。
    await expect.poll(primary).toBe('#0F7C7A')

    // 清空 used to blank the swatch and leave the page painted with the colour
    // just picked, until the next reload.
    await picker.click()
    await panel.getByRole('button', { name: '清空' }).click()
    await expect.poll(primary).toBe('#1668DC')
    await expect(page.locator('.theme-picker .el-color-picker__color')).toBeVisible()
  })
})
