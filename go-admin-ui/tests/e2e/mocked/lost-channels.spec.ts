import { test, expect } from '@playwright/test'
import { authenticate, installApiMocks } from './fixtures'
import { json } from './support/crud'

/**
 * 失联渠道页（/nasub/lost-channels，组件 /nasub/admin/lost-channels/index）。
 *
 * 页面 = SuppliesPanel（lostOnly+readonly）＋ SupplyDetailDialog（readonly）。
 * 后者把失联对账清单（GET /channels/lost-sync 的 lost_source/external_*）
 * 按渠道 id 合并进行行，渲染「失联来源」列与裁决动作——以站点为准 /
 * 以本系统为准。这里在网格层 Mock 全部四个端点，验证：
 *   1) 失联批次列表与「补齐」入口渲染；
 *   2) 明细弹窗按对账清单渲染来源列（五类 + 操作人 + 非失联行占位符）；
 *   3) 「以站点为准」只在 external 行出现，点击发对 应渠道的 adopt-remote；
 *   4) 「以本系统为准」全部失联行都有，点击发 reassert；
 *   5) 裁决后清单回读（刷新来源列）。
 */

/** 失联批次（GET /api/v1/nasub/supplies?lost=1 的行，SupplyRow 形状）。 */
const lostBatch = {
  id: 42,
  label: 'audit-20260101-0930-x7',
  type: 1,
  models: 'gpt-4o,gpt-4o-mini',
  names: ['ch601', 'ch602', 'ch603', 'ch604', 'ch605', 'ch606'],
  mode: 'single',
  group_id: 3,
  status: 1,
  key_count: 6,
  channels: 6,
  used: 1.25,
  settlement: 0.5,
  pending: 0.75,
  created_time: 1700000000,
  owner: { user_id: 9, username: 'sup_a', admin_id: 9, admin_username: 'sup_a' }
}

/** 批次明细（GET /api/v1/nasub/channels?supply_id=42 的行，ChannelItem 形状）。 */
const channelRows = [601, 602, 603, 604, 605, 606].map(id => ({
  id,
  label: 'audit-20260101-0930-x7',
  newapi_channel_id: 5500 + (id - 600),
  pool_id: 100,
  pool_name: '站点A',
  template_name: '官方直连模板',
  settle_rate: 1,
  type_rate: 1,
  name: `ch${id}`,
  type: 1,
  // 601 漂移被站点停用；其余启用（来源由 lost-sync 决定，与列表状态无关）
  status: id === 601 ? 2 : 1,
  models: 'gpt-4o',
  group: 'default',
  used_quota: 625000,
  used_dollar: 1.25
}))

/** 失联对账（GET /api/v1/nasub/channels/lost-sync 的行，LostChannel 形状）：
 *  五类来源各一条（601–605）；606 不在对账清单——非失联行占位符。 */
const lostRows = [
  { id: 601, name: 'ch601', supply_id: 42, supply_label: 'audit-20260101-0930-x7',
    supply_status: 1, want_status: 1, remote_status: 2, push_state: 'partial',
    pool_names: '站点A', attempts: 2, last_error: 'HTTP 429', updated_time: 1700001000,
    lost_source: 'push_pending' },
  { id: 602, name: 'ch602', supply_id: 42, supply_status: 1, want_status: 1,
    remote_status: 2, push_state: 'done', pool_names: '站点A', attempts: 0,
    last_error: '', updated_time: 1700002000,
    lost_source: 'external', external_by: 'ops-alice',
    external_what: 'channel.status_update', external_at: 1700002000 },
  { id: 603, name: 'ch603', supply_id: 42, supply_status: 1, want_status: 1,
    remote_status: 2, push_state: 'done', pool_names: '站点A', attempts: 0,
    last_error: '', updated_time: 1700003000, lost_source: 'auto_disabled' },
  { id: 604, name: 'ch604', supply_id: 42, supply_status: 1, want_status: 2,
    remote_status: 2, push_state: 'done', pool_names: '站点A', attempts: 0,
    last_error: '', updated_time: 1700004000, lost_source: 'batch_diverged' },
  { id: 605, name: 'ch605', supply_id: 42, supply_status: 1, want_status: 1,
    remote_status: 1, push_state: 'done', pool_names: '站点A', attempts: 0,
    last_error: '', updated_time: 1700005000, lost_source: 'unknown' }
]

async function installLostMocks(page: import('@playwright/test').Page) {
  // 共享安装器先铺 session（getinfo/menurole——菜单树含失联渠道入口）与
  // 看板等公共路由；本 spec 的 nasub 路由随后注册，精准覆盖各自 URL。
  await installApiMocks(page)

  const calls = {
    lostSyncFetches: 0,
    adoptCalls: [] as string[],
    reassertCalls: [] as string[]
  }

  await page.route('**/api/v1/nasub/supplies*', async route => {
    await route.fulfill(json({ code: 200, data: { list: [lostBatch], count: 1 }}))
  })

  await page.route('**/api/v1/nasub/channels?*', async route => {
    await route.fulfill(json({ code: 200, data: { list: channelRows, count: channelRows.length }}))
  })

  await page.route('**/api/v1/nasub/channels/lost-sync', async route => {
    calls.lostSyncFetches++
    await route.fulfill(json({ code: 200, data: { list: lostRows, count: lostRows.length }}))
  })

  await page.route('**/api/v1/nasub/channels/*/reassert', async route => {
    calls.reassertCalls.push(route.request().url())
    await route.fulfill(json({ code: 200, data: null, msg: '已重申渠道意图' }))
  })

  await page.route('**/api/v1/nasub/channels/*/adopt-remote', async route => {
    calls.adoptCalls.push(route.request().url())
    await route.fulfill(json({ code: 200, data: null, msg: '已采纳站点现状为渠道意图' }))
  })

  return calls
}

test.describe('失联渠道页（离线渠道对账）', () => {
  test.beforeEach(async({ context }) => {
    await authenticate(context)
  })

  async function openDetail(page: import('@playwright/test').Page) {
    await page.locator('.el-link').filter({ hasText: 'audit-20260101-0930-x7' }).click()
    await expect(page.locator('.supply-detail-dialog')).toBeVisible()
    await flushRows(page)
  }

  /** 等明细表格出现（对账清单与渠道列表都已回读）。 */
  async function flushRows(page: import('@playwright/test').Page) {
    await expect(page.locator('.supply-detail-dialog .el-table')).toBeVisible()
    await expect(page.locator('.supply-detail-dialog').getByText('ch605')).toBeVisible()
  }

  test('失联批次列表渲染，带「补齐」入口', async({ page }) => {
    const calls = await installLostMocks(page)
    await page.goto('/#/nasub/admin/lost-channels')
    await expect(page.locator('.el-link').filter({ hasText: 'audit-20260101-0930-x7' })).toBeVisible()
    // 失联面专属：批次行的「补齐」按钮（普通渠道管理页没有）
    const retry = page.getByRole('button', { name: '补齐' })
    await expect(retry).toBeVisible()
    await expect(calls.lostSyncFetches).toBe(0) // 清单只在明细打开时拉
  })

  test('来源列按对账清单渲染五类来源与操作人', async({ page }) => {
    await installLostMocks(page)
    await page.goto('/#/nasub/admin/lost-channels')
    await openDetail(page)

    const dialog = page.locator('.supply-detail-dialog')
    await expect(dialog.getByText('推送未送达')).toBeVisible()
    await expect(dialog.getByText('站点改动')).toBeVisible()
    await expect(dialog.getByText('ops-alice')).toBeVisible()
    await expect(dialog.getByText('站点自动禁用')).toBeVisible()
    await expect(dialog.getByText('批次分歧')).toBeVisible()
    // 605 在对账清单里没有可判据 → 来源不明
    await expect(dialog.getByText('来源不明')).toBeVisible()
    // 606 不在对账清单 → 非失联行占位符（来源列与失联列两处都渲染 '—'）
    const row606 = dialog.locator('tr', { hasText: 'ch606' })
    await expect(row606.getByText('—').first()).toBeVisible()
  })

  test('「以站点为准」出现在 external / auto_disabled / batch_diverged 行，点击发对应渠道的 adopt-remote', async({ page }) => {
    const calls = await installLostMocks(page)
    await page.goto('/#/nasub/admin/lost-channels')
    await openDetail(page)

    const dialog = page.locator('.supply-detail-dialog')
    // 采纳动作给三类行：站点改动（602）、批次分歧（604）与站点自动禁用
    // （603，快照 3 归一化为停用采纳）——把渠道意图对齐站点实值。其余来源
    // （推送未送达/来源不明）没有它。
    const adopt = dialog.getByRole('button', { name: '以站点为准' })
    await expect(adopt).toHaveCount(3)
    const pendingRow = dialog.locator('tr', { hasText: 'ch601' })
    await expect(pendingRow.getByRole('button', { name: '以站点为准' })).toHaveCount(0)

    const before = calls.lostSyncFetches
    await dialog.locator('tr', { hasText: 'ch602' }).getByRole('button', { name: '以站点为准' }).click()
    await expect.poll(() => calls.adoptCalls.length).toBe(1)
    expect(calls.adoptCalls[0]).toContain('/channels/602/adopt-remote')
    // 自动禁用行（603）采纳同样发对应渠道的 adopt-remote
    await dialog.locator('tr', { hasText: 'ch603' }).getByRole('button', { name: '以站点为准' }).click()
    await expect.poll(() => calls.adoptCalls.length).toBe(2)
    expect(calls.adoptCalls[1]).toContain('/channels/603/adopt-remote')
    // 裁决后清单回读，来源列刷新
    await expect.poll(() => calls.lostSyncFetches).toBeGreaterThan(before)
  })

  test('「以本系统为准」全部失联行都有，点击发 reassert', async({ page }) => {
    const calls = await installLostMocks(page)
    await page.goto('/#/nasub/admin/lost-channels')
    await openDetail(page)

    const dialog = page.locator('.supply-detail-dialog')
    const reassert = dialog.getByRole('button', { name: '以本系统为准' })
    await expect(reassert).toHaveCount(5) // 601–605 失联行（含来源不明）；606 非失联没有

    await reassert.first().click()
    await expect.poll(() => calls.reassertCalls.length).toBe(1)
    expect(calls.reassertCalls[0]).toContain('/reassert')
  })
})
