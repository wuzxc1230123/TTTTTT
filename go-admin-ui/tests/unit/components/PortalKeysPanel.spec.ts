import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { h } from 'vue'
import type { ComponentOptions } from 'vue'
import ElementPlus from 'element-plus'
import PortalKeysPanel from '@/components/nasub/PortalKeysPanel.vue'

/**
 * 工作台「密钥管理」面板：家族视角的查看面——看自己及名下子供应商的
 * 提交（family=true 上送；供应商/标签是文本框（家族内模糊）、分类下拉的
 * 候选=全量目录、时间范围，状态筛选退场、行上开关仍在），操作列只有
 * 「测试连接」：不弹窗——start 发起后台直测，轮询到 done 弹成败通知，
 * 无渠道明细弹窗入口。守「进页面只走工作台自己的门」一条主线——分类筛
 * 选候选取 /channel-type-options（全量目录），管理面 /channel-types 与上
 * 号白名单 /upload-options 一次都不许碰。channel-types 那条路由挂着
 * SupplierGuard、工作台角色也没有它的策略行，供应商一进本页就被 403
 * 「对不起，您没有该接口访问权限」弹一脸；admin 豁免 Casbin，管理员复现
 * 不出来，而调用点又在 try/catch 里吞掉异常，谁都不点破就一路带到线上。
 */

const mocks = vi.hoisted(() => ({
  listChannelTypes: vi.fn(),
  listSupplyKeyOptions: vi.fn(),
  listChannelTypeCatalog: vi.fn(),
  listSupplyKeys: vi.fn(),
  listPortalFamily: vi.fn(),
  setKeyStatus: vi.fn(),
  startKeySubmitTest: vi.fn(),
  pollKeySubmitTest: vi.fn()
}))

vi.mock('@/api/nasub', () => ({ ...mocks }))

const catalogItem = (value: string, name: string, enabled = true) => ({
  id: value === 'openai' ? 1 : 2, value, name, sort: 1, enabled, typeCode: 1
})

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

async function mountPanel() {
  const wrapper = mount(PortalKeysPanel, {
    global: {
      plugins: [ElementPlus],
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
  // 全量目录：启用停用都出（筛的是历史提交，分类退场也要能筛）
  mocks.listChannelTypeCatalog.mockResolvedValue({ code: 200, data: [
    catalogItem('openai', 'OpenAI'), catalogItem('anthropic', 'Anthropic', false)
  ] })
  mocks.listPortalFamily.mockResolvedValue({ code: 200, data: [
    { userId: 2, username: 'gys', level: 1 },
    { userId: 5, username: 'zgys', level: 3 }
  ] })
  mocks.listSupplyKeys.mockResolvedValue(pageOf([row()]))
})

describe('PortalKeysPanel', () => {
  it('进页面只走工作台端点：分类候选取 /channel-type-options 全量目录，管理面 /channel-types 与上号白名单 /upload-options 一次都不调', async() => {
    const wrapper = await mountPanel()

    expect(mocks.listChannelTypeCatalog).toHaveBeenCalledTimes(1)
    expect(mocks.listChannelTypes).not.toHaveBeenCalled()
    expect(mocks.listSupplyKeyOptions).not.toHaveBeenCalled()

    // 分类下拉候选=目录两行（停用也在）；状态一枚三选项；供应商/标签是
    // 文本框，没有选项。限定在搜索面板里（分页器的「每页条数」也是
    // el-select，同被桩替换）
    const search = wrapper.find('form.pro-table__search')
    const options = search.findAll('option')
    expect(options.map(o => [o.element.value, o.text()])).toEqual([
      ['openai', 'OpenAI'],
      ['anthropic', 'Anthropic'],
      ['0', '全部'],
      ['1', '启用'],
      ['2', '停用']
    ])

    // 清单端点一拉：表格首拉（供应商/标签改文本框后不再拉家族提交去重标签）
    expect(mocks.listSupplyKeys).toHaveBeenCalledTimes(1)
  })

  it('家族合同：family=true + timeDesc，状态默认启用，时间窗缺省不送', async() => {
    await mountPanel()
    expect(mocks.listSupplyKeys.mock.calls[0][0]).toEqual({
      label: undefined, channelType: undefined, supplier: undefined, status: 1,
      start: undefined, end: undefined, family: true, ownerName: undefined,
      timeDesc: true, pageIndex: 1, pageSize: 10
    })
  })

  it('供应商/标签文本框：输入上送 ownerName/label（家族内模糊），清空按钮退场', async() => {
    const wrapper = await mountPanel()
    const search = wrapper.find('form.pro-table__search')

    // 搜索面板两枚文本框按占位符点名（时间范围选择器的输入也带
    // el-input__inner，不能按类名数）
    const supplierInput = search.find('input[placeholder="请输入供应商用户名"]')
    const labelInput = search.find('input[placeholder="标签模糊过滤"]')
    expect(supplierInput.exists()).toBe(true)
    expect(labelInput.exists()).toBe(true)
    await supplierInput.setValue('zgys')
    await labelInput.setValue('batch')

    await search.trigger('submit')
    await flushPromises()

    expect(mocks.listSupplyKeys).toHaveBeenLastCalledWith({
      label: 'batch', channelType: undefined, status: 1,
      start: undefined, end: undefined, family: true, ownerName: 'zgys',
      timeDesc: true, pageIndex: 1, pageSize: 10
    })
  })

  it('操作列：行内一枚「测试连接」，无渠道明细弹窗入口', async() => {
    const wrapper = await mountPanel()
    const search = wrapper.find('form.pro-table__search')
    // 两枚下拉：分类 + 状态
    expect(search.findAll('select')).toHaveLength(2)
    const rowButtons = wrapper.findAll('.el-table__row')[0].findAll('button')
    expect(rowButtons).toHaveLength(1)
    expect(rowButtons[0].text()).toContain('测试连接')
    expect(wrapper.text()).not.toContain('查看渠道')
  })

  it('测试连接：立即开窗——目标先亮「测试中」，轮询 done 落成功与耗时', async() => {
    let polls = 0
    mocks.startKeySubmitTest.mockResolvedValue({
      code: 200, data: { testId: 'portal-s1-1', submitId: 's1', target: '站点A（sk-a****1234）', done: false, ok: false, msg: '', seconds: 0 }
    })
    mocks.pollKeySubmitTest.mockImplementation(async() => {
      polls++
      if (polls >= 2) {
        return { code: 200, data: { testId: 'portal-s1-1', submitId: 's1', target: '站点A（sk-a****1234）', done: true, ok: true, msg: '测试通过', seconds: 1.2 }}
      }
      return { code: 200, data: { testId: 'portal-s1-1', submitId: 's1', target: '站点A（sk-a****1234）', done: false, ok: false, msg: '', seconds: 0 }}
    })
    const wrapper = await mountPanel()

    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    try {
      await wrapper.findAll('.el-table__row')[0].findAll('button')[0].trigger('click')
      await flushPromises()

      // start 直接发起并自动开窗：标题带标签、目标行先亮「测试中」骨架
      expect(mocks.startKeySubmitTest).toHaveBeenCalledWith('s1')
      const dlg = wrapper.find('.el-dialog')
      expect(dlg.exists()).toBe(true)
      expect(dlg.text()).toContain('测试连接 · batch-one')
      expect(dlg.text()).toContain('测试中')
      // 1s 一拍轮询：done 前保持骨架；done 后成败与理由落弹窗
      await vi.advanceTimersByTimeAsync(1000)
      await flushPromises()
      expect(polls).toBe(1)
      expect(wrapper.find('.el-dialog').text()).toContain('测试中')
      await vi.advanceTimersByTimeAsync(1000)
      await flushPromises()
      expect(polls).toBe(2)
      const done = wrapper.find('.el-dialog').text()
      expect(done).toContain('正常')
    } finally {
      vi.useRealTimers()
    }
  })

  it('测试连接失败：弹窗落失败态，站点理由随结果与摘要如实透出', async() => {
    mocks.startKeySubmitTest.mockResolvedValue({
      code: 200, data: { testId: 'portal-s1-1', submitId: 's1', target: '站点A', done: false, ok: false, msg: '', seconds: 0 }
    })
    mocks.pollKeySubmitTest.mockResolvedValue({
      code: 200, data: { testId: 'portal-s1-1', submitId: 's1', target: '站点A', done: true, ok: false, msg: '无可用渠道', seconds: 0.3 }
    })
    const wrapper = await mountPanel()

    document.body.innerHTML = ''
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    try {
      await wrapper.findAll('.el-table__row')[0].findAll('button')[0].trigger('click')
      await flushPromises()
      await vi.advanceTimersByTimeAsync(1000)
      await flushPromises()
      const dlg = wrapper.find('.el-dialog').text()
      expect(dlg).toContain('无可用渠道')
    } finally {
      vi.useRealTimers()
    }
  })

  it('没有已建成渠道：start 被拒（错误走拦截器口径），不开弹窗不轮询', async() => {
    mocks.startKeySubmitTest.mockRejectedValue(new Error('没有已建成的渠道，无法测试'))
    const wrapper = await mountPanel()

    await wrapper.findAll('.el-table__row')[0].findAll('button')[0].trigger('click')
    await flushPromises()

    expect(mocks.startKeySubmitTest).toHaveBeenCalledTimes(1)
    expect(mocks.pollKeySubmitTest).not.toHaveBeenCalled()
    expect(wrapper.find('.el-dialog').exists()).toBe(false)
  })

  it('shows masked keys and models and updates status', async() => {
    mocks.listSupplyKeys.mockResolvedValue(pageOf([{ ...row(), keysMasked: ['sk-a****1234'], pushModels: ['gpt-4o'], channelUsedUsd: 1.25 }]))
    mocks.setKeyStatus.mockResolvedValue({ data: { synced: true }})
    const wrapper = await mountPanel()
    expect(wrapper.text()).not.toContain('sk-a****1234')
    expect(wrapper.text()).toContain('gpt-4o')
    expect(wrapper.text()).toContain('1.25000')
    await wrapper.find('.el-switch').trigger('click')
    await flushPromises()
    expect(mocks.setKeyStatus).toHaveBeenCalledWith(11, false)
  })

  it('分类筛选：选中项的目录 value 作为 channelType 上送清单端点', async() => {
    const wrapper = await mountPanel()

    // 搜索面板两枚下拉：分类在前（[0]），状态在后
    const search = wrapper.find('form.pro-table__search')
    expect(search.findAll('select')).toHaveLength(2)
    await search.findAll('select')[0].setValue('anthropic')

    await search.trigger('submit')
    await flushPromises()

    expect(mocks.listSupplyKeys).toHaveBeenLastCalledWith({
      label: undefined, channelType: 'anthropic', supplier: undefined, status: 1,
      start: undefined, end: undefined, family: true, ownerName: undefined,
      timeDesc: true, pageIndex: 1, pageSize: 10
    })
  })
})
