import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { createPinia } from 'pinia'
import { i18n } from '@/lang'
import SettlementLog from '@/views/nasub/settlement-log/index.vue'

/**
 * 结账记录页（跨供应商流水）：每一行的补记标记。后端的日志行只带期间口径
 * 的 madeAt（= COALESCE(paid_at, created_at)），不带 paidAt——补记的款 madeAt
 * 是它自己的期间时间，未补记时就是录入时间。页面先前按 paidAt 判补记，那个
 * 字段永远不会来，标记从没亮过。
 */

const mocks = vi.hoisted(() => ({
  listAllSettlements: vi.fn()
}))

vi.mock('@/api/nasub', () => mocks)

const t = (key: string) => i18n.global.t(key)

/** 一笔结账的录入时间；期间时间由各行自己给。 */
const recordedAt = 1798000000

const settlement = (id: number, madeAt: number) => ({
  id, userId: 7, username: 'sup_a', nickName: '供应商A',
  amountUsd: 100, usedUsd: 20, settleUsd: 10, exchangeRate: 7, note: '',
  reversesId: 0, reversed: 0, createdAt: recordedAt, by: 'admin', madeAt, items: []
})

const backfillMark = t('nasub.settlementLog.backfillMark')

// 当期登记、补记到 30 天前、期间与录入只差半分钟——最后一种不算补记
const rows = [settlement(1, recordedAt), settlement(2, recordedAt - 30 * 86400), settlement(3, recordedAt - 30)]

beforeAll(() => {
  // jsdom 没有 ResizeObserver（el-table 挂载时要观察容器）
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
  mocks.listAllSettlements.mockImplementation(async() => ({
    code: 200,
    data: { list: rows, count: rows.length, sumUsd: 300 }
  }))
})

async function mountPage(list = rows) {
  mocks.listAllSettlements.mockImplementation(async() => ({
    code: 200,
    data: { list, count: list.length, sumUsd: 300 }
  }))
  const wrapper = mount(SettlementLog, {
    global: {
      plugins: [ElementPlus, createPinia()],
      stubs: {
        teleport: true,
        SettlementDetailDialog: true,
        SettleBillChannelsDialog: true,
        'el-date-picker': true,
        // 列定义在默认槽里：包进真 el-table，让每一列按真实行渲染
        ProTable: {
          props: ['table'],
          template: '<div class="protable-stub"><slot name="search" />' +
            '<el-table :data="table.rows" row-key="id"><slot /></el-table>' +
            '<slot name="footer" /></div>'
        }
      }
    }
  })
  await flushPromises()
  return wrapper
}

const bodyRows = (wrapper: Awaited<ReturnType<typeof mountPage>>) =>
  wrapper.findAll('tbody .el-table__row')

const tagsIn = (row: { findAll: (s: string) => Array<{ text: () => string }> }) =>
  row.findAll('.rev-tag').map(tag => tag.text().trim())

describe('结账记录 · 补记标记', () => {
  it('只有期间时间离开录入时间的行带「补记」；当期登记与一分钟内补记的不带', async() => {
    const wrapper = await mountPage()
    expect(mocks.listAllSettlements).toHaveBeenCalledTimes(1)

    const shown = bodyRows(wrapper)
    expect(shown).toHaveLength(3)
    expect(tagsIn(shown[0])).toEqual([])
    expect(tagsIn(shown[1])).toEqual([backfillMark])
    expect(tagsIn(shown[2])).toEqual([])
    // 补记行的时间列是它自己的期间时间，与另两行（录入时间）不同
    const times = shown.map(row => row.find('.time-link').text().trim())
    expect(times[0]).toBe(times[2])
    expect(times[1]).not.toBe(times[0])
  })

  it('冲销行照旧带冲销标记；补记的冲销行两个标记都在', async() => {
    const wrapper = await mountPage([settlement(4, recordedAt), { ...settlement(5, recordedAt - 86400), reversesId: 9 }])
    const shown = bodyRows(wrapper)
    expect(shown).toHaveLength(2)
    expect(tagsIn(shown[0])).toEqual([])
    expect(tagsIn(shown[1])).toEqual([t('nasub.users.reversedTag') + '#9', backfillMark])
  })
})
