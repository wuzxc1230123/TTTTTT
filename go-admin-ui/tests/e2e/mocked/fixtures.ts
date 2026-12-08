import { Page, BrowserContext } from '@playwright/test'
import { mockCrud, json } from './support/crud'

/**
 * Fixtures for the mock-driven e2e suite.
 *
 * The pre-existing specs under tests/e2e require a live Go backend plus a
 * hand-obtained JWT, which means they cannot run unattended and never guarded
 * anything in CI. These fixtures stub the API at the network layer instead, so
 * the suite exercises the real router, the real dynamic-route generation and
 * the real keep-alive wiring while depending on nothing outside the repo.
 *
 * What is verified here is front-end behaviour under a known-good API contract
 * -- exactly what the Composition API / Pinia migration is at risk of breaking.
 */

export const ADMIN_TOKEN = 'e2e-fake-token'

/** Shape returned by GET /api/v1/getinfo */
export const userInfo = {
  code: 200,
  data: {
    roles: ['admin'],
    userName: 'e2e-admin',
    name: 'e2e-admin',
    avatar: 'http://localhost/avatar.png',
    introduction: 'end to end test user',
    permissions: [
      'admin:sysUser:add',
      'admin:sysUser:edit',
      'admin:sysUser:remove',
      'admin:sysUser:resetPassword',
      'admin:sysRole:add',
      'admin:sysRole:edit',
      'admin:sysRole:update',
      // 'admin:sysRole:remove' is intentionally absent: the app-shell spec
      // proves v-permisaction hides the remove button without it.
      'admin:sysMenu:add',
      'admin:sysMenu:edit',
      'admin:sysMenu:remove',
      'admin:sysApi:edit',
      'admin:sysConfigSet:list'
    ]
  }
}

/**
 * Shape returned by GET /api/v1/menurole.
 *
 * `visible: '0'` means shown -- the flag is inverted and compared loosely in
 * generaMenu, so anything else hides the entry.
 */
export const menuTree = {
  code: 200,
  data: [
    {
      path: '/admin',
      component: 'Layout',
      visible: '0',
      menuName: 'AdminRoot',
      title: 'Admin',
      icon: 'star',
      noCache: false,
      children: [
        {
          path: 'sys-user',
          component: '/admin/sys-user/index',
          visible: '0',
          menuName: 'SysUserManage',
          title: 'User',
          icon: 'star',
          noCache: false,
          children: null
        },
        {
          path: 'sys-role',
          component: '/admin/sys-role/index',
          visible: '0',
          menuName: 'SysRoleManage',
          title: 'Role',
          icon: 'star',
          noCache: false,
          children: null
        },
        {
          // Same component under a menuName it does not answer to: the
          // keep-alive name-override probe below navigates here.
          path: 'renamed-role',
          component: '/admin/sys-role/index',
          visible: '0',
          menuName: 'RenamedInAdminUi',
          title: 'Renamed',
          icon: 'star',
          noCache: false,
          children: null
        },
        {
          path: 'sys-menu',
          component: '/admin/sys-menu/index',
          visible: '0',
          menuName: 'SysMenuManage',
          title: 'Menu',
          icon: 'star',
          noCache: false,
          children: null
        },
        {
          path: 'sys-config/set',
          component: '/admin/sys-config/set',
          visible: '0',
          menuName: 'SysConfigSet',
          title: 'ConfigSet',
          icon: 'star',
          noCache: false,
          children: null
        },
        {
          path: 'sys-api',
          component: '/admin/sys-api/index',
          visible: '0',
          menuName: 'SysApiManage',
          title: 'Api',
          icon: 'star',
          noCache: false,
          children: null
        }
      ]
    },
    {
      // 失联渠道页（真实部署挂在 /nasub 目录下，菜单 9536
      // NaSubAdminLostChannels）。这里给 e2e 一个独立根，避免与既有菜单
      // 断言耦合；lost-channels.spec 用它驱动动态路由。
      path: '/nasub',
      component: 'Layout',
      visible: '0',
      menuName: 'NasubAdminRoot',
      title: 'NaSub',
      icon: 'star',
      noCache: false,
      children: [
        {
          path: 'admin/lost-channels',
          component: '/nasub/admin/lost-channels/index',
          visible: '0',
          menuName: 'NaSubAdminLostChannels',
          title: '失联渠道',
          icon: 'link',
          noCache: false,
          children: null
        }
      ]
    }
  ]
}

/** Rows served by GET /api/v1/sys-user */
export const userRows = [
  {
    userId: 1,
    username: 'admin',
    nickName: '超级管理员',
    phone: '13800000001',
    email: 'admin@example.com',
    sex: '0',
    status: '2',
    deptId: 1,
    dept: { deptId: 1, deptName: '研发部' },
    createdAt: '2026-08-01T10:00:00Z'
  },
  {
    userId: 2,
    username: 'tester',
    nickName: '测试员',
    phone: '13800000002',
    email: 'tester@example.com',
    sex: '1',
    status: '1',
    deptId: 2,
    dept: { deptId: 2, deptName: '测试部' },
    createdAt: '2026-08-02T10:00:00Z'
  }
]

/**
 * Rows served by GET /api/v1/sys-api. One SYS route (infrastructure, not
 * grantable), one BUS route, and one with no title -- the page draws all three
 * differently.
 */
export const sysApiRows = [
  {
    id: 10,
    handle: 'go-admin/app/admin/apis.SysUser.GetPage-fm',
    title: '用户列表',
    path: '/api/v1/sys-user',
    action: 'GET',
    type: 'BUS',
    createdAt: '2026-08-01T10:00:00Z'
  },
  {
    id: 11,
    handle: 'go-admin/app/admin/apis.SysMenu.Delete-fm',
    title: '菜单删除',
    path: '/api/v1/menu',
    action: 'DELETE',
    type: 'SYS',
    createdAt: '2026-08-02T10:00:00Z'
  },
  {
    id: 12,
    handle: 'go-admin/app/admin/apis.Unnamed-fm',
    title: '',
    path: '/api/v1/unnamed',
    action: 'POST',
    type: 'BUS',
    createdAt: '2026-08-03T10:00:00Z'
  }
]

/**
 * Rows served by GET /api/v1/menu -- the whole tree in one body, with no
 * `list`/`count` envelope and no paging.
 *
 * `sysApi` is the expanded form of `apis`: the backend routes this menu grants.
 * The 权限标识 column shows it in a popover.
 */
export const menuRows = [
  {
    menuId: 1,
    parentId: 0,
    title: '系统管理',
    menuName: 'SystemRoot',
    menuType: 'M',
    path: '/admin',
    component: 'Layout',
    icon: 'setting',
    sort: 1,
    visible: '0',
    permission: '',
    apis: [] as number[],
    sysApi: [] as Array<Record<string, unknown>>,
    createdAt: '2026-08-01T10:00:00Z',
    children: [
      {
        menuId: 2,
        parentId: 1,
        title: '用户管理',
        menuName: 'SysUserManage',
        menuType: 'C',
        path: 'sys-user',
        component: '/admin/sys-user/index',
        icon: 'user',
        sort: 1,
        visible: '0',
        permission: 'admin:sysUser:list',
        apis: [10],
        sysApi: [{ id: 10, title: '用户列表', path: '/api/v1/sys-user', action: 'GET', type: 'BUS' }],
        createdAt: '2026-08-02T10:00:00Z',
        children: []
      },
      {
        menuId: 3,
        parentId: 2,
        title: '用户新增',
        menuName: '',
        menuType: 'F',
        path: '',
        component: '',
        icon: '',
        sort: 2,
        visible: '0',
        permission: 'admin:sysUser:add',
        apis: [] as number[],
        sysApi: [] as Array<Record<string, unknown>>,
        createdAt: '2026-08-03T10:00:00Z',
        children: []
      }
    ]
  }
]

/** Rows served by GET /api/v1/role */
export const roleRows = [
  {
    roleId: 1,
    roleName: '系统管理员',
    roleKey: 'admin',
    roleSort: 1,
    dataScope: '1',
    status: '2',
    remark: '',
    menuIds: [1, 2],
    createdAt: '2026-08-01T10:00:00Z'
  },
  {
    roleId: 2,
    roleName: '普通角色',
    roleKey: 'common',
    roleSort: 2,
    dataScope: '2',
    status: '1',
    remark: '',
    menuIds: [1],
    createdAt: '2026-08-02T10:00:00Z'
  }
]

/** Injects the auth cookie so the router guard treats the session as signed in. */
export async function authenticate(context: BrowserContext) {
  await context.addCookies([{
    name: 'Admin-Token',
    value: ADMIN_TOKEN,
    domain: 'localhost',
    path: '/',
    httpOnly: false,
    secure: false,
    sameSite: 'Lax'
  }])
}

/**
 * Turns the layout-settings entry back on for a spec.
 *
 * The shipped config keeps the drawer's navbar trigger off (settings.js
 * `showSettings: false`), so neither the trigger nor the drawer renders. The
 * drawer itself is still shipped code with real behaviour -- rail surface,
 * theme colour, colour scheme -- and the specs covering it need the entry.
 * Rewriting the one flag where Vite serves the module gives the page exactly
 * what a `showSettings: true` build runs, with no test hook in the app.
 */
/**
 * Turns the tab strip back on for a spec.
 *
 * 出厂配置把标签栏关了（settings.js `tagsView: false`，与 showSettings 同
 * 口径）。断言标签栏本身或拿标签当导航捷径的 spec 用它把模块里的开关翻回
 * true——同 enableLayoutSettings 的机制。注意两者拦同一个模块、各自拿的是
 * route.fetch 的原始响应，需要两个开关同开的 spec 得合并成一个拦截。
 */
export async function enableTagsView(page: Page) {
  await page.route('**/src/settings.js*', async route => {
    const response = await route.fetch()
    const body = (await response.text()).replace(/tagsView:\s*false/, 'tagsView: true')
    await route.fulfill({ response, body })
  })
}

export async function enableLayoutSettings(page: Page) {
  await page.route('**/src/settings.js*', async route => {
    const response = await route.fetch()
    const body = (await response.text()).replace(/showSettings:\s*false/, 'showSettings: true')
    await route.fulfill({ response, body })
  })
}

/**
 * Stubs every backend call the app shell makes, plus one mock per resource.
 *
 * Resources are composed from mockCrud rather than written out here, so adding a
 * page means adding a line and its rows, not another block of routes whose glob
 * has to be checked against every earlier one.
 *
 * The counters are grouped by resource -- `calls.role.list`, not
 * `calls.roleList`. Endpoints that are not CRUD (the password reset) keep their
 * own entries under `calls.extra`.
 */
/**
 * The three routes every signed-in page needs, shared by both mock sets.
 *
 * The catch-all must be registered before anything else: Playwright matches
 * routes in reverse registration order, so a catch-all added later would
 * swallow every request. Callers layer their specific routes on top of this.
 *
 * Counters live on the caller's object so each spec can assert how many times
 * the profile was fetched -- the sign-in tests care about that as much as the
 * authenticated ones do.
 */
async function installSessionMocks(page: Page, counters: { getinfo: number, menurole: number }) {
  // Settings and other incidental lookups are answered with an empty payload
  // so nothing waits on the network.
  await page.route('**/api/v1/**', async route => {
    await route.fulfill(json({ code: 200, data: {}}))
  })

  await page.route('**/api/v1/getinfo*', async route => {
    counters.getinfo++
    await route.fulfill(json(userInfo))
  })

  await page.route('**/api/v1/menurole*', async route => {
    counters.menurole++
    await route.fulfill(json(menuTree))
  })
}

export async function installApiMocks(page: Page) {
  const extra = { getinfo: 0, menurole: 0, passwordReset: 0, pwdSet: 0, pwdSetBody: '', setConfigSaves: 0, setConfigBody: '' }

  /** Milliseconds to hold a write open, so a test can submit again mid-flight. */
  const delays = { userWrite: 0, passwordReset: 0 }

  await installSessionMocks(page, extra)

  await page.route('**/api/v1/set-config*', async route => {
    if (route.request().method() === 'PUT') {
      extra.setConfigSaves++
      extra.setConfigBody = route.request().postData() ?? ''
      // 更新成功 is what the endpoint answers (app/admin/apis/sys_config.go),
      // not the 保存成功 the button promises.
      await route.fulfill(json({ code: 200, msg: '更新成功', data: null }))
      return
    }
    await route.fulfill(json({
      code: 200,
      data: {
        sys_app_name: 'AI 供应商系统',
        sys_app_logo: '',
        sys_user_initPassword: 'Init@123',
        sys_index_skinName: 'skin-blue'
        // sys_index_sideTheme deliberately absent
      }
    }))
  })

  await page.route('**/api/v1/configKey/**', async route => {
    await route.fulfill(json({ code: 200, data: { configValue: 'Init@123' }}))
  })

  // The home page's platform board: one cached-package payload, mirrored on
  // the Go board.Package json tags (service/board/board.go) inside the
  // handler's { generated_at, unchanged, package } envelope. The page polls
  // with a version and gets the payload only when it changes, so tests that
  // count requests see exactly one fetch. The hour/day buckets are computed
  // relative to "now": the page clips the hourly series to the last-24h
  // window and the daily series to the selected range, so fixed timestamps
  // would age into an empty chart.
  await page.route('**/api/v1/nasub/board*', async route => {
    const nowSec = Math.floor(Date.now() / 1000)
    const generatedAt = Math.floor(nowSec / 60) * 60
    const hourNow = Math.floor(nowSec / 3_600) * 3_600
    const today = new Date()
    today.setHours(0, 0, 0, 0)
    const dayNow = Math.floor(today.getTime() / 1000)
    await route.fulfill(json({ code: 200, msg: 'ok', data: {
      generated_at: generatedAt,
      unchanged: false,
      package: {
        generated_at: generatedAt,
        window_hours: 48,
        sites: [
          {
            pool_id: 1, name: '主站', up: true, stale: false,
            requests: 345_600, tokens: 2_498_310_000, quota_usd: 131_743.48,
            rpm: 2_030, tpm: 679_000_000, online_accounts: 3_714,
            series: [
              { hour: hourNow - 3 * 3_600, model: 'claude-sonnet-4-5', count: 200, tokens: 900_000, quota_usd: 5_000.5 },
              { hour: hourNow - 3 * 3_600, model: 'gpt-5.1', count: 100, tokens: 400_000, quota_usd: 3_000.25 },
              { hour: hourNow - 3600, model: 'claude-sonnet-4-5', count: 20, tokens: 90_000, quota_usd: 500.5 }
            ],
            daily: [
              { hour: dayNow, model: 'claude-sonnet-4-5', count: 2_200, tokens: 9_900_000, quota_usd: 55_000.5 },
              { hour: dayNow, model: 'gpt-5.1', count: 1_100, tokens: 4_400_000, quota_usd: 33_000.25 },
              { hour: dayNow - 86_400, model: 'claude-sonnet-4-5', count: 220, tokens: 990_000, quota_usd: 5_500.5 }
            ]
          },
          {
            pool_id: 2, name: '备用站', up: false, stale: true,
            requests: 0, tokens: 0, quota_usd: 0, rpm: 0, tpm: 0,
            online_accounts: 0, series: [], daily: []
          }
        ],
        totals: {
          requests: 345_600, tokens: 2_498_310_000, quota_usd: 131_743.48,
          rpm: 2_030, tpm: 679_000_000, online_accounts: 3_714
        }
      }
    }}))
  })

  await page.route('**/api/v1/roleMenuTreeselect/*', async route => {
    await route.fulfill(json({
      code: 200,
      data: {
        menus: [{ id: 1, label: '系统管理', children: [{ id: 2, label: '用户管理', children: [] }] }],
        checkedKeys: [2]
      }
    }))
  })

  await page.route('**/api/v1/role-status*', async route => {
    await route.fulfill(json({ code: 200, msg: 'ok' }))
  })

  await page.route('**/api/v1/user/pwd/reset*', async route => {
    extra.passwordReset++
    if (delays.passwordReset) {
      await new Promise(resolve => setTimeout(resolve, delays.passwordReset))
    }
    await route.fulfill(json({ code: 200, msg: 'ok' }))
  })

  // 自己改密码（导航栏修改密码弹窗）；后注册者赢过上面的 catch-all
  await page.route('**/api/v1/user/pwd/set*', async route => {
    extra.pwdSet++
    extra.pwdSetBody = route.request().postData() ?? ''
    await route.fulfill(json({ code: 200, msg: '密码修改成功', data: null }))
  })

  const calls = {
    extra,
    user: await mockCrud(page, {
      base: 'sys-user',
      rows: userRows,
      idKey: 'userId',
      // The detail endpoint returns fields the list omits
      detail: row => ({ ...row, remark: '来自详情接口' }),
      delays: { write: delays.userWrite }
    }),
    role: await mockCrud(page, { base: 'role', rows: roleRows, idKey: 'roleId' }),
    sysApi: await mockCrud(page, {
      base: 'sys-api', rows: sysApiRows, idKey: 'id'
    }),
    menu: await mockCrud(page, {
      base: 'menu',
      rows: menuRows,
      idKey: 'menuId',
      paginated: false,
      childrenKey: 'children'
    })
  }

  return { calls, delays }
}

/** The answer installLoginMocks accepts; anything else is rejected. */
export const CAPTCHA_ANSWER = '1234'

/**
 * Mocks for the endpoints reachable *before* a session exists.
 *
 * Deliberately separate from installApiMocks, and used without authenticate():
 * every other spec starts by planting a cookie, which is precisely what makes
 * the sign-in path itself unreachable from them. The one page 91% of visitors
 * pass through was the one page nothing executed.
 *
 * The captcha is answered with a real 1x1 PNG data URI rather than a bare
 * string, because the page binds it to <img src> -- a placeholder would leave
 * the element broken and any assertion about it meaningless.
 */
export async function installLoginMocks(page: Page) {
  const calls = {
    captcha: 0,
    login: 0,
    getinfo: 0,
    menurole: 0,
    /** Body of the most recent sign-in attempt, as the client sent it. */
    lastLogin: null as Record<string, unknown> | null
  }

  await installSessionMocks(page, calls)

  await page.route('**/api/v1/app-config*', async route => {
    await route.fulfill(json({
      code: 200,
      data: { sys_app_name: 'AI 供应商系统', sys_app_logo: '' }
    }))
  })

  await page.route('**/api/v1/captcha*', async route => {
    calls.captcha++
    await route.fulfill(json({
      code: 200,
      // A distinct id per issue, so a test can prove the refresh actually
      // replaced the challenge instead of redrawing the same one.
      id: `e2e-captcha-${calls.captcha}`,
      data: 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=='
    }))
  })

  await page.route('**/api/v1/login', async route => {
    calls.login++
    calls.lastLogin = JSON.parse(route.request().postData() || '{}')
    const { username, password, code } = calls.lastLogin as Record<string, string>

    if (username === 'admin' && password === '123456' && code === CAPTCHA_ANSWER) {
      await route.fulfill(json({ code: 200, token: ADMIN_TOKEN, data: null }))
      return
    }
    // 400, matching gin-jwt's LoginHandler: `mw.unauthorized(c, 400, ...)` for
    // every Authenticator failure, captcha included. Not 401 -- that code is
    // reserved for token validation and makes the interceptor reload the page,
    // which is a different path entirely.
    await route.fulfill(json({ code: 400, msg: '验证码错误', data: null }))
  })

  return calls
}
