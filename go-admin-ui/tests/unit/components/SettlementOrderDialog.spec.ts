import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import SettlementOrderDialog from '@/components/nasub/SettlementOrderDialog.vue'

/**
 * 结算单详情弹窗：守四条主线——打开即拉全量视图（母表摘要 + 关联账单 +
 * 逐模型子表）；只读面（editable=false）没有「修改」；修改段改汇率时子表
 * 金额按新汇率联动重算（用量与折扣不动）、合计提示跟着走；保存上送
 * 汇率/金额/备注并回读刷新（emit updated 供父面重拉）。
 */

const mocks = vi.hoisted(() => ({
  getSettlementOrder: vi.fn(),
  updateSettlementOrder: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  getSettlementOrder: mocks.getSettlementOrder,
  updateSettlementOrder: mocks.updateSettlementOrder
}))

const orderView = (over: Partial<{ exchangeRate: number; amount: number; remark: string }> = {}) => ({
  id: 5, supplierUserId: 1, username: 'supp1', settledThrough: '2026-12-08',
  billCount: 2, settledUsage: 4.5, exchangeRate: 7.2, amount: 23.76,
  remark: '首次结算', createdAt: 1765300000, createdByName: 'admin',
  bills: [
    { id: 12, billDate: '2026-12-07', usageUsd: 1.0 },
    { id: 11, billDate: '2026-12-08', usageUsd: 3.5 }
  ],
  items: [
    { modelName: 'gpt-4o', usageUsd: 2.5, rate: 0.6, amount: 10.8 },
    { modelName: 'gpt-4o-mini', usageUsd: 1.0, rate: 1, amount: 7.2 },
    { modelName: 'claude-3', usageUsd: 1.0, rate: 0.8, amount: 5.76 }
  ],
  ...over
})

async function mountDialog(editable: boolean) {
  const wrapper = mount(SettlementOrderDialog, {
    props: { orderId: 5, editable, visible: false },
    global: {
      plugins: [ElementPlus],
      stubs: { teleport: true }
    }
  })
  await wrapper.setProps({ visible: true })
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
})

beforeEach(() => {
  vi.clearAllMocks()
  document.body.innerHTML = ''
  mocks.getSettlementOrder.mockResolvedValue({ code: 200, data: orderView() })
})

describe('SettlementOrderDialog', () => {
  it('打开即拉：母表摘要 + 关联账单（哪几天、各耗多少）+ 逐模型子表', async() => {
    const wrapper = await mountDialog(true)
    expect(mocks.getSettlementOrder).toHaveBeenCalledWith(5)

    expect(wrapper.text()).toContain('2026-12-08')
    expect(wrapper.text()).toContain('首次结算')
    expect(wrapper.text()).toContain('¥23.76')
    // 子表：模型行带折扣与金额
    expect(wrapper.text()).toContain('gpt-4o')
    expect(wrapper.text()).toContain('¥10.80')
    // 关联账单：两天的账各耗多少
    expect(wrapper.text()).toContain('2026-12-07')
    expect(wrapper.text()).toContain('$3.5')
    // 经手人由视图解析
    expect(wrapper.text()).toContain('admin')
  })

  it('只读面（editable=false）没有「修改」入口', async() => {
    const wrapper = await mountDialog(false)
    expect(wrapper.findAll('button').find(b => b.text().includes('修改'))).toBeUndefined()
  })

  it('修改流：改汇率时子表金额按新汇率联动重算、提示合计跟着走；保存上送新值并回读', async() => {
    const updated = orderView({ exchangeRate: 8, amount: 26.4, remark: '汇率更正' })
    mocks.updateSettlementOrder.mockResolvedValue({ code: 200, data: updated })
    const wrapper = await mountDialog(true)

    await buttonByText(wrapper, '修改').trigger('click')
    await flushPromises()

    // 改汇率 → gpt-4o 金额 2.5 × 0.6 × 8 = 12.00；用量与折扣不动
    const rateInput = wrapper.findAll('input.el-input__inner')
      .find(i => Number((i.element as HTMLInputElement).value) === 7.2)
    await rateInput!.setValue('8')
    await flushPromises()
    expect(wrapper.text()).toContain('¥12.00')
    expect(wrapper.text()).toContain('$2.5')

    // 手改结算金额 + 备注，保存上送新值（金额输入六位小数口径，显示补齐尾零）
    const amountInput = wrapper.findAll('input.el-input__inner')
      .find(i => (i.element as HTMLInputElement).value === '23.760000')
    await amountInput!.setValue('26.4')
    const remark = wrapper.find('textarea')
    await remark.setValue('汇率更正')
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()

    expect(mocks.updateSettlementOrder).toHaveBeenCalledWith(5, {
      exchangeRate: 8, amount: 26.4, remark: '汇率更正'
    })
    // 保存成功：回读的视图上屏（新金额），父面收到 updated
    expect(wrapper.text()).toContain('¥26.40')
    expect(wrapper.emitted('updated')).toHaveLength(1)
  })
})
