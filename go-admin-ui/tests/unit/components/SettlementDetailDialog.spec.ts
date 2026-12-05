import { describe, it, expect, beforeAll } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { i18n } from '@/lang'
import SettlementDetailDialog from '@/components/nasub/SettlementDetailDialog.vue'
import type { SettlementItemRow } from '@/api/nasub'

/**
 * 结账明细弹窗（结账日志与供应商管理共用）：一笔流水覆盖了哪些账单。
 * 三种口径同一张表——批次账单（当前口径）带账单日、分类·分组；存量渠道
 * 账单带模板；更早的冻结明细没有账单日，这时才出现结算窗口列。
 * 金额全部取流水的冻结值。
 */

const t = (key: string) => i18n.global.t(key)

const supplyLine = (over: Partial<SettlementItemRow> = {}): SettlementItemRow => ({
  kind: 'supply', billId: 11, billDate: '2026-12-04', supplyId: 17, name: '客户A',
  type: 1, group: '大厂A', channelCount: 3, template: '', pool: '',
  faceUsd: 0.3, rate: 0.5, payableUsd: 0.15, windowStart: 1700000000, windowEnd: 1700086400,
  ...over
})

const channelLine = (over: Partial<SettlementItemRow> = {}): SettlementItemRow => ({
  kind: 'channel', billId: 12, billDate: '2026-11-30', channelId: 910001, name: '旧渠道',
  template: 'tpl-x', pool: 'mock-site',
  faceUsd: 0.25, rate: 1, payableUsd: 0.25, windowStart: 1700000000, windowEnd: 1700086400,
  ...over
})

const itemLine = (over: Partial<SettlementItemRow> = {}): SettlementItemRow => ({
  kind: 'item', channelId: 910002, name: '更早的渠道', template: 'tpl-y', pool: 'mock-site',
  faceUsd: 0.1, rate: 1, payableUsd: 0.1, windowStart: 1700000000, windowEnd: 1700086400,
  ...over
})

const payment = (items: SettlementItemRow[], over: Record<string, unknown> = {}) => ({
  amountUsd: 30, usedUsd: 70, settleUsd: 35, exchangeRate: 6.7, note: '十二月结款',
  createdAt: 1700086400, madeAt: 1700086400, reversed: 0, items, ...over
})

function mountDialog(row: ReturnType<typeof payment>) {
  return mount(SettlementDetailDialog, {
    props: { visible: true, payment: row },
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        // el-pagination 内含 el-select，真 el-select 在 jsdom 里递归更新到爆栈
        // （见 TemplatesPanel.spec 同款替身）：桩成分页器行为替身
        'el-pagination': {
          name: 'PagerStub',
          props: ['currentPage', 'pageSize', 'total'],
          emits: ['update:currentPage', 'update:pageSize'],
          template: '<div class="pager-stub" />'
        },
        'el-select': { template: '<div class="select-stub" />', props: ['modelValue'] },
        'el-option': { props: ['label', 'value'], template: '<div class="option-stub">{{ label }}</div>' }
      }
    }
  })
}

const textOf = async(wrapper: Awaited<ReturnType<typeof openDialog>>) => {
  await flushPromises()
  return wrapper.find('.el-dialog').text()
}

async function openDialog(row: ReturnType<typeof payment>) {
  const wrapper = mountDialog(row)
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
  if (!window.matchMedia) {
    window.matchMedia = ((query: string) => ({
      matches: false, media: query, onchange: null,
      addListener() {}, removeListener() {},
      addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false }
    })) as unknown as typeof window.matchMedia
  }
})

describe('SettlementDetailDialog 结账明细', () => {
  it('批次账单行：渠道类型·渠道分组分列与冻结的面额/折扣/应付', async() => {
    const text = await textOf(await openDialog(payment([supplyLine()])))
    expect(text).toContain(t('nasub.users.itemsTitle'))
    expect(text).toContain('客户A')
    // 分类号 1 按类型目录显示名字，分组名单独一列
    expect(text).toContain('OpenAI')
    expect(text).toContain('大厂A')
    expect(text).toContain('0.30000')
    expect(text).toContain('0.15000')
    // 批次账单都有账单日：不出结算窗口列，也没有模板列
    expect(text).not.toContain(t('nasub.settlementLog.window'))
    expect(text).not.toContain(t('nasub.settlements.template'))
  })

  it('表头金额取冻结值，支付金额是净额（扣掉已冲销）', async() => {
    const text = await textOf(await openDialog(payment([supplyLine()], { amountUsd: 30, reversed: 10 })))
    expect(text).toContain('70.00000')
    expect(text).toContain('35.00000')
    expect(text).toContain('6.7')
    expect(text).toContain('20.00')
    expect(text).toContain('十二月结款')
  })

  it('存量渠道账单：显示模板，没有渠道数', async() => {
    const text = await textOf(await openDialog(payment([channelLine()])))
    expect(text).toContain('旧渠道')
    expect(text).toContain('tpl-x')
    // 站点列已下线：行数据即便带 pool 也不再展示
    expect(text).not.toContain('mock-site')
    expect(text).not.toContain(t('nasub.channels.pool'))
    expect(text).not.toContain(t('nasub.settlementLog.window'))
  })

  it('混入更早的冻结明细（无账单日）时才出现结算窗口列', async() => {
    const wrapper = await openDialog(payment([supplyLine(), itemLine()]))
    const text = wrapper.find('.el-dialog').text().replace(/\s+/g, ' ')
    expect(text).toContain(t('nasub.settlementLog.window'))
    expect(text).toContain('更早的渠道')
  })

  it('明细超过一页时分页，换一笔流水回到第一页', async() => {
    const many = Array.from({ length: 12 }, (_, i) =>
      supplyLine({ billId: 100 + i, supplyId: 50 + i, name: `批次${i}` }))
    const wrapper = await openDialog(payment(many))
    let rows = wrapper.findAll('.el-table__body tr')
    expect(rows.length).toBe(10)

    wrapper.findComponent({ name: 'PagerStub' }).vm.$emit('update:currentPage', 2)
    await flushPromises()
    rows = wrapper.findAll('.el-table__body tr')
    expect(rows.length).toBe(2)
    expect(wrapper.find('.el-dialog').text()).toContain('批次11')

    await wrapper.setProps({ payment: payment([supplyLine()]) })
    rows = wrapper.findAll('.el-table__body tr')
    expect(rows.length).toBe(1)
    expect(wrapper.find('.el-dialog').text()).toContain('客户A')
  })

  it('没有关联账单时给出说明', async() => {
    const text = await textOf(await openDialog(payment([])))
    expect(text).toContain(t('nasub.users.noItems'))
  })
})
