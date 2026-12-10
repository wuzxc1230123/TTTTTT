import { test, expect } from '@playwright/test'
import { authenticate, installApiMocks } from './fixtures'
import { json } from './support/crud'

/**
 * 后台「结算记录」页（AdminSettlementBillsPanel）：已结行带「修改」——
 * 弹窗只改覆盖该账单的结算单的结算金额与备注（汇率只读展示、原样回传，
 * PUT /nasub/settlements/orders/{id} 的汇率是必填项，不带改动就等于不动）；
 * 行上「明细」弹窗顶部对已结账单带该次结算的金额/汇率/备注摘要（母表口径
 * 镜像），未结行不带。行内按钮定位收进 .pro-table__actions-row——ghost 里
 * 还有一份同文案副本。
 */

const adminMenuTree = {
  code: 200,
  data: [
    {
      path: '/nasub-admin',
      component: 'Layout',
      visible: '0',
      menuName: 'NaSubAdminDir',
      title: '配置与运维',
      icon: 'swap',
      noCache: false,
      children: [
        {
          path: '/nasub/admin/settlements',
          component: '/nasub/admin/settlements/index',
          visible: '0',
          menuName: 'NaSubAdminSettlements',
          title: '结算记录',
          icon: 'money',
          noCache: false,
          children: null
        }
      ]
    }
  ]
}

// 一结一未结：结的行带覆盖结算单（id 5）的母表口径镜像
const billRows = [
  { id: 11, supplierUserId: 1, username: 'supp1', nickName: '供一号', billDate: '2026-12-08',
    usageUsd: 3.5, amountUsd: 2.8, updatedAt: 1765300000,
    settled: true, settlementId: 5, settlementAmount: 20.16, exchangeRate: 7.2, remark: '首轮结算', settledAt: 1765390000 },
  { id: 12, supplierUserId: 1, username: 'supp1', nickName: '供一号', billDate: '2026-12-09',
    usageUsd: 1.2, amountUsd: 1.0, updatedAt: 1765380000,
    settled: false, settlementId: 0, settlementAmount: 0, exchangeRate: 0, remark: '', settledAt: 0 }
]

const itemsOf = (billId: number) => (billId === 11
  ? [
      { modelName: 'gpt-4o', usageUsd: 1.5, rate: 0.5, ownerUserId: 0, ownerName: '' },
      { modelName: 'claude-3', usageUsd: 1.0, rate: 0.8, ownerUserId: 0, ownerName: '' }
    ]
  : [{ modelName: 'gpt-4o', usageUsd: 1.0, rate: 0.5, ownerUserId: 0, ownerName: '' }])

test.describe('后台结算记录页：修改按钮 + 明细结算摘要', () => {
  test('已结行「修改」弹窗改金额/备注（汇率原样回传），明细带结算摘要', async({ page, context }) => {
    await authenticate(context)
    await installApiMocks(page)
    await page.route('**/api/v1/menurole*', route => route.fulfill(json(adminMenuTree)))

    let listCalls = 0
    await page.route('**/api/v1/nasub/settlements?*', async route => {
      listCalls++
      await route.fulfill(json({ code: 200, msg: 'ok', data: { list: billRows, count: billRows.length, usageTotal: 4.7, amountTotal: 3.8, lastOrder: null } }))
    })
    await page.route('**/api/v1/nasub/settlements/*/items', async route => {
      const id = Number(route.request().url().match(/settlements\/(\d+)\/items/)?.[1])
      await route.fulfill(json({ code: 200, msg: 'ok', data: itemsOf(id) }))
    })
    await page.route('**/api/v1/nasub/settlements/*/usages', route =>
      route.fulfill(json({ code: 200, msg: 'ok', data: [] })))

    let putBody = ''
    await page.route('**/api/v1/nasub/settlements/orders/5', async route => {
      if (route.request().method() === 'PUT') {
        putBody = route.request().postData() ?? ''
        await route.fulfill(json({ code: 200, msg: 'ok', data: null }))
        return
      }
      await route.fulfill(json({ code: 200, msg: 'ok', data: {} }))
    })

    await page.goto('/#/nasub/admin/settlements')
    const panel = page.locator('.settlements-panel')
    const rows = panel.locator('.el-table__row')
    await expect(rows).toHaveCount(2)

    // 未结行只有「明细」；已结行「明细 + 修改」
    // 行内按钮一律收进可见的 actions row（ActionsCell 里还有一份
    // actions-ghost 隐藏副本做列宽测量，直接按文本找会双份）
    await expect(rows.nth(1).locator('.pro-table__actions-row').getByText('修改', { exact: true })).toHaveCount(0)
    const editBtn = rows.nth(0).locator('.pro-table__actions-row').getByText('修改', { exact: true })
    await expect(editBtn).toHaveCount(1)

    // ---- 修改弹窗：金额/备注预填母表口径值，汇率只读 ----
    await editBtn.click()
    const dlg = page.locator('.el-dialog').filter({ hasText: '修改结算' })
    await expect(dlg).toContainText('7.2')
    const amountInput = dlg.locator('input.el-input__inner').first()
    await expect(amountInput).toHaveValue('20.160000') // el-input-number 按 precision=6 格式化
    await expect(dlg.locator('textarea')).toHaveValue('首轮结算')

    await amountInput.fill('25.5')
    await dlg.locator('textarea').fill('改价备注')
    await dlg.getByRole('button', { name: '确 定' }).click()
    // el-dialog 未设 destroy-on-close：关了节点仍在 DOM，断言隐藏而非消失
    await expect(dlg).toBeHidden()
    expect(JSON.parse(putBody)).toEqual({ exchangeRate: 7.2, amount: 25.5, remark: '改价备注' })
    // 保存后清单刷新
    await expect.poll(() => listCalls).toBeGreaterThan(1)

    // ---- 明细弹窗：已结行顶部带结算金额/汇率/备注摘要 ----
    await rows.nth(0).locator('.pro-table__actions-row').getByText('明细', { exact: true }).click()
    const itemsDlg = page.locator('.el-dialog').filter({ hasText: '账单明细' })
    await expect(itemsDlg).toBeVisible()
    await expect(itemsDlg).toContainText('¥20.16')
    await expect(itemsDlg).toContainText('首轮结算')

    // 未结行的明细不带摘要
    await page.keyboard.press('Escape')
    await rows.nth(1).locator('.pro-table__actions-row').getByText('明细', { exact: true }).click()
    const itemsDlg2 = page.locator('.el-dialog').filter({ hasText: '账单明细 · 2026-12-09' })
    await expect(itemsDlg2).toBeVisible()
    await expect(itemsDlg2).not.toContainText('¥20.16')
  })
})
