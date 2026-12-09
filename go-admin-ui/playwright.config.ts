import { defineConfig } from '@playwright/test';

// A developer HTTP proxy in the environment would otherwise intercept requests
// to the local dev server and answer them with 503.
process.env.NO_PROXY = [process.env.NO_PROXY, 'localhost,127.0.0.1,::1']
  .filter(Boolean)
  .join(',');
process.env.no_proxy = process.env.NO_PROXY;

/**
 * 基础冒烟套件（mocked）：在网络上打桩 API，从干净检出即可无人值守运行。
 * 只保留登录/重定向/菜单行为/播报弹窗四件基础事——`pnpm e2e` 跑的就是它。
 *
 * Retries 只在 CI 开：本地一次 page.goto 偶发吃满 30s 超时的问题历史上
 * 出现过（与被测代码无关），重试让它不误报为红闸。
 * 单 worker：所有 spec 共用同一台 Vite dev server，并行只是在抢它，
 * 串行换来确定性。
 */
export default defineConfig({
  testDir: './tests/e2e',
  timeout: 30_000,
  retries: process.env.CI ? 2 : 0,
  workers: 1,
  reporter: [['list']],

  use: {
    baseURL: 'http://localhost:9527',
    // Pinned, not inherited. The app picks its language from
    // navigator.language when the visitor has not chosen one, and Playwright's
    // browsers report en-US by default -- so without this the whole suite runs
    // against the English interface and every Chinese assertion in it fails.
    locale: 'zh-CN',
    headless: true,
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure'
  },

  webServer: {
    // `--host` makes vite bind every interface. Without it vite listens on
    // [::1] only, while the readiness probe resolves localhost to 127.0.0.1,
    // so startup detection times out.
    command: 'pnpm dev --host',
    url: 'http://127.0.0.1:9527',
    reuseExistingServer: process.env.PW_REUSE_SERVER === '1',
    // Cleared, not inherited, for the same reason `locale` above is pinned.
    // VUE_APP_LOCALE fixes the whole build to one language and removes the
    // switcher; a shell that still exports it would run the suite against an
    // interface these specs do not describe.
    env: { VUE_APP_LOCALE: '' },
    timeout: 120_000
  },

  projects: [
    {
      name: 'mocked',
      testMatch: /mocked\/.*\.spec\.ts$/
    }
  ]
});
