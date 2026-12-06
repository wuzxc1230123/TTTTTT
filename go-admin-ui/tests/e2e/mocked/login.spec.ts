import { test, expect } from '@playwright/test'
import { installLoginMocks, authenticate, installApiMocks, CAPTCHA_ANSWER } from './fixtures'

/**
 * Signing in.
 *
 * 91% of the people who open this deployment land here, and until now nothing
 * executed it: every other spec starts by planting a cookie, which skips the
 * page entirely. The gap was invisible because the suite was green -- it was
 * green about everything except the one screen most visitors see.
 *
 * These tests deliberately do NOT call authenticate(). A token in the jar sends
 * the guard straight to '/', so a signed-in fixture cannot reach this page.
 *
 * The form ships empty (demo prefill was dropped when the page was redesigned):
 * every attempt fills all three fields itself.
 */
const fillForm = async(page: import('@playwright/test').Page, code = CAPTCHA_ANSWER) => {
  await page.locator('input[name=username]').fill('admin')
  await page.locator('input[name=password]').fill('123456')
  await page.locator('input[name=code]').fill(code)
}

test.describe('signing in', () => {
  test.beforeEach(async({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 })
  })

  test('the form arrives empty, with a captcha to solve', async({ page }) => {
    const calls = await installLoginMocks(page)
    await page.goto('/#/login')

    await expect(page.locator('input[name=username]')).toHaveValue('')
    await expect(page.locator('input[name=password]')).toHaveValue('')
    await expect(page.locator('input[name=code]')).toHaveValue('')

    // Rendered, not merely requested: the page binds the payload to <img src>,
    // so a broken response leaves an element that exists but shows nothing.
    const image = page.locator('.captcha-img')
    await expect(image).toBeVisible()
    expect(await image.evaluate((el: HTMLImageElement) => el.naturalWidth)).toBeGreaterThan(0)
    expect(calls.captcha).toBe(1)
  })

  test('clicking the captcha issues a new challenge', async({ page }) => {
    const calls = await installLoginMocks(page)
    await page.goto('/#/login')
    await expect(page.locator('.captcha-img')).toBeVisible()

    await page.locator('.captcha-wrap').click()
    await expect.poll(() => calls.captcha).toBe(2)

    // A refresh that reuses the previous id would look identical on screen and
    // fail on the server, so the id is what this checks.
    await fillForm(page)
    await page.locator('.login-btn').click()
    await expect.poll(() => calls.lastLogin?.uuid).toBe('e2e-captcha-2')
  })

  test('the attempt carries the captcha id the image was issued under', async({ page }) => {
    const calls = await installLoginMocks(page)
    await page.goto('/#/login')
    await expect(page.locator('.captcha-img')).toBeVisible()

    await fillForm(page)
    await page.locator('.login-btn').click()

    await expect.poll(() => calls.login).toBe(1)
    // Dropping uuid is the classic way this breaks: the request still looks
    // well-formed and the server rejects every attempt.
    expect(calls.lastLogin).toMatchObject({
      username: 'admin',
      password: '123456',
      code: CAPTCHA_ANSWER,
      uuid: 'e2e-captcha-1'
    })
  })

  test('a good attempt lands on the dashboard', async({ page }) => {
    const calls = await installLoginMocks(page)
    await page.goto('/#/login')
    await expect(page.locator('.captcha-img')).toBeVisible()

    await fillForm(page)
    await page.locator('.login-btn').click()

    // Through the guard, which fetches the profile and builds the routes.
    await expect(page).toHaveURL(/#\/(dashboard)?$/)
    await expect(page.locator('.sidebar-container')).toBeVisible()

    // Exactly once each: the guard reads roles off the store after the first
    // call, so a second fetch would mean the session was rebuilt -- the shape
    // the 502 loop took, where a token survived a failed profile lookup.
    expect(calls.getinfo, 'profile fetched once').toBe(1)
    expect(calls.menurole, 'routes built once').toBe(1)
  })

  test('a redirect is honoured after signing in', async({ page }) => {
    await installLoginMocks(page)
    // The shape the guard produces when an unauthenticated visitor asks for a
    // page: next(`/login?redirect=${to.path}`).
    await page.goto('/#/login?redirect=/admin/sys-user')
    await expect(page.locator('.captcha-img')).toBeVisible()

    await fillForm(page)
    await page.locator('.login-btn').click()

    await expect(page).toHaveURL(/#\/admin\/sys-user/)
  })

  test('a rejected attempt stays put and re-issues the captcha', async({ page }) => {
    const calls = await installLoginMocks(page)
    await page.goto('/#/login')
    await expect(page.locator('.captcha-img')).toBeVisible()

    await fillForm(page, '0000')
    await page.locator('.login-btn').click()

    await expect.poll(() => calls.login).toBe(1)
    // A spent captcha cannot be retried, so the page must fetch another one --
    // otherwise the second attempt fails for a reason the user cannot see.
    await expect.poll(() => calls.captcha).toBe(2)
    await expect(page).toHaveURL(/#\/login/)

    // And the button has to come back, or the form is dead after one mistake.
    await expect(page.locator('.login-btn')).toBeEnabled()
    await expect(page.locator('.login-btn')).toContainText('登录')
  })
})

/**
 * Signing out, then back in.
 *
 * 登出曾原地 location.reload()：路由守卫把正要离开的页面写进 ?redirect=，
 * 下次登录就回到登出前的页面而不是首页。现在的顺序是先 replace('/login')
 * 再刷新——不带 redirect 进登录页，登录后的默认落点才是首页。
 */
test.describe('after signing out', () => {
  test('the next sign-in lands on the dashboard, not the page left behind', async({ page, context }) => {
    await authenticate(context)
    await installApiMocks(page)
    // 后装者赢（Playwright 逆序匹配）：captcha/login 由它供，其余沿用
    // installApiMocks 的 catch-all 与资源桩。
    await installLoginMocks(page)

    await page.goto('/#/admin/sys-user')
    await page.waitForSelector('.el-table')

    // 头像下拉（hover 触发）→ 退出登录
    await page.hover('.avatar-container')
    await page.locator('.el-dropdown-menu__item', { hasText: '退出登录' }).click()
    // 确认框
    await page.getByRole('button', { name: '确定' }).click()

    // 回到登录页并完成刷新（上个账号的动态路由/页签随刷新清空）
    await page.waitForURL(/#\/login/, { timeout: 15_000 })
    await expect(page.locator('.captcha-img')).toBeVisible()

    // 重新登录：落首页
    await fillForm(page)
    await page.locator('.login-btn').click()
    await expect(page).toHaveURL(/#\/dashboard/)
    // URL 上不得残留 redirect 参数——那是漏洞的形状
    expect(page.url()).not.toContain('redirect=')
  })
})

/**
 * The same page on a phone.
 *
 * 页面改版后是一张居中卡片：窄屏上唯一要保证的是表单完整可见、可提交。
 */
test.describe('signing in on a phone', () => {
  const PHONE = { width: 375, height: 812 }

  test('the form fits without scrolling', async({ page }) => {
    await installLoginMocks(page)
    await page.setViewportSize(PHONE)
    await page.goto('/#/login')
    await expect(page.locator('.captcha-img')).toBeVisible()
    await expect(page.locator('.login-card')).toBeVisible()

    const scrolls = await page.evaluate(() =>
      document.documentElement.scrollHeight > document.documentElement.clientHeight
    )
    expect(scrolls, 'the login form scrolls').toBe(false)

    // Reachable rather than merely present: the submit button must sit inside
    // the viewport, not under the browser's own chrome.
    const submit = (await page.locator('.login-btn').boundingBox())!
    expect(submit.y + submit.height, 'the submit button sits too low')
      .toBeLessThanOrEqual(PHONE.height)
  })

  test('the language switch is reachable on a desktop', async({ page }) => {
    await installLoginMocks(page)
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto('/#/login')
    await expect(page.locator('.captcha-img')).toBeVisible()
    await expect(page.locator('#lang-select')).toBeVisible()
  })
})
