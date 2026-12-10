import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import SupplierPanel from '@/components/nasub/SupplierPanel.vue'

/**
 * 供应商面板：守六条主线——首拉口径（状态默认「启用」）、折扣分组选项
 * 随弹窗现拉、创建上送口径（trim + 无角色位 + 分组必选，未选组提交被
 * 校验拦下）、编辑上送口径（昵称 + 密码留空不改 + 分组预填可换）、行上
 * 「结算」弹窗打开即拉该供应商的账单、启停即时保存与失败回滚。
 * el-select 在 jsdom 下 stub，选组动作经 expose 的表单模型直设（与
 * DiscountGroupDetailDialog 暴露 rows 同一口径）。
 */

const mocks = vi.hoisted(() => ({
  listSuppliers: vi.fn(),
  addSupplier: vi.fn(),
  updateSupplier: vi.fn(),
  setSupplierStatus: vi.fn(),
  listDiscountGroups: vi.fn(),
  listSupplierSettlements: vi.fn(),
  listSettlements: vi.fn(),
  listSettlementItems: vi.fn(),
  listPortalSettlementItems: vi.fn(),
  listBillUsages: vi.fn(),
  createSettlement: vi.fn(),
  getSettlementOrder: vi.fn(),
  updateSettlementOrder: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listSuppliers: mocks.listSuppliers,
  addSupplier: mocks.addSupplier,
  updateSupplier: mocks.updateSupplier,
  setSupplierStatus: mocks.setSupplierStatus,
  listDiscountGroups: mocks.listDiscountGroups,
  listSupplierSettlements: mocks.listSupplierSettlements,
  listSettlements: mocks.listSettlements,
  listSettlementItems: mocks.listSettlementItems,
  listPortalSettlementItems: mocks.listPortalSettlementItems,
  listBillUsages: mocks.listBillUsages,
  createSettlement: mocks.createSettlement,
  getSettlementOrder: mocks.getSettlementOrder,
  updateSettlementOrder: mocks.updateSettlementOrder
}))

const row = (over: Partial<{
  id: number; username: string; nickName: string; discountGroupId: number; discountGroupName: string; enabled: boolean
}> = {}) => ({
  id: 1, username: 'supp1', nickName: '供一号', roleId: 3, roleName: '供应商',
  discountGroupId: 1, discountGroupName: '默认组', enabled: true, createdAt: 1765300000, ...over
})

const group = (over: Partial<{ id: number; name: string; enabled: boolean }> = {}) => ({
  id: 1, name: '默认组', enabled: true, updatedAt: 1765300000, updatedName: 'admin', ...over
})

/** count 可以超过 list 长度：让分页器相信还有下一页（翻页用例需要）。 */
const pageOf = (rows: unknown[], count = rows.length) => ({ code: 200, data: { list: rows, count }})

async function mountPanel() {
  const wrapper = mount(SupplierPanel, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        // el-select 在 jsdom 下递归自更新（布局观察循环），状态过滤与分组
        // 下拉都 stub 掉换稳定挂载；选组经 expose 的表单模型直设
        'el-select': true,
        'el-option': true
      }
    }
  })
  await flushPromises()
  return wrapper
}

const exposedForm = (wrapper: ReturnType<typeof mount>) =>
  (wrapper.vm as unknown as { form: { visible: boolean; discountGroupId?: number }}).form

const buttonByText = (wrapper: ReturnType<typeof mount>, text: string) =>
  wrapper.findAll('button').find(b => b.text().includes(text))!

const dialogInput = (wrapper: ReturnType<typeof mount>, index: number) =>
  wrapper.findAll('.el-dialog .el-input__inner')[index]

const overlayHidden = (wrapper: ReturnType<typeof mount>) =>
  (wrapper.find('.el-overlay').element as HTMLElement).style.display === 'none'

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
  // 上一条用例的 ElMessage 还挂在 body 上（3 秒后才关），先清掉再挂载
  document.body.innerHTML = ''
  mocks.listSuppliers.mockResolvedValue(pageOf([row(), row({ id: 2, username: 'supp2', enabled: false })], 25))
  mocks.addSupplier.mockResolvedValue({ code: 200, data: row() })
  mocks.updateSupplier.mockResolvedValue({ code: 200, data: row() })
  mocks.setSupplierStatus.mockResolvedValue({ code: 200, data: null })
  mocks.listDiscountGroups.mockResolvedValue(pageOf([group(), group({ id: 2, name: '停用组', enabled: false })]))
  mocks.listSupplierSettlements.mockResolvedValue({ code: 200, data: {
    list: [{ id: 11, supplierUserId: 1, username: '', nickName: '', billDate: '2026-12-08',
      usageUsd: 3.5, amountUsd: 2.8, updatedAt: 1765300000,
      settled: false, settlementId: 0, settlementAmount: 0, exchangeRate: 0, remark: '', settledAt: 0 }],
    count: 1, usageTotal: 3.5, amountTotal: 2.8, lastOrder: null
  }})
  mocks.listSettlementItems.mockResolvedValue({ code: 200, data: [] })
})

describe('SupplierPanel', () => {
  it('首拉带默认口径：状态过滤 2（启用）；表单里没有角色位，只有分组下拉', async() => {
    const wrapper = await mountPanel()
    expect(mocks.listSuppliers).toHaveBeenCalledWith({
      keyword: undefined, status: '2', pageIndex: 1, pageSize: 10
    })
    // 角色固定服务端口径；弹窗里唯一的下拉是折扣分组（进弹窗才存在；
    // el-select 被 stub，stub 元素带 -stub 后缀标签，按标签名找）
    await buttonByText(wrapper, '添加供应商').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('.el-dialog el-select-stub')).toHaveLength(1)
    // 分组选项随弹窗打开现拉全量（停用组也在列，交给下拉置灰）
    expect(mocks.listDiscountGroups).toHaveBeenCalledWith({ pageIndex: 1, pageSize: 200 })
  })

  it('创建：未选分组提交被校验拦下不请求；选定后上送 trim + 无角色位', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '添加供应商').trigger('click')
    await flushPromises()
    await dialogInput(wrapper, 0).setValue(' supp2 ')
    await dialogInput(wrapper, 1).setValue('二号')
    await dialogInput(wrapper, 2).setValue('pass1234')
    // 分组留空：必选校验拦截，不发请求
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()
    expect(mocks.addSupplier).not.toHaveBeenCalled()

    // el-select 被 stub，经 expose 的表单模型直选组
    exposedForm(wrapper).discountGroupId = 1
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()

    expect(mocks.addSupplier).toHaveBeenCalledWith({
      username: 'supp2', nickName: '二号', password: 'pass1234', discountGroupId: 1
    })
    expect(mocks.addSupplier.mock.calls[0][0]).not.toHaveProperty('roleId')
    // 关窗并刷新清单。jsdom 不跑关窗动画，遮罩的 v-show display 即关窗标志
    expect(overlayHidden(wrapper)).toBe(true)
    expect(mocks.listSuppliers).toHaveBeenCalledTimes(2)
  })

  it('编辑：行内按钮回填弹窗（用户名不可改），昵称与分组上送 update，密码留空不改', async() => {
    const wrapper = await mountPanel()

    // 操作列按钮走 common.edit（「修改」）
    await buttonByText(wrapper, '修改').trigger('click')
    await flushPromises()
    const username = dialogInput(wrapper, 0)
    expect((username.element as HTMLInputElement).value).toBe('supp1')
    expect((username.element as HTMLInputElement).disabled).toBe(true)
    expect((dialogInput(wrapper, 1).element as HTMLInputElement).value).toBe('供一号')
    // 分组预填档案上的绑定
    expect(exposedForm(wrapper).discountGroupId).toBe(1)

    // 密码留空 = 不修改：上送里 password 是 undefined，分组绑定照带上送
    await dialogInput(wrapper, 1).setValue('二号改')
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()

    expect(mocks.updateSupplier).toHaveBeenCalledWith(1, {
      nickName: '二号改', password: undefined, discountGroupId: 1
    })
    expect(overlayHidden(wrapper)).toBe(true)
    expect(mocks.listSuppliers).toHaveBeenCalledTimes(2)
  })

  it('行上「结算」：打开该供应商的账单弹窗并携带日期过滤口径拉取', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '结算').trigger('click')
    await flushPromises()
    expect(mocks.listSupplierSettlements).toHaveBeenCalledWith(1, {
      start: undefined, end: undefined, settled: false, pageIndex: 1, pageSize: 10
    })
    // 账单行渲染到位（账单日列出了 2026-12-08）
    expect(wrapper.text()).toContain('2026-12-08')
  })

  it('行上「结算记录」：独立弹窗按家族口径拉该供应商的账单（状态不筛 = 全部）', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '结算记录').trigger('click')
    await flushPromises()
    expect(mocks.listSupplierSettlements).toHaveBeenCalledWith(1, {
      start: undefined, end: undefined, settled: undefined, pageIndex: 1, pageSize: 10
    })
    expect(wrapper.text()).toContain('结算记录 · supp1')
  })

  it('启停即时保存；失败回滚开关', async() => {
    const wrapper = await mountPanel()

    // 第一行 enabled=true：关闭 → setSupplierStatus(1, false)
    const switches = wrapper.findAll('.el-table .el-switch input')
    await switches[0].setValue(false)
    await flushPromises()
    expect(mocks.setSupplierStatus).toHaveBeenCalledWith(1, false)

    // 失败路径：第二行（enabled=false）启用失败，开关回滚为 false
    mocks.setSupplierStatus.mockRejectedValueOnce(new Error('denied'))
    await switches[1].setValue(true)
    await flushPromises()
    expect(mocks.setSupplierStatus).toHaveBeenCalledWith(2, true)
    const roots = wrapper.findAll('.el-table .el-switch')
    expect(roots[1].classes()).not.toContain('is-checked')
  })
})
