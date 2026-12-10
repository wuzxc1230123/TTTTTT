import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import SettlementOrdersPanel from '@/components/nasub/SettlementOrdersPanel.vue'

/**
 * 「结算单」面板（后台「结算记录」页 + 供应商结算弹窗「结算日志」页签同
 * 源）：守四条主线——首拉口径（全库形态带供应商关键字与结算到哪天范围；
 * supplierId 形态固定供应商、没有关键字搜索）、行是母表口径（供应商/结算
 * 到哪天/覆盖天数/用量/汇率/结算金额/备注/经手人）、行上「明细」弹窗查看
 * 全部明细（母表 + 关联账单 + 子表，可修改）、窗口合计随筛选行（非仅本
 * 页）。
 */

const mocks = vi.hoisted(() => ({
  listSettlementOrders: vi.fn(),
  getSettlementOrder: vi.fn(),
  updateSettlementOrder: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listSettlementOrders: mocks.listSettlementOrders,
  getSettlementOrder: mocks.getSettlementOrder,
  updateSettlementOrder: mocks.updateSettlementOrder
}))

const orderRow = (over: Partial<{
  id: number; username: string; nickName: string; settledThrough: string
  billCount: number; settledUsage: number; exchangeRate: number; amount: number
  remark: string; createdAt: number; createdByName: string
}> = {}) => ({
  id: 9, supplierUserId: 1, username: 'supp1', nickName: '供一号',
  settledThrough: '2026-12-08', billCount: 2, settledUsage: 4.5,
  exchangeRate: 7.2, amount: 23.76, remark: '首轮结算',
  createdAt: 1765390000, createdByName: 'admin', bills: null, items: null,
  ...over
})

const pageOf = (rows: unknown[], count = rows.length) => ({ code: 200, data: {
  list: rows, count, usageTotal: 4.5, amountTotal: 23.76
}})

const orderView = () => ({
  id: 9, supplierUserId: 1, username: 'supp1', nickName: '供一号',
  settledThrough: '2026-12-08', billCount: 2, settledUsage: 4.5,
  exchangeRate: 7.2, amount: 23.76, remark: '首轮结算',
  createdAt: 1765390000, createdByName: 'admin',
  bills: [
    { id: 12, billDate: '2026-12-07', usageUsd: 1.0 },
    { id: 11, billDate: '2026-12-08', usageUsd: 3.5 }
  ],
  items: [{ modelName: 'gpt-4o', usageUsd: 2.5, rate: 0.6, amount: 10.8 }]
})

async function mountPanel(props?: { supplierId?: number }) {
  const wrapper = mount(SettlementOrdersPanel, {
    props,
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
  await flushPromises()
  return wrapper
}

const buttonByText = (wrapper: ReturnType<typeof mount>, text: string) =>
  wrapper.findAll('button').find(b => b.text().includes(text))!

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
  mocks.listSettlementOrders.mockResolvedValue(pageOf([orderRow(), orderRow({
    id: 8, username: 'supp2', nickName: '供二号', settledThrough: '2026-12-07',
    billCount: 1, settledUsage: 1.0, exchangeRate: 7, amount: 7,
    remark: '', createdAt: 1765300000
  })], 2))
  mocks.getSettlementOrder.mockResolvedValue({ code: 200, data: orderView() })
})

describe('SettlementOrdersPanel', () => {
  it('全库形态：首拉带关键字与范围口径；行是母表口径（供应商/结算到/汇率/金额/备注）；合计随筛选行', async() => {
    const wrapper = await mountPanel()
    expect(mocks.listSettlementOrders).toHaveBeenCalledWith({
      supplierUserId: undefined, keyword: undefined,
      start: undefined, end: undefined, pageIndex: 1, pageSize: 10
    })

    expect(wrapper.text()).toContain('supp1')
    expect(wrapper.text()).toContain('供一号')
    expect(wrapper.text()).toContain('2026-12-08')
    expect(wrapper.text()).toContain('覆盖 2 天')
    expect(wrapper.text()).toContain('¥23.76')
    expect(wrapper.text()).toContain('首轮结算')
    expect(wrapper.text()).toContain('admin')
    // 合计覆盖全部筛选行（非仅本页）
    expect(wrapper.text()).toContain('$4.5')
  })

  it('supplierId 形态（结算日志）：上送固定供应商、没有供应商关键字搜索', async() => {
    const wrapper = await mountPanel({ supplierId: 1 })
    expect(mocks.listSettlementOrders).toHaveBeenCalledWith({
      supplierUserId: 1, keyword: undefined,
      start: undefined, end: undefined, pageIndex: 1, pageSize: 10
    })
    // 供应商列与关键字筛选不出现（固定了供应商）
    expect(wrapper.text()).not.toContain('用户名 / 昵称模糊匹配')
    expect(wrapper.text()).not.toContain('供应商')
  })

  it('行上「明细」：弹窗查看全部明细（母表 + 关联账单 + 逐模型子表）', async() => {
    const wrapper = await mountPanel()
    await buttonByText(wrapper, '明细').trigger('click')
    await flushPromises()

    expect(mocks.getSettlementOrder).toHaveBeenCalledWith(9)
    // 母表口径 + 关联账单（这次结的哪几天）+ 逐模型子表都在详情里
    expect(wrapper.text()).toContain('2026-12-08')
    expect(wrapper.text()).toContain('gpt-4o')
    expect(wrapper.text()).toContain('¥10.80')
    expect(wrapper.text()).toContain('首轮结算')
    // 后台形态带「修改」入口（重新修改备注/汇率/结算金额）
    expect(wrapper.findAll('button').find(b => b.text().includes('修改'))).toBeDefined()
  })

  it('空清单：结算单空态文案说话（去供应商页做结算）', async() => {
    mocks.listSettlementOrders.mockResolvedValue(pageOf([], 0))
    const wrapper = await mountPanel()
    expect(wrapper.text()).toContain('还没有结算单')
  })
})
