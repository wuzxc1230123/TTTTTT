import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import SettlementsPanel from '@/components/nasub/SettlementsPanel.vue'

/**
 * 「结算记录」面板：守五条主线——首拉口径（无过滤全量、最近优先）、供
 * 应商关键字与账单日范围收窄上送、窗口合计随筛选行（非仅本页）、行上
 * 「明细」打开逐模型明细弹窗（按账单缓存，同账单再看免请求）、三口径
 * 列与「标记结算」（距上次结算 / 累计实时聚合；后台行上标记结算到本行
 * 日期，已结清行禁用；portal 面显示「上次结算」锚点）。
 */

const mocks = vi.hoisted(() => ({
  listSettlements: vi.fn(),
  listSettlementItems: vi.fn(),
  listPortalSettlements: vi.fn(),
  listPortalSettlementItems: vi.fn(),
  markSettled: vi.fn(),
  recomputeSettlements: vi.fn(),
  confirm: vi.fn(),
  message: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listSettlements: mocks.listSettlements,
  listSettlementItems: mocks.listSettlementItems,
  listPortalSettlements: mocks.listPortalSettlements,
  listPortalSettlementItems: mocks.listPortalSettlementItems,
  markSettled: mocks.markSettled,
  recomputeSettlements: mocks.recomputeSettlements
}))

// ElMessageBox/ElMessage 局部替换（组件里直接按名导入，测确认流要在不弹
// 真窗的前提下走通）；其余（组件库本体）保持原样——面板挂载仍用插件。
vi.mock('element-plus', async importOriginal => {
  const mod = await importOriginal<typeof import('element-plus')>()
  return {
    ...mod,
    ElMessageBox: { confirm: mocks.confirm },
    ElMessage: { success: mocks.message }
  }
})

const bill = (over: Partial<{
  id: number; username: string; nickName: string; billDate: string; usageUsd: number; amountUsd: number
  settledThrough: string; sinceSettleUsage: number; sinceSettleAmount: number
  cumulativeUsage: number; cumulativeAmount: number; reconcileState: string
}> = {}) => ({
  id: 11, supplierUserId: 1, username: 'supp1', nickName: '供一号', billDate: '2026-12-08',
  usageUsd: 3.5, amountUsd: 2.8, logRows: 1750000, generatedName: '定时', updatedAt: 1765300000,
  settledThrough: '', sinceSettleUsage: 4.5, sinceSettleAmount: 3.3,
  cumulativeUsage: 4.5, cumulativeAmount: 3.3, reconcileState: '', ...over
})

const pageOf = (rows: unknown[], count = rows.length, mark: unknown = null) => ({ code: 200, data: {
  list: rows, count, usageTotal: 3.5, amountTotal: 2.8, mark
}})

async function mountPanel(portal = false) {
  const wrapper = mount(SettlementsPanel, {
    props: portal ? { portal: true } : {},
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        // el-date-picker 与 el-select 同理：jsdom 下的递归观察换稳定挂载；
        // 日期过滤经面板持有的 range 状态直设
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
  mocks.listSettlements.mockResolvedValue(pageOf([bill(), bill({ id: 12, username: 'supp2', billDate: '2026-12-07' })], 2))
  mocks.listSettlementItems.mockResolvedValue({ code: 200, data: [
    { modelName: 'gpt-4o', usageUsd: 1.5, rate: 0.6667, amountUsd: 1.0 }
  ] })
  mocks.confirm.mockResolvedValue(undefined)
  mocks.markSettled.mockResolvedValue({ code: 200, data: { settledThrough: '2026-12-08' }})
  mocks.recomputeSettlements.mockResolvedValue({ code: 200, data: { written: 0 }})
})

describe('SettlementsPanel', () => {
  it('首拉全量：无关键字无日期；行上带供应商与账单日；窗口合计随筛选行', async() => {
    const wrapper = await mountPanel()
    expect(mocks.listSettlements).toHaveBeenCalledWith({
      keyword: undefined, start: undefined, end: undefined, pageIndex: 1, pageSize: 10
    })
    expect(wrapper.text()).toContain('supp1')
    expect(wrapper.text()).toContain('2026-12-08')
    // 合计覆盖全部筛选行（非仅本页）
    expect(wrapper.text()).toContain('3.5')
    expect(wrapper.text()).toContain('2.8')
  })

  it('三口径列：距上次结算 / 累计实时聚合展示，锚点未落的行标「未结算」', async() => {
    mocks.listSettlements.mockResolvedValue(pageOf([
      bill(), // 未结算行：since = cumulative（从未结算）
      bill({ id: 12, billDate: '2026-12-07', settledThrough: '2026-12-07', sinceSettleAmount: 0, sinceSettleUsage: 0 })
    ], 2))
    const wrapper = await mountPanel()

    // 两列表头都在
    expect(wrapper.text()).toContain('距上次结算（美元）')
    expect(wrapper.text()).toContain('累计消耗（美元）')
    expect(wrapper.text()).toContain('结算到')
    // 未结算行：锚点列显示「未结算」；聚合数字上屏
    expect(wrapper.text()).toContain('未结算')
    expect(wrapper.text()).toContain('3.3')
  })

  it('对账列：四态徽标 + 未核对兜底，按行状态渲染', async() => {
    mocks.listSettlements.mockResolvedValue(pageOf([
      bill({ id: 21, reconcileState: 'ok' }),
      bill({ id: 22, billDate: '2026-12-07', reconcileState: 'diff' }),
      bill({ id: 23, billDate: '2026-12-06', reconcileState: 'deferred' }),
      bill({ id: 24, billDate: '2026-12-05' }) // reconcileState 空：未核对兜底
    ], 4))
    const wrapper = await mountPanel()

    expect(wrapper.text()).toContain('对账')
    expect(wrapper.text()).toContain('一致')
    expect(wrapper.text()).toContain('有差异')
    expect(wrapper.text()).toContain('日志未收全')
    expect(wrapper.text()).toContain('未核对') // reconcileState 空的行兜底文案
  })

  it('行上「重算该日」：确认后按本行日期全量重算并刷新；取消不重算', async() => {
    mocks.recomputeSettlements.mockResolvedValue({ code: 200, data: { written: 2 }})
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '重算该日').trigger('click')
    await flushPromises()
    // 确认文案带日期；落参是本行账单日、不按当前折扣重算
    expect(mocks.confirm).toHaveBeenCalledTimes(1)
    expect(String(mocks.confirm.mock.calls[0][0])).toContain('2026-12-08')
    expect(mocks.recomputeSettlements).toHaveBeenCalledWith('2026-12-08', false)
    expect(mocks.message).toHaveBeenCalledTimes(1)
    expect(String(mocks.message.mock.calls[0][0])).toContain('2')
    expect(mocks.listSettlements).toHaveBeenCalledTimes(2) // 成功后刷新

    // 确认被拒绝：不重算、不刷新
    mocks.confirm.mockRejectedValueOnce(new Error('cancel'))
    await buttonByText(wrapper, '重算该日').trigger('click')
    await flushPromises()
    expect(mocks.recomputeSettlements).toHaveBeenCalledTimes(1)
    expect(mocks.listSettlements).toHaveBeenCalledTimes(2)
  })

  it('行上「标记结算」：确认后按本行日期落锚并刷新清单；已结清的行禁用', async() => {
    const wrapper = await mountPanel()
    const markBtn = buttonByText(wrapper, '标记结算')
    expect(markBtn.attributes('disabled')).toBeUndefined() // billDate > settledThrough（空）可标

    await markBtn.trigger('click')
    await flushPromises()
    // 确认文案带着供应商与未结金额
    expect(mocks.confirm).toHaveBeenCalledTimes(1)
    expect(String(mocks.confirm.mock.calls[0][0])).toContain('supp1')
    expect(String(mocks.confirm.mock.calls[0][0])).toContain('2026-12-08')
    // 落锚参数：本行供应商 + 本行日期
    expect(mocks.markSettled).toHaveBeenCalledWith(1, '2026-12-08')
    expect(mocks.message).toHaveBeenCalledTimes(1)
    // 成功后刷新清单（getList，不清筛选）
    expect(mocks.listSettlements).toHaveBeenCalledTimes(2)
  })

  it('「标记结算」确认被拒绝：不落锚、不刷新', async() => {
    mocks.confirm.mockRejectedValue(new Error('cancel'))
    const wrapper = await mountPanel()
    await buttonByText(wrapper, '标记结算').trigger('click')
    await flushPromises()
    expect(mocks.markSettled).not.toHaveBeenCalled()
    expect(mocks.listSettlements).toHaveBeenCalledTimes(1)
  })

  it('行日期已 ≤ 锚点（已结清）：「标记结算」禁用', async() => {
    mocks.listSettlements.mockResolvedValue(pageOf([
      bill({ settledThrough: '2026-12-08' }) // 行日期 == 锚点：已结清
    ], 1))
    const wrapper = await mountPanel()
    expect(buttonByText(wrapper, '标记结算').attributes('disabled')).toBeDefined()
  })

  it('portal 模式：锚点行显示「上次结算」（到哪天 / 结了多少 / 谁标的）', async() => {
    mocks.listPortalSettlements.mockResolvedValue(pageOf(
      [bill({ username: '', nickName: '', settledThrough: '2026-12-07', sinceSettleAmount: 2.8, sinceSettleUsage: 3.5 })],
      1,
      { settledThrough: '2026-12-07', settledUsage: 1, settledAmount: 0.5, markedAt: 1765300000, markedByName: 'admin' }
    ))
    const wrapper = await mountPanel(true)
    expect(wrapper.text()).toContain('上次结算')
    expect(wrapper.text()).toContain('2026-12-07')
    expect(wrapper.text()).toContain('admin')
    // 后台面的动作不出现（工作台只读）
    expect(wrapper.findAll('button').find(b => b.text().includes('标记结算'))).toBeUndefined()
  })

  it('行上「明细」：拉该账单的逐模型明细；同账单再看走缓存', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '明细').trigger('click')
    await flushPromises()
    expect(mocks.listSettlementItems).toHaveBeenCalledWith(11)
    expect(wrapper.text()).toContain('gpt-4o')

    // 关掉再开同一张：命中缓存，不重复请求
    await buttonByText(wrapper, '明细').trigger('click')
    await flushPromises()
    expect(mocks.listSettlementItems).toHaveBeenCalledTimes(1)
  })

  it('空清单：空态文案说话（每天自动出账）', async() => {
    mocks.listSettlements.mockResolvedValue(pageOf([], 0))
    const wrapper = await mountPanel()
    expect(wrapper.text()).toContain('还没有账单')
  })

  it('portal 模式：走工作台端点、无供应商关键字与供应商列、空态换门户口径', async() => {
    mocks.listPortalSettlements.mockResolvedValue(pageOf([bill({ username: '', nickName: '' })]))
    const wrapper = await mountPanel(true)

    expect(mocks.listPortalSettlements).toHaveBeenCalledWith({
      start: undefined, end: undefined, pageIndex: 1, pageSize: 10
    })
    // 后台面的供应商关键字筛选不出现（工作台只有自己的账单，无从收窄）
    expect(wrapper.text()).not.toContain('用户名 / 昵称模糊匹配')
    expect(mocks.listSettlements).not.toHaveBeenCalled()

    // 行上「明细」走工作台明细端点
    await buttonByText(wrapper, '明细').trigger('click')
    await flushPromises()
    expect(mocks.listPortalSettlementItems).toHaveBeenCalledWith(11)
    expect(mocks.listSettlementItems).not.toHaveBeenCalled()
  })

  it('portal 模式空清单：门户口径的空态文案', async() => {
    mocks.listPortalSettlements.mockResolvedValue(pageOf([], 0))
    const wrapper = await mountPanel(true)
    expect(wrapper.text()).toContain('你在筛选范围内还没有账单')
  })
})
