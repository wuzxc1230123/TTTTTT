import { describe, it, expect, vi, beforeAll } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { i18n } from '@/lang'
import SupplierSettleDialog from '@/components/nasub/SupplierSettleDialog.vue'
import type { SettleBillsResp, SupplierView } from '@/api/nasub'
import { deferred } from '../support/async'

/**
 * 「登记结账」弹窗自己的账单表与两步之间的衔接（从供应商管理页拆出；两步
 * 登记的主流程见 views/nasub-users-settle.spec）。锁取页这一件事对「先后」的
 * 态度：连续改筛选会有几次拉页同时在途，迟到的旧响应不能盖掉新的，失败的
 * 拉页不能把上一筛选的行留在表里——勾选是按看得见的行做的，表与筛选条对
 * 不上就会结错账单。每次拉页的响应由测试逐个放行。
 */

const mocks = vi.hoisted(() => ({
  listSettleItems: vi.fn(),
  listChannelGroups: vi.fn(async() => ({ code: 200, data: [] })),
  recordSettlement: vi.fn(async() => ({ code: 200, data: null }))
}))

vi.mock('@/api/nasub', () => mocks)

// 只把 ElMessage 换成桩；其余 element-plus 原样
vi.mock('element-plus', async importOriginal => ({
  ...(await importOriginal<typeof import('element-plus')>()),
  ElMessage: { error: vi.fn(), success: vi.fn(), warning: vi.fn() }
}))

const t = (key: string, named?: Record<string, unknown>) =>
  (named ? i18n.global.t(key, named) : i18n.global.t(key))

const supplier: SupplierView = {
  userId: 7, username: 'sup_a', nickName: '供应商A', status: '2', createBy: 0,
  level: 1, madeAt: 1700000000, channels: 2, usedUsd: 1.75
}

beforeAll(() => {
  // jsdom 没有 ResizeObserver（el-dialog / el-table 挂载要用）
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

/** 一页未结算账单的接口响应（{ code, data } 信封），只有一条，批次标识是 `label`。 */
function pageOf(label: string): { code: number; data: SettleBillsResp } {
  return {
    code: 200,
    data: {
      count: 1, pageIndex: 1, pageSize: 10, faceTotal: 0.3, payableTotal: 0.15,
      bills: [{
        billId: 11, billDate: '2026-12-04', supplyId: 17, label, type: 1,
        groupId: 3, group: '大厂A', faceUsd: 0.3, rate: 0.5, payableUsd: 0.15
      }]
    }
  }
}

type Page = ReturnType<typeof pageOf>

/** 挂载即打开：每一次拉页都停在测试手里，按放行顺序落地。 */
function mountOpen() {
  const pending: ReturnType<typeof deferred<Page>>[] = []
  mocks.listSettleItems.mockReset()
  mocks.listSettleItems.mockImplementation(() => {
    const d = deferred<Page>()
    pending.push(d)
    return d.promise
  })
  const wrapper = mount(SupplierSettleDialog, {
    props: { visible: true, supplier },
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        SettleBillChannelsDialog: true,
        Pagination: true,
        // 真 el-select 在 jsdom 里递归更新到爆栈（见 TemplatesPanel.spec 同款替身）
        'el-select': { props: ['modelValue', 'placeholder', 'clearable', 'filterable'], template: '<div class="select-stub" />' },
        'el-option': { props: ['label', 'value'], template: '<div class="option-stub">{{ label }}</div>' },
        'el-date-picker': true
      }
    }
  })
  return { wrapper, pending }
}

type Open = ReturnType<typeof mountOpen>

/** 挂完 / 动作做完之后的落定：弹窗内容在挂载后的下一拍才渲染，表格出行
 *  还要再等一拍。 */
const settle = async() => {
  await flushPromises()
  await flushPromises()
}

/** 表里的行文案（一行一条账单，含批次标识）。 */
const rowsText = ({ wrapper }: Open) => wrapper.findAll('.el-table__row').map(r => r.text())

/** 改批次标识筛选：setValue 本身就依次发 input 与 change（change 即回第一页
 *  重查；再补一次 change 会变成两次拉页）。 */
const typeLabel = ({ wrapper }: Open, text: string) =>
  wrapper.find('.filter-name input').setValue(text)

const findBtn = ({ wrapper }: Open, text: string) =>
  wrapper.findAll('button').find(b => b.text().includes(text))!

/** 第二步的备注框（只有结算确认里有 textarea）。 */
const noteBox = ({ wrapper }: Open) =>
  (wrapper.find('.el-dialog textarea').element as HTMLTextAreaElement).value

describe('SupplierSettleDialog 账单表取页', () => {
  it('打开按该供应商拉第一页，响应到了才出行', async() => {
    const open = mountOpen()
    await settle()
    expect(mocks.listSettleItems).toHaveBeenCalledTimes(1)
    expect(mocks.listSettleItems).toHaveBeenCalledWith(7, {
      label: undefined, type: undefined, group_id: undefined, pageIndex: 1, pageSize: 10
    })
    // 在途：弹窗已开、表已渲染，但还没有行
    expect(open.wrapper.find('.el-table').exists()).toBe(true)
    expect(rowsText(open)).toEqual([])

    open.pending[0].resolve(pageOf('first'))
    await settle()
    expect(rowsText(open)).toHaveLength(1)
    expect(rowsText(open)[0]).toContain('first')
  })

  it('迟到的旧响应不落地：后发出、先回到的那一页才是表里的', async() => {
    const open = mountOpen()
    await settle()
    open.pending[0].resolve(pageOf('first'))
    await settle()

    await typeLabel(open, 'older')
    await typeLabel(open, 'newer')
    await settle()
    // 三次拉页：首屏 + 两次筛选；后两次同时在途
    expect(open.pending).toHaveLength(3)
    expect(mocks.listSettleItems).toHaveBeenLastCalledWith(7, expect.objectContaining({ label: 'newer' }))

    // 新的那次先回
    open.pending[2].resolve(pageOf('newer'))
    await settle()
    expect(rowsText(open)[0]).toContain('newer')

    // 旧的那次这才到：丢弃，表还是新的那一页
    open.pending[1].resolve(pageOf('older'))
    await settle()
    expect(rowsText(open)).toHaveLength(1)
    expect(rowsText(open)[0]).toContain('newer')
    expect(rowsText(open)[0]).not.toContain('older')
  })

  it('拉页失败清空表，而不是留着上一筛选的行', async() => {
    const open = mountOpen()
    await settle()
    open.pending[0].resolve(pageOf('first'))
    await settle()
    expect(rowsText(open)).toHaveLength(1)

    await typeLabel(open, 'gone')
    await settle()
    open.pending[1].reject(new Error('network'))
    // 失败不向外抛（抛出去就是一条没人接的拒绝，测试运行会因此判败）；
    // 表清空，合计行跟着回到 0
    await settle()
    expect(rowsText(open)).toEqual([])
    expect(open.wrapper.text()).toContain(t('nasub.users.checkedOf', { checked: 0, total: 0 }))
  })

  it('备注只在一轮登记内保留：返回改勾选再进来还在，关掉重开从零开始', async() => {
    const open = mountOpen()
    await settle()
    open.pending[0].resolve(pageOf('first'))
    await settle()
    const bills = pageOf('first').data.bills
    // 勾选一条账单（账单表发出 selection-change，与点选勾选框同一条路径）
    const check = async() => {
      open.wrapper.findComponent({ name: 'ElTable' }).vm.$emit('selection-change', bills)
      await settle()
    }
    await check()

    await findBtn(open, t('nasub.users.settleSelected')).trigger('click')
    await settle()
    await open.wrapper.find('.el-dialog textarea').setValue('第一批')

    // 返回第一步再进来：同一轮，备注还在
    await findBtn(open, t('common.dialogBack')).trigger('click')
    await settle()
    await findBtn(open, t('nasub.users.settleSelected')).trigger('click')
    await settle()
    expect(noteBox(open)).toBe('第一批')

    // 关掉第一步重开：新一轮，第二步重挂，备注清空
    await findBtn(open, t('common.dialogBack')).trigger('click')
    await settle()
    await open.wrapper.setProps({ visible: false })
    await settle()
    await open.wrapper.setProps({ visible: true })
    await settle()
    // 重开时第二步是关着的：要重新勾选才能进
    expect(findBtn(open, t('nasub.users.settleSelected')).attributes('disabled')).toBeDefined()
    await check()
    await findBtn(open, t('nasub.users.settleSelected')).trigger('click')
    await settle()
    expect(noteBox(open)).toBe('')
  })
})
