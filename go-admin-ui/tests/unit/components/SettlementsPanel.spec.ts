import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import SettlementsPanel from '@/components/nasub/SettlementsPanel.vue'

/**
 * 工作台「结算记录」面板（/nasub/portal/settlements）：守四条主线——首拉
 * 口径（无过滤全量、最近优先、走工作台端点）、窗口用量合计随筛选行（非
 * 仅本页）、状态列（已结行带该次结算金额；工作台只读，没有结算单/修改一
 * 类的后台入口）、页头「上次结算」摘要行（最近一张结算单）与行上「明细」
 * 打开逐模型明细弹窗（按账单缓存，同账单再看免请求）。
 */

const mocks = vi.hoisted(() => ({
  listPortalSettlements: vi.fn(),
  listPortalSettlementItems: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listPortalSettlements: mocks.listPortalSettlements,
  listPortalSettlementItems: mocks.listPortalSettlementItems
}))

// 账单行：口径只承载消耗（账单日 / 用量 / 生成时间）+ 结算关联字段
const bill = (over: Partial<{
  id: number; billDate: string; usageUsd: number; amountUsd: number
  settled: boolean; settlementId: number; settlementAmount: number; exchangeRate: number; remark: string
  settledAt: number
}> = {}) => ({
  id: 11, supplierUserId: 1, username: '', nickName: '', billDate: '2026-12-08',
  usageUsd: 3.5, amountUsd: 2.8, updatedAt: 1765300000,
  settled: false, settlementId: 0, settlementAmount: 0, exchangeRate: 0, remark: '', settledAt: 0,
  ...over
})

const lastOrder = { id: 5, supplierUserId: 1, username: 'supp1', nickName: '',
  settledThrough: '2026-12-07', billCount: 2, settledUsage: 4.5, exchangeRate: 7.2,
  amount: 23.76, remark: '首次结算', createdAt: 1765300000, createdByName: 'admin',
  bills: null, items: null }

const pageOf = (rows: unknown[], count = rows.length, last: unknown = null) => ({ code: 200, data: {
  list: rows, count, usageTotal: 3.5, amountTotal: 2.8, lastOrder: last
}})

async function mountPanel() {
  const wrapper = mount(SettlementsPanel, {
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
  // jsdom 没有 ResizeObserver（el-table/el-dialog 挂载时要观察容器）
  if (!('ResizeObserver' in globalThis)) {
    globalThis.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    }
  }
  // jsdom 也没有 matchMedia（ProTable 的窄屏换卡片判断要用）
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
  mocks.listPortalSettlements.mockResolvedValue(pageOf([bill(), bill({
    id: 12, billDate: '2026-12-07',
    settled: true, settlementId: 5, settlementAmount: 23.76, exchangeRate: 7.2,
    remark: '首次结算', settledAt: 1765300000
  })], 2, lastOrder))
  mocks.listPortalSettlementItems.mockResolvedValue({ code: 200, data: [
    { modelName: 'gpt-4o', usageUsd: 1.5, rate: 0.6667, amountUsd: 1.0 }
  ] })
})

describe('SettlementsPanel', () => {
  it('首拉走工作台端点：无过滤全量；行上带账单日与用量；窗口合计随筛选行', async() => {
    const wrapper = await mountPanel()
    expect(mocks.listPortalSettlements).toHaveBeenCalledWith({
      start: undefined, end: undefined, pageIndex: 1, pageSize: 10
    })
    expect(wrapper.text()).toContain('2026-12-08')
    // 合计覆盖全部筛选行（非仅本页）
    expect(wrapper.text()).toContain('3.5')
  })

  it('状态列：未结行「未结算」、已结行「已结算」带该次金额；工作台只读没有后台入口', async() => {
    const wrapper = await mountPanel()

    expect(wrapper.text()).toContain('未结算')
    expect(wrapper.text()).toContain('已结算')
    expect(wrapper.text()).toContain('¥23.76')
    // 只读面：没有「结算单」「修改」一类的后台按钮
    expect(wrapper.findAll('button').find(b => b.text().includes('结算单'))).toBeUndefined()
    expect(wrapper.findAll('button').find(b => b.text().includes('修改'))).toBeUndefined()
  })

  it('页头「上次结算」摘要行：结算到哪天 / 结了多少 / 谁结的', async() => {
    const wrapper = await mountPanel()
    expect(wrapper.text()).toContain('上次结算')
    expect(wrapper.text()).toContain('2026-12-07')
    expect(wrapper.text()).toContain('¥23.76')
    expect(wrapper.text()).toContain('admin')
  })

  it('行上「明细」：拉该账单的逐模型明细（工作台端点）；同账单再看走缓存', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '明细').trigger('click')
    await flushPromises()
    expect(mocks.listPortalSettlementItems).toHaveBeenCalledWith(11)
    expect(wrapper.text()).toContain('gpt-4o')

    // 关掉再开同一张：命中缓存，不重复请求
    await buttonByText(wrapper, '明细').trigger('click')
    await flushPromises()
    expect(mocks.listPortalSettlementItems).toHaveBeenCalledTimes(1)
  })

  it('空清单：门户口径的空态文案', async() => {
    mocks.listPortalSettlements.mockResolvedValue(pageOf([], 0))
    const wrapper = await mountPanel()
    expect(wrapper.text()).toContain('你在筛选范围内还没有账单')
  })
})
