import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { nextTick } from 'vue'
import ElementPlus, { ElMessage } from 'element-plus'
import { i18n } from '@/lang'
import Users from '@/views/nasub/users/index.vue'

/**
 * 供应商管理页的「登记结账」：弹窗列的是该供应商家族未结算的批次账单
 * （上传批次 × 账单日），筛选走批次标识 / 渠道分类 / 渠道分组；勾选后登记
 * 结账只提交账单 id 与金额——消耗和面额由服务端从账单冻结值算出，前端不再
 * 传。ProTable 用行为替身（actions 槽给定一行供应商），两个子弹窗打桩。
 */

const t = (key: string, named?: Record<string, unknown>) =>
  (named ? i18n.global.t(key, named) : i18n.global.t(key))

type SettlePayload = Record<string, unknown>

const mocks = vi.hoisted(() => ({
  listSuppliers: vi.fn(),
  createSupplier: vi.fn(),
  updateSupplier: vi.fn(),
  recordSettlement: vi.fn<(id: number, data: SettlePayload) => Promise<unknown>>(
    async() => ({ code: 200, data: null })),
  listSettlements: vi.fn(),
  listSettleItems: vi.fn(),
  listSettleBillChannels: vi.fn(async() => ({ code: 200, data: [] })),
  listChannelGroups: vi.fn()
}))

vi.mock('@/api/nasub', () => mocks)

vi.mock('element-plus', async importOriginal => ({
  ...(await importOriginal<typeof import('element-plus')>()),
  ElMessage: { error: vi.fn(), success: vi.fn(), warning: vi.fn() }
}))

const supplier = {
  userId: 7, username: 'sup_a', nickName: '供应商A', status: '2', createBy: 0,
  level: 1, madeAt: 1700000000, channels: 2
}

const bill = {
  billId: 11, billDate: '2026-12-04', supplyId: 17, label: '客户A', type: 1,
  groupId: 3, group: '大厂A', channelCount: 3, faceUsd: 0.3, rate: 0.5, payableUsd: 0.15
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

function mountPage() {
  return mount(Users, {
    global: {
      plugins: [ElementPlus],
      directives: { permisaction: {}},
      stubs: {
        teleport: true,
        // 只渲染 search / toolbar / actions 三个槽；actions 槽给定一行供应商
        ProTable: {
          props: ['table'],
          computed: { row: () => supplier },
          template: '<div class="protable-stub"><slot name="search" /><slot name="toolbar" /><slot name="actions" :row="row" /></div>'
        },
        SupplierSuppliesDialog: true,
        SettlementDetailDialog: true,
        SettleBillChannelsDialog: true,
        Pagination: true,
        // 真 el-select 在 jsdom 里递归更新到爆栈（见 TemplatesPanel.spec 同款替身）
        'el-select': { props: ['modelValue', 'placeholder', 'clearable', 'filterable'], template: '<div class="select-stub" />' },
        'el-option': { props: ['label', 'value'], template: '<div class="option-stub">{{ label }}</div>' },
        'el-date-picker': true
      }
    }
  })
}

const findBtn = (wrapper: ReturnType<typeof mountPage>, text: string) =>
  wrapper.findAll('button').find(b => b.text().includes(text))

/** 点「登记结账」打开第一步弹窗，回它的根节点。 */
async function openSettle(wrapper: ReturnType<typeof mountPage>) {
  await findBtn(wrapper, t('nasub.users.settle'))!.trigger('click')
  await flushPromises()
  return wrapper.find('.el-dialog')
}

/** 挂载并等首屏请求落地。 */
async function mountReady() {
  const wrapper = mountPage()
  await flushPromises()
  return wrapper
}

describe('供应商管理 · 登记结账（批次账单口径）', () => {
  beforeEach(() => {
    mocks.listSuppliers.mockReset().mockResolvedValue({ code: 200, data: { list: [supplier], count: 1 }})
    mocks.listSettleItems.mockReset().mockResolvedValue({
      code: 200, data: { count: 1, pageIndex: 1, pageSize: 10, faceTotal: 0.3, payableTotal: 0.15, bills: [bill] }
    })
    mocks.listChannelGroups.mockReset().mockResolvedValue({
      code: 200,
      data: [{ id: 3, name: '大厂A', channelType: 1, settleRate: 0.5, models: 'gpt-4o', enabled: true }]
    })
    mocks.recordSettlement.mockClear()
    vi.mocked(ElMessage.success).mockClear()
  })

  it('打开即按批次账单拉未结算清单，筛选参数用后端 form 标签', async() => {
    const wrapper = await mountReady()

    const dlg = await openSettle(wrapper)
    expect(mocks.listChannelGroups).toHaveBeenCalled()
    expect(mocks.listSettleItems).toHaveBeenCalledWith(7, {
      label: undefined, type: undefined, group_id: undefined, pageIndex: 1, pageSize: 10
    })
    const text = dlg.text()
    // 一行是一个上传批次：标识带 #批次 id、渠道分类按目录显示名字、分组与渠道数
    expect(text).toContain(t('nasub.users.checkedOf', { checked: 0, total: 1 }))
    expect(text).toContain('客户A')
    expect(text).toContain('#17')
    expect(text).toContain('OpenAI')
    expect(text).toContain('大厂A')
    expect(text).toContain('2026-12-04')
    expect(text).toContain('0.30000')
    expect(text).toContain('0.15000')
  })

  it('按批次标识筛选：回第一页重查，参数名是 label', async() => {
    const wrapper = await mountReady()
    await openSettle(wrapper)
    mocks.listSettleItems.mockClear()

    const input = wrapper.find('.filter-name input')
    await input.setValue('客户')
    await input.trigger('change')
    await flushPromises()

    expect(mocks.listSettleItems).toHaveBeenCalledWith(7, {
      label: '客户', type: undefined, group_id: undefined, pageIndex: 1, pageSize: 10
    })
  })

  it('勾选账单后登记结账：只提交账单 id 与金额，不传消耗/面额', async() => {
    const wrapper = await mountReady()
    await openSettle(wrapper)
    // 没勾选时「结算所选」不可点
    const settleBtn = findBtn(wrapper, t('nasub.users.settleSelected'))!
    expect(settleBtn.attributes('disabled')).toBeDefined()

    // 勾选一条账单：账单表发出 selection-change（与点选勾选框同一条路径）
    const table = wrapper.findComponent({ name: 'ElTable' })
    expect(table.props('rowKey')).toBe('billId')
    table.vm.$emit('selection-change', [bill])
    await nextTick()
    await flushPromises()

    await findBtn(wrapper, t('nasub.users.settleSelected'))!.trigger('click')
    await flushPromises()
    // 确认页：账单数、勾选的面额与应付合计
    const dialogs = wrapper.findAll('.el-dialog')
    const confirm = dialogs[dialogs.length - 1].text()
    expect(confirm).toContain(t('nasub.users.settleBills'))

    vi.mocked(ElMessage.success).mockClear()
    await findBtn(wrapper, t('common.dialogConfirm'))!.trigger('click')
    await flushPromises()

    expect(mocks.recordSettlement).toHaveBeenCalledTimes(1)
    const [id, payload] = mocks.recordSettlement.mock.calls[0]
    expect(id).toBe(7)
    expect(payload).toMatchObject({ billIds: [11], exchangeRate: 6.7, note: '' })
    // 应付 0.15 ÷ 汇率 6.7，两位小数
    expect(payload.amountUsd).toBe(Number((0.15 / 6.7).toFixed(2)))
    expect(payload).not.toHaveProperty('usedUsd')
    expect(payload).not.toHaveProperty('settleUsd')
    expect(ElMessage.success).toHaveBeenCalled()
  })
})
