import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import SupplierSettlementRecordsDialog from '@/components/nasub/SupplierSettlementRecordsDialog.vue'

/**
 * 供应商「结算记录」弹窗：守三条主线——打开即按家族口径拉该供应商的日
 * 账单清单（listSupplierSettlements，settled 不传 = 全部）；标题带供应商
 * 名；清单行是账单口径（账单日/用量/状态/结算金额/汇率）。清单、明细与
 * 修改的完整行为由后台「结算记录」页形态（AdminSettlementBillsPanel）承
 * 载，不在本弹窗重复覆盖。
 */

const mocks = vi.hoisted(() => ({
  listSupplierSettlements: vi.fn(),
  listSettlements: vi.fn(),
  listSettlementItems: vi.fn(),
  listPortalSettlementItems: vi.fn(),
  listBillUsages: vi.fn(),
  updateSettlementOrder: vi.fn()
}))

vi.mock('@/api/nasub', () => ({ ...mocks }))

const supplier = { id: 1, username: 'supp1', nickName: '供一号', roleId: 3, roleName: '供应商',
  discountGroupId: 1, discountGroupName: '默认组', enabled: true, createdAt: 1765300000 }

const billRow = { id: 5, supplierUserId: 1, username: 'supp1', nickName: '供一号',
  billDate: '2026-12-08', usageUsd: 4.5, amountUsd: 3.3, updatedAt: 1765390000,
  settled: true, settlementId: 9, settlementAmount: 23.76, exchangeRate: 7.2,
  remark: '首轮结算', settledAt: 1765390000 }

async function mountDialog() {
  const wrapper = mount(SupplierSettlementRecordsDialog, {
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
  // 打开弹窗（AdminSettlementBillsPanel 挂载即拉数）
  await wrapper.setProps({ visible: true })
  await flushPromises()
  return wrapper
}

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
    list: [billRow], count: 1, usageTotal: 4.5, amountTotal: 3.3, lastOrder: null
  }})
})

describe('SupplierSettlementRecordsDialog', () => {
  it('打开即按家族口径拉该供应商的账单清单（settled 不传 = 全部）', async() => {
    await mountDialog()
    expect(mocks.listSupplierSettlements).toHaveBeenCalledWith(1, {
      start: undefined, end: undefined, settled: undefined, pageIndex: 1, pageSize: 10
    })
  })

  it('标题带供应商名；清单行是账单口径（账单日/用量/状态/结算金额/汇率）', async() => {
    const wrapper = await mountDialog()
    expect(wrapper.text()).toContain('结算记录')
    expect(wrapper.text()).toContain('supp1')
    expect(wrapper.text()).toContain('2026-12-08')
    expect(wrapper.text()).toContain('$4.50')
    expect(wrapper.text()).toContain('已结算')
    expect(wrapper.text()).toContain('¥23.76')
    expect(wrapper.text()).toContain('7.2')
  })
})
