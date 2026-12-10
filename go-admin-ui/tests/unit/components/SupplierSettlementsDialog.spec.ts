import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import SupplierSettlementsDialog from '@/components/nasub/SupplierSettlementsDialog.vue'

/**
 * 供应商「结算」弹窗（两段式）：守五条主线——打开即拉该供应商账单（未结
 * 行可勾、已结行禁勾且带该次结算金额，顶部「上次结算」摘要）；勾选后
 * 「结算选中」打开确认段并拉所选账单的逐模型明细聚合成子表预览；汇率
 * 预填上次结算值、逐模型结算金额随汇率联动、结算金额预填计算合计；金额
 * 可手改（改后提交以手改值为准）；确认提交 billIds/汇率/金额/备注 落结
 * 算单并刷新（已结行随之禁勾）。未勾选时「结算选中」不可点。
 */

const mocks = vi.hoisted(() => ({
  listSupplierSettlements: vi.fn(),
  listSettlementItems: vi.fn(),
  listPortalSettlementItems: vi.fn(),
  createSettlement: vi.fn(),
  getSettlementOrder: vi.fn(),
  updateSettlementOrder: vi.fn(),
  listSettlementOrders: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listSupplierSettlements: mocks.listSupplierSettlements,
  listSettlementItems: mocks.listSettlementItems,
  listPortalSettlementItems: mocks.listPortalSettlementItems,
  createSettlement: mocks.createSettlement,
  getSettlementOrder: mocks.getSettlementOrder,
  updateSettlementOrder: mocks.updateSettlementOrder,
  listSettlementOrders: mocks.listSettlementOrders
}))

const supplier = { id: 1, username: 'supp1', nickName: '供一号', roleId: 3, roleName: '供应商',
  discountGroupId: 1, discountGroupName: '默认组', enabled: true, createdAt: 1765300000 }

// 账单行：11/12 未结可勾，13 已结（带该次结算金额，禁勾）
const bill = (over: Partial<{
  id: number; billDate: string; usageUsd: number; amountUsd: number
  settled: boolean; settlementId: number; settlementAmount: number; exchangeRate: number
  settledAt: number
}> = {}) => ({
  id: 11, supplierUserId: 1, username: '', nickName: '', billDate: '2026-12-08',
  usageUsd: 3.5, amountUsd: 2.8, updatedAt: 1765300000,
  settled: false, settlementId: 0, settlementAmount: 0, exchangeRate: 0, remark: '', settledAt: 0,
  ...over
})

const lastOrder = { id: 5, supplierUserId: 1, username: 'supp1', settledThrough: '2026-12-06',
  billCount: 1, settledUsage: 1.0, exchangeRate: 7.2, amount: 7.2, remark: '上次',
  createdAt: 1765300000, createdByName: 'admin', bills: null, items: null }

/** 明细按账单 id 区分（bill 11：三模型；bill 12：gpt-4o 再一天）。 */
const itemsOf = (billId: number) => {
  const of11 = [
    { modelName: 'gpt-4o', usageUsd: 1.5, rate: 0.5 },
    { modelName: 'gpt-4o-mini', usageUsd: 1.0, rate: 1 },
    { modelName: 'claude-3', usageUsd: 1.0, rate: 0.8 }
  ]
  return billId === 11 ? of11 : [{ modelName: 'gpt-4o', usageUsd: 1.0, rate: 0.5 }]
}

const orderView = () => ({ id: 9, supplierUserId: 1, username: 'supp1', settledThrough: '2026-12-08',
  billCount: 2, settledUsage: 4.5, exchangeRate: 7.2, amount: 21.5, remark: '首轮',
  createdAt: 1765390000, createdByName: 'admin', bills: [], items: [] })

async function mountDialog() {
  const wrapper = mount(SupplierSettlementsDialog, {
    props: { supplier, visible: false },
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        'el-date-picker': true,
        'el-select': true,
        'el-option': true
      }
    }
  })
  // 打开弹窗（watch visible 才是拉数入口）
  await wrapper.setProps({ visible: true })
  await flushPromises()
  return wrapper
}

const buttonByText = (wrapper: ReturnType<typeof mount>, text: string) =>
  wrapper.findAll('button').find(b => b.text().includes(text))!

/** 行勾选框（selection 列的 checkbox，与其它列的输入区分开）。 */
const rowChecks = (wrapper: ReturnType<typeof mount>) =>
  wrapper.findAll('.el-table__body-wrapper .el-checkbox__original')

beforeAll(() => {
  if (!('ResizeObserver' in globalThis)) {
    globalThis.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    }
  }
  if (typeof globalThis.matchMedia !== 'function') {
    globalThis.matchMedia = (query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener() { /* noop */ },
      removeEventListener() { /* noop */ },
      addListener() { /* noop */ },
      removeListener() { /* noop */ },
      dispatchEvent: () => false
    }) as MediaQueryList
  }
})

beforeEach(() => {
  vi.clearAllMocks()
  document.body.innerHTML = ''
  mocks.listSupplierSettlements.mockResolvedValue({ code: 200, data: {
    list: [
      bill(),
      bill({ id: 12, billDate: '2026-12-07', usageUsd: 1.0, amountUsd: 0.5 }),
      bill({ id: 13, billDate: '2026-12-06', usageUsd: 1.0, amountUsd: 1.0,
        settled: true, settlementId: 5, settlementAmount: 7.2, exchangeRate: 7.2, settledAt: 1765300000 })
    ],
    count: 3, usageTotal: 5.5, amountTotal: 4.3, lastOrder
  }})
  mocks.listSettlementItems.mockImplementation(async(billId: number) =>
    ({ code: 200, data: itemsOf(billId) }))
  mocks.createSettlement.mockResolvedValue({ code: 200, data: orderView() })
  mocks.getSettlementOrder.mockResolvedValue({ code: 200, data: orderView() })
  mocks.listSettlementOrders.mockResolvedValue({ code: 200, data: {
    list: [orderView()], count: 1, usageTotal: 4.5, amountTotal: 21.5
  }})
})

describe('SupplierSettlementsDialog', () => {
  it('打开即拉：未结行可勾、已结行禁勾带该次金额；顶部「上次结算」摘要行', async() => {
    const wrapper = await mountDialog()
    expect(mocks.listSupplierSettlements).toHaveBeenCalledWith(1, {
      start: undefined, end: undefined, pageIndex: 1, pageSize: 10
    })

    expect(wrapper.text()).toContain('上次结算')
    expect(wrapper.text()).toContain('2026-12-06')
    expect(wrapper.text()).toContain('¥7.20')
    expect(wrapper.text()).toContain('已结算')
    expect(wrapper.text()).toContain('未结算')

    // 三行勾选框：已结行（13）禁勾
    const checks = rowChecks(wrapper)
    expect(checks).toHaveLength(3)
    expect(checks[2].attributes('disabled')).toBeDefined()
    expect(checks[0].attributes('disabled')).toBeUndefined()
  })

  it('未勾选时「结算选中」禁用；勾两行后可点并显示勾选摘要', async() => {
    const wrapper = await mountDialog()
    const btn = buttonByText(wrapper, '结算选中')
    expect(btn.attributes('disabled')).toBeDefined()

    // jsdom 不转发 label 点击、合成 click 也不产生 change，而 el-table 的
    // 行勾选挂在 input 的 change 上——逐行 trigger('change')
    const checks = rowChecks(wrapper)
    await checks[0].trigger('change')
    await checks[1].trigger('change')
    await flushPromises()

    expect(btn.attributes('disabled')).toBeUndefined()
    expect(wrapper.text()).toContain('已勾 2 天')
  })

  it('结算流程：勾选 → 确认段拉明细聚合子表（金额随汇率联动、合计预填）→ 提交口径 → 刷新', async() => {
    const wrapper = await mountDialog()
    const checks = rowChecks(wrapper)
    await checks[0].trigger('change')
    await checks[1].trigger('change')
    await flushPromises()

    await buttonByText(wrapper, '结算选中').trigger('click')
    await flushPromises()

    // 两张账单的明细都拉了
    expect(mocks.listSettlementItems).toHaveBeenCalledWith(11)
    expect(mocks.listSettlementItems).toHaveBeenCalledWith(12)

    // 子表预览：按模型聚合（gpt-4o 2.5 × 加权 0.5；gpt-4o-mini 1.0×1；
    // claude-3 1.0×0.8），汇率预填上次结算的 7.2 → 金额 9.00/7.20/5.76
    expect(wrapper.text()).toContain('gpt-4o')
    expect(wrapper.text()).toContain('claude-3')
    expect(wrapper.text()).toContain('¥9.00')
    expect(wrapper.text()).toContain('¥5.76')

    // 结算金额预填计算合计：7.2 × (1.25 + 1.0 + 0.8) = 21.96（金额输入
    // 六位小数口径，显示补齐尾零）
    const amountInput = wrapper.findAll('.el-dialog input.el-input__inner')
      .find(i => (i.element as HTMLInputElement).value === '21.960000')
    expect(amountInput).toBeDefined()

    // 手改金额 + 备注：提交以手改值为准
    await amountInput!.setValue('21.5')
    const remark = wrapper.find('.el-dialog textarea')
    await remark.setValue('首轮结算')
    await buttonByText(wrapper, '确认结算').trigger('click')
    await flushPromises()

    expect(mocks.createSettlement).toHaveBeenCalledWith(1, {
      billIds: [11, 12], exchangeRate: 7.2, amount: 21.5, remark: '首轮结算'
    })
    // 提交成功：确认段关上、账单面刷新
    expect(mocks.listSupplierSettlements).toHaveBeenCalledTimes(2)
  })

  it('汇率联动：改汇率后逐模型金额与计算合计跟着走', async() => {
    const wrapper = await mountDialog()
    const checks = rowChecks(wrapper)
    await checks[0].trigger('change')
    await buttonByText(wrapper, '结算选中').trigger('click')
    await flushPromises()

    // 汇率输入（input-number 的原生 input）：改成 8 → 勾的这一张（bill 11）
    // 上 gpt-4o 1.5 × 0.5 × 8 = 6.00、合计预填 20.40（8 × 2.55）
    const rateInput = wrapper.findAll('.el-dialog input.el-input__inner')
      .find(i => Number((i.element as HTMLInputElement).value) === 7.2)
    await rateInput!.setValue('8')
    await flushPromises()

    expect(wrapper.text()).toContain('¥6.00')
    expect(wrapper.text()).toContain('¥20.40')
    const amountInput = wrapper.findAll('.el-dialog input.el-input__inner')
      .find(i => (i.element as HTMLInputElement).value === '20.400000')
    expect(amountInput).toBeDefined()
  })

  it('汇率空着不提交：校验拦下，不发请求', async() => {
    const wrapper = await mountDialog()
    const checks = rowChecks(wrapper)
    await checks[0].trigger('change')
    await buttonByText(wrapper, '结算选中').trigger('click')
    await flushPromises()

    const rateInput = wrapper.findAll('.el-dialog input.el-input__inner')
      .find(i => Number((i.element as HTMLInputElement).value) === 7.2)
    await rateInput!.setValue('')
    await buttonByText(wrapper, '确认结算').trigger('click')
    await flushPromises()

    expect(mocks.createSettlement).not.toHaveBeenCalled()
  })

  it('已结行点「结算单」开结算单详情（母表 + 关联 + 子表）', async() => {
    const wrapper = await mountDialog()
    await buttonByText(wrapper, '结算单').trigger('click')
    await flushPromises()

    expect(mocks.getSettlementOrder).toHaveBeenCalledWith(5)
    expect(wrapper.text()).toContain('首轮') // 载荷里的备注上屏（orderView）
  })

  it('「结算日志」页签：切过去才拉该供应商的结算单清单（懒加载）', async() => {
    const wrapper = await mountDialog()
    // 打开停在「账单」页签：结算单清单不发请求
    expect(mocks.listSettlementOrders).not.toHaveBeenCalled()

    // 页签头是 .el-tabs__item（非 button），按文字点名
    const tab = wrapper.findAll('.el-tabs__item').find(t => t.text().includes('结算日志'))!
    await tab.trigger('click')
    await flushPromises()
    expect(mocks.listSettlementOrders).toHaveBeenCalledWith({
      supplierUserId: 1, includeSubs: true, keyword: undefined,
      start: undefined, end: undefined, pageIndex: 1, pageSize: 10
    })
    // 清单行是母表口径（结算到哪天 / 金额 / 备注）
    expect(wrapper.text()).toContain('2026-12-08')
    expect(wrapper.text()).toContain('¥21.50')
    expect(wrapper.text()).toContain('首轮')
  })
})
