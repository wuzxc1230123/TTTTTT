import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import DiscountGroupPanel from '@/components/nasub/DiscountGroupPanel.vue'

/**
 * 折扣分组面板：守四条主线——首拉口径（状态过滤默认「启用」）、添加
 * （名字 + 备注性数值优先级/权重，空白修剪）、必填校验（空表单不发请求）、
 * 启停（失败回滚开关）；明细入口把当前行递给明细弹窗。
 */

const mocks = vi.hoisted(() => ({
  listDiscountGroups: vi.fn(),
  addDiscountGroup: vi.fn(),
  updateDiscountGroup: vi.fn(),
  setDiscountGroupStatus: vi.fn(),
  getDiscountGroupDetails: vi.fn(),
  saveDiscountGroupDetails: vi.fn(),
  listChannelTypes: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listDiscountGroups: mocks.listDiscountGroups,
  addDiscountGroup: mocks.addDiscountGroup,
  updateDiscountGroup: mocks.updateDiscountGroup,
  setDiscountGroupStatus: mocks.setDiscountGroupStatus,
  getDiscountGroupDetails: mocks.getDiscountGroupDetails,
  saveDiscountGroupDetails: mocks.saveDiscountGroupDetails,
  listChannelTypes: mocks.listChannelTypes
}))

const row = (over: Partial<{ id: number; name: string; enabled: boolean; priority: number; weight: number }> = {}) => ({
  id: 1, name: '低价组', enabled: true, priority: 0, weight: 0, updatedAt: 1765300000, updatedName: '张三', ...over
})

const pageOf = (rows: unknown[], count = rows.length) => ({ code: 200, data: { list: rows, count }})

async function mountPanel() {
  const wrapper = mount(DiscountGroupPanel, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        // el-select 在 jsdom 下递归自更新（布局观察循环），状态过滤又不
        // 在本 spec 的射程内，stub 掉换稳定挂载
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

const dialogInput = (wrapper: ReturnType<typeof mount>, index: number) =>
  wrapper.findAll('.el-dialog .el-input__inner')[index]

// el-input-number 的可输入框（优先级 / 权重，排在名字输入框之后）
const dialogNumberInput = (wrapper: ReturnType<typeof mount>, index: number) =>
  wrapper.findAll('.el-dialog .el-input-number .el-input__inner')[index]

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
  mocks.listDiscountGroups.mockResolvedValue(pageOf([row(), row({ id: 2, name: '停用组', enabled: false })], 12))
  mocks.addDiscountGroup.mockResolvedValue({ code: 200, data: row() })
  mocks.updateDiscountGroup.mockResolvedValue({ code: 200, data: null })
  mocks.setDiscountGroupStatus.mockResolvedValue({ code: 200, data: null })
  mocks.getDiscountGroupDetails.mockResolvedValue({ code: 200, data: { id: 1, name: '低价组', enabled: true, items: [] }})
  mocks.saveDiscountGroupDetails.mockResolvedValue({ code: 200, data: null })
  mocks.listChannelTypes.mockResolvedValue({ code: 200, data: [] })
})

describe('DiscountGroupPanel', () => {
  it('首拉带默认口径：状态过滤 enabled（进页面先看在用的分组）', async() => {
    await mountPanel()
    expect(mocks.listDiscountGroups).toHaveBeenCalledWith({
      name: undefined, status: 'enabled', pageIndex: 1, pageSize: 10
    })
  })

  it('添加分组：收名字与备注性数值（空白修剪，数值缺省 0），成功提示并刷清单', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '添加分组').trigger('click')
    await dialogInput(wrapper, 0).setValue('  华东组  ')
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()

    expect(mocks.addDiscountGroup).toHaveBeenCalledWith({ name: '华东组', priority: 0, weight: 0 })
    expect(document.querySelector('.el-message')?.textContent).toContain('已保存')
    // 保存成功后清单重拉一次
    expect(mocks.listDiscountGroups).toHaveBeenCalledTimes(2)
  })

  it('添加必填校验：空表单不发请求', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '添加分组').trigger('click')
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()

    expect(mocks.addDiscountGroup).not.toHaveBeenCalled()
  })

  it('编辑分组：名字与备注性数值回填，改动后同一端点收口', async() => {
    mocks.listDiscountGroups.mockResolvedValue(pageOf([row({ priority: 10, weight: 30 })], 1))
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '修改').trigger('click')
    expect((dialogInput(wrapper, 0).element as HTMLInputElement).value).toBe('低价组')
    expect((dialogNumberInput(wrapper, 0).element as HTMLInputElement).value).toBe('10')
    expect((dialogNumberInput(wrapper, 1).element as HTMLInputElement).value).toBe('30')
    await dialogInput(wrapper, 0).setValue('新名字')
    await dialogNumberInput(wrapper, 0).setValue('20')
    await dialogNumberInput(wrapper, 1).setValue('40')
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()

    expect(mocks.updateDiscountGroup).toHaveBeenCalledWith(1, { name: '新名字', priority: 20, weight: 40 })
  })

  it('行内停用：status 端点收 enabled=false；失败回滚开关', async() => {
    const wrapper = await mountPanel()

    // 第一行 enabled=true：点开关 → setDiscountGroupStatus(1, false)
    const switches = wrapper.findAll('.el-switch input')
    await switches[0].setValue(false)
    await flushPromises()
    expect(mocks.setDiscountGroupStatus).toHaveBeenCalledWith(1, false)

    // 失败路径：第二行（enabled=false）启用失败，开关回滚为 false
    mocks.setDiscountGroupStatus.mockRejectedValueOnce(new Error('group disabled elsewhere'))
    await switches[1].setValue(true)
    await flushPromises()
    expect(mocks.setDiscountGroupStatus).toHaveBeenCalledWith(2, true)
  })

  it('明细入口：把当前行递给明细弹窗（弹窗自己拉明细）', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '明细').trigger('click')
    await flushPromises()

    expect(mocks.getDiscountGroupDetails).toHaveBeenCalledWith(1)
    expect(wrapper.find('.details-table').exists()).toBe(true)
  })
})
