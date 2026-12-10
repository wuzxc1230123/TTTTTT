import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { h } from 'vue'
import type { ComponentOptions } from 'vue'
import ElementPlus from 'element-plus'
import KeysPortalPanel from '@/components/nasub/KeysPortalPanel.vue'

/**
 * 工作台「密钥管理」面板：守「进页面只走工作台自己的门」一条主线——分类
 * 筛选项取 /upload-options，管理面 /channel-types 一次都不许碰。那条路由
 * 挂着 SupplierGuard、工作台角色也没有它的策略行，供应商一进本页就被 403
 * 「对不起，您没有该接口访问权限」弹一脸；admin 豁免 Casbin，管理员复现
 * 不出来，而调用点又在 try/catch 里吞掉异常，谁都不点破就一路带到线上。
 */

const mocks = vi.hoisted(() => ({
  listChannelTypes: vi.fn(),
  listSupplyKeyOptions: vi.fn(),
  listSupplyKeys: vi.fn(),
  listPortalFamily: vi.fn(),
  listKeyChannels: vi.fn(),
  listKeyLogs: vi.fn(),
  setKeyStatus: vi.fn(),
  testKeyChannel: vi.fn()
}))

vi.mock('@/api/nasub', () => ({ ...mocks }))

const option = (value: string, name: string) => ({ value, name, typeCode: 1 })

const pageOf = (rows: unknown[], count = rows.length) => ({ code: 200, data: { list: rows, count }})

const row = (over: Partial<{ submitId: string; label: string; channelType: string }> = {}) => ({
  submitId: 's1', label: 'batch-one', channelType: 'openai', keyCount: 1, tasks: 1,
  pending: 0, created: 1, failed: 0, status: 1, keyIds: [11], createdAt: 1765300000,
  ...over
})

/** el-select 在 jsdom 下递归自更新（SubSupplierPortalPanel.spec 同款），换成
 * 原生 select：只渲染默认插槽、change 即 update:modelValue——筛选项填没填
 * 上、选了哪项都走真实 DOM，不依赖按类型找组件。两个桩写成普通对象而非
 * defineComponent()：一个文件一个组件是 lint 规则（useTreePicker.spec 同款）；
 * ComponentOptions 推不出 props 字段，setup 里自行收窄。 */
const selectStub: ComponentOptions = {
  props: { modelValue: { type: [String, Number], default: undefined }},
  emits: ['update:modelValue'],
  setup(props, { slots, emit }) {
    const model = () => (props as { modelValue?: string | number }).modelValue
    return () => h('select', {
      class: 'select-stub',
      value: model(),
      onChange: (e: Event) => emit('update:modelValue', (e.target as HTMLSelectElement).value)
    }, slots.default?.())
  }
}
const optionStub: ComponentOptions = {
  props: { label: { type: String, default: '' }, value: { type: [String, Number], default: undefined }},
  setup(props) {
    const p = props as { label?: string; value?: string | number }
    return () => h('option', { class: 'option-stub', value: p.value }, p.label)
  }
}

async function mountPanel(supplierId?: number) {
  const wrapper = mount(KeysPortalPanel, {
    props: { supplierId },
    global: {
      plugins: [ElementPlus],
      // 渠道明细弹窗不在本 spec 的射程内，它的 v-permisaction 给个空实现
      directives: { permisaction: {}},
      stubs: { teleport: true, 'el-select': selectStub, 'el-option': optionStub }
    }
  })
  await flushPromises()
  return wrapper
}

beforeAll(() => {
  // jsdom 没有 ResizeObserver（el-table 挂载时要观察容器）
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
  mocks.listSupplyKeyOptions.mockResolvedValue({ code: 200, data: [option('openai', 'OpenAI'), option('anthropic', 'Anthropic')] })
  mocks.listSupplyKeys.mockResolvedValue(pageOf([row()]))
  // 家族只有自己一人：提交人筛选项不出（面板按家族长度隐藏）
  mocks.listPortalFamily.mockResolvedValue({ code: 200, data: [{ userId: 7, username: 'oper7', level: 1 }] })
})

describe('KeysPortalPanel', () => {
  it('进页面只走工作台端点：分类筛选项取 /upload-options，管理面 /channel-types 一次都不调', async() => {
    const wrapper = await mountPanel()

    expect(mocks.listSupplyKeyOptions).toHaveBeenCalledTimes(1)
    expect(mocks.listChannelTypes).not.toHaveBeenCalled()

    // 筛选项就是上号选项（value 为目录标识、label 为显示名），原样成下拉
    // （限定在搜索面板里：分页器的「每页条数」也是 el-select，同被桩替换）
    const search = wrapper.find('form.pro-table__search')
    const options = search.findAll('option')
    expect(options.map(o => [o.element.value, o.text()])).toEqual([
      ['openai', 'OpenAI'],
      ['anthropic', 'Anthropic']
    ])

    // 其余首拉也都在工作台面
    expect(mocks.listSupplyKeys).toHaveBeenCalledTimes(1)
    expect(mocks.listPortalFamily).not.toHaveBeenCalled()
  })

  it('keeps the selected sub-supplier scope on search', async() => {
    const wrapper = await mountPanel(42)
    expect(mocks.listSupplyKeys.mock.calls[0][0].owner).toBe(42)
    expect(mocks.listPortalFamily).not.toHaveBeenCalled()
    const search = wrapper.find('form.pro-table__search')
    await search.find('input').setValue('needle')
    await search.trigger('submit')
    await flushPromises()
    expect(mocks.listSupplyKeys.mock.lastCall?.[0]).toMatchObject({ owner: 42, label: 'needle' })
  })

  it('searches supplier text and clears it on reset', async() => {
    const wrapper = await mountPanel()
    const search = wrapper.find('form.pro-table__search')
    await search.findAll('input')[1].setValue('child')
    await search.trigger('submit')
    await flushPromises()
    expect(mocks.listSupplyKeys.mock.lastCall?.[0]).toMatchObject({ supplier: 'child', owner: undefined })
    await search.findAll('button').find(b => b.text().includes('重置'))!.trigger('click')
    await flushPromises()
    expect(mocks.listSupplyKeys.mock.lastCall?.[0].supplier).toBeUndefined()
  })

  it('shows masked keys and models and updates status', async() => {
    mocks.listSupplyKeys.mockResolvedValue(pageOf([{ ...row(), ownerName: 'child', ownerIsSubSupplier: true, keysMasked: ['sk-a****1234'], pushModels: ['gpt-4o'], channelUsedUsd: 1.25 }]))
    mocks.setKeyStatus.mockResolvedValue({ data: { synced: true }})
    const wrapper = await mountPanel()
    expect(wrapper.text()).not.toContain('sk-a****1234')
    expect(wrapper.text()).toContain('gpt-4o')
    expect(wrapper.text()).toContain('子供应商')
    expect(wrapper.text()).toContain('1.25000')
    await wrapper.find('.el-switch').trigger('click')
    await flushPromises()
    expect(mocks.setKeyStatus).toHaveBeenCalledWith(11, false)
  })

  it('分类筛选：选中项的目录 value 作为 channelType 上送清单端点', async() => {
    const wrapper = await mountPanel()

    // 搜索面板里唯一的下拉是分类（家族一人时提交人筛选不出）
    const search = wrapper.find('form.pro-table__search')
    expect(search.findAll('select')).toHaveLength(1)
    await search.find('select').setValue('anthropic')

    await search.trigger('submit')
    await flushPromises()

    expect(mocks.listSupplyKeys).toHaveBeenLastCalledWith({
      label: undefined, channelType: 'anthropic', supplier: undefined, owner: undefined, pageIndex: 1, pageSize: 10
    })
  })
})
