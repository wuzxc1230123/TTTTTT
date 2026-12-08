import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { i18n } from '@/lang'
import SupplierSettleConfirmDialog from '@/components/nasub/SupplierSettleConfirmDialog.vue'
import type { SettleBillRow } from '@/api/nasub'

/**
 * 「登记结账」第二步：结算确认（从供应商管理页拆出）。锁三件事——合计与
 * 自动支付金额怎么来（勾选账单的冻结值 ÷ 上次登记的汇率）、改汇率金额跟着
 * 重算、提交体只带账单 id 与金额并记住这次的汇率。
 */

const mocks = vi.hoisted(() => ({
  recordSettlement: vi.fn(async() => ({ code: 200, data: null }))
}))

vi.mock('@/api/nasub', () => mocks)

// 只把 ElMessage 换成桩（登记成功会弹提示）；其余 element-plus 原样
vi.mock('element-plus', async importOriginal => ({
  ...(await importOriginal<typeof import('element-plus')>()),
  ElMessage: { error: vi.fn(), success: vi.fn(), warning: vi.fn() }
}))

const t = (key: string) => i18n.global.t(key)

const bill = (id: number, faceUsd: number, payableUsd: number): SettleBillRow => ({
  billId: id, billDate: '2026-12-04', supplyId: 17, label: `batch-${id}`, type: 1,
  groupId: 3, group: '大厂A', faceUsd, rate: 0.5, payableUsd
})

// 面额合计 2.00、应付合计 1.00
const bills = [bill(11, 1.2, 0.6), bill(12, 0.8, 0.4)]

beforeAll(() => {
  // jsdom 没有 ResizeObserver（el-dialog 挂载要用）
  if (!('ResizeObserver' in globalThis)) {
    globalThis.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    }
  }
  if (!window.matchMedia) {
    window.matchMedia = ((query: string) => ({
      matches: false, media: query, onchange: null,
      addListener() {}, removeListener() {},
      addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false }
    })) as unknown as typeof window.matchMedia
  }
})

beforeEach(() => {
  mocks.recordSettlement.mockClear()
  localStorage.removeItem('nasub.exchangeRate')
})

/** 挂载即打开：合计、汇率与自动金额在打开那一拍算好，挂完落定再交给用例。 */
async function mountDialog(level = 1) {
  const wrapper = mount(SupplierSettleConfirmDialog, {
    props: { visible: true, userId: 7, level, bills },
    global: {
      plugins: [ElementPlus],
      stubs: { teleport: true, 'el-date-picker': true }
    }
  })
  await flushPromises()
  await flushPromises()
  return wrapper
}

type Wrapper = Awaited<ReturnType<typeof mountDialog>>

/** 汇率框与支付金额框（两个 el-input-number，按表单次序）的显示值。 */
const shown = (wrapper: Wrapper) =>
  wrapper.findAll('.el-input-number input').map(i => (i.element as HTMLInputElement).value)

const confirmBtn = (wrapper: Wrapper) =>
  wrapper.findAll('button').find(b => b.text().includes(t('common.dialogConfirm')))!

describe('SupplierSettleConfirmDialog 结算确认', () => {
  it('打开按勾选算合计，带出上次登记的汇率，支付金额回到自动值', async() => {
    localStorage.setItem('nasub.exchangeRate', '7.2')
    const wrapper = await mountDialog()
    const text = wrapper.find('.el-dialog').text()
    expect(text).toContain(t('nasub.users.settleBills'))
    // 面额合计 / 应付合计，各 5 位
    expect(text).toContain('2.00000')
    expect(text).toContain('1.00000')
    // 1.00 ÷ 7.2 = 0.138… → 0.14
    expect(shown(wrapper)).toEqual(['7.2000', '0.14'])

    // 没记过汇率：默认 6.7，1.00 ÷ 6.7 = 0.149… → 0.15
    localStorage.removeItem('nasub.exchangeRate')
    const fresh = await mountDialog()
    expect(shown(fresh)).toEqual(['6.7000', '0.15'])
  })

  it('改汇率金额跟着重算；登记只提交账单 id 与金额，并记住这次的汇率', async() => {
    const wrapper = await mountDialog()
    await wrapper.findAll('.el-input-number input')[0].setValue('5')
    await flushPromises()
    expect(shown(wrapper)).toEqual(['5.0000', '0.20'])

    await confirmBtn(wrapper).trigger('click')
    await flushPromises()
    expect(mocks.recordSettlement).toHaveBeenCalledTimes(1)
    expect(mocks.recordSettlement).toHaveBeenCalledWith(7, {
      amountUsd: 0.2, exchangeRate: 5, note: '', paidAt: undefined, billIds: [11, 12]
    })
    expect(localStorage.getItem('nasub.exchangeRate')).toBe('5')
    // 关窗 + 通知第一步，两条都对外发
    expect(wrapper.emitted('update:visible')?.at(-1)).toEqual([false])
    expect(wrapper.emitted('done')).toHaveLength(1)
  })

  it('子供应商发起的登记：确认页说明流水落在总代名下', async() => {
    const hint = t('nasub.users.settledByMasterHint')
    expect((await mountDialog(3)).find('.el-dialog').text()).toContain(hint)
    expect((await mountDialog(1)).find('.el-dialog').text()).not.toContain(hint)
  })
})
