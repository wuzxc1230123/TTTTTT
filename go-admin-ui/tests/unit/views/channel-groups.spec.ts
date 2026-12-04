import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import ChannelGroups from '@/views/nasub/channel-groups/index.vue'

/**
 * 渠道分组页的关键交互回归：新建弹窗打开（用户报过「点击没反应」）、
 * 类型随左侧选中自动带入（弹窗内不再手选）、选中类型已入组时新建禁用。
 * ProTable 用行为替身——只渲染 search/toolbar 两个具名插槽（default 插槽
 * 是 el-table-column，离开真 el-table 会在 setup 里炸）。
 */

const mocks = vi.hoisted(() => ({
  listChannelGroups: vi.fn(),
  listTypeModels: vi.fn(async() => ({ code: 200, data: [] })),
  createChannelGroup: vi.fn(async() => ({ code: 200, data: null })),
  updateChannelGroup: vi.fn(async() => ({ code: 200, data: null })),
  setChannelGroupStatus: vi.fn(async() => ({ code: 200, data: null })),
  deleteChannelGroup: vi.fn(async() => ({ code: 200, data: null }))
}))

vi.mock('@/api/nasub', () => mocks)

vi.mock('element-plus', async importOriginal => ({
  ...(await importOriginal<typeof import('element-plus')>()),
  ElMessage: { error: vi.fn(), success: vi.fn() }
}))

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

const noGroups = { code: 200, data: [] }

function mountPage() {
  return mount(ChannelGroups, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        ProofDialog: true,
        ProTable: { template: '<div class="protable-stub"><slot name="search" /><slot name="toolbar" /><slot name="empty" /></div>' },
        // 真 el-select 在 jsdom 里递归更新爆栈（导航/尺寸观察链，见
        // TemplatesPanel.spec 同款替身），行为无关本页断言，替身隔离
        'el-select': { template: '<div class="select-stub" />', props: ['modelValue', 'placeholder', 'clearable', 'filterable', 'multiple', 'disabled'] },
        'el-option': { props: ['label', 'value'], template: '<div class="option-stub">{{ label }}</div>' }
      }
    }
  })
}

const findBtn = (wrapper: ReturnType<typeof mountPage>, text: string) =>
  wrapper.findAll('button').find(b => b.text().includes(text))

describe('channel-groups 新建分组', () => {
  beforeEach(() => {
    mocks.listChannelGroups.mockReset().mockResolvedValue(noGroups)
  })

  it('点击新建分组打开弹窗', async () => {
    const wrapper = mountPage()
    await flushPromises()
    await flushPromises()

    const btn = findBtn(wrapper, '新建分组')
    expect(btn, '新建分组按钮存在').toBeTruthy()
    expect(btn!.attributes('disabled'), '未入组类型下按钮可用').toBeUndefined()

    await btn!.trigger('click')
    await flushPromises()

    const dlg = wrapper.find('.el-dialog')
    expect(dlg.exists(), '点击后弹窗出现').toBe(true)
  })

  it('弹窗标题携带自动带入的类型（类型不再单独展示）', async () => {
    const wrapper = mountPage()
    await flushPromises()
    await flushPromises()

    await findBtn(wrapper, '新建分组')!.trigger('click')
    await flushPromises()

    const dlg = wrapper.find('.el-dialog')
    expect(dlg.exists(), '点击后弹窗出现').toBe(true)
    // 类型已从表单隐藏（随左侧选中携带），标题承担身份标识
    expect(dlg.find('.el-dialog__title').text()).toBe('新建分组 · OpenAI')
    expect(dlg.findAll('input').some(i => (i.element as HTMLInputElement).disabled)).toBe(false)
  })

  it('同类型可挂多个分组：已入组类型的新建按钮仍可用', async () => {
    mocks.listChannelGroups.mockResolvedValue({
      code: 200,
      data: [{ id: 9, name: '大厂A', channelType: 1, settleRate: 0.8, models: 'gpt-4o', enabled: true }]
    })
    const wrapper = mountPage()
    await flushPromises()
    await flushPromises()

    const btn = findBtn(wrapper, '新建分组')
    expect(btn, '按钮存在').toBeTruthy()
    expect(btn!.attributes('disabled'), '多分组语义：已入组类型仍可再建').toBeUndefined()
  })

  it('未选模型时确定被拦下（不发创建请求）', async () => {
    const wrapper = mountPage()
    await flushPromises()
    await flushPromises()

    await findBtn(wrapper, '新建分组')!.trigger('click')
    await flushPromises()
    const dlg = wrapper.find('.el-dialog')
    expect(dlg.exists()).toBe(true)

    // 只填名称，不选模型
    const nameInput = dlg.findAll('input').find(i => !(i.element as HTMLInputElement).disabled)!
    await nameInput.setValue('X')
    const okBtn = dlg.findAll('button').find(b => /确\s*定/.test(b.text()))
    await okBtn!.trigger('click')
    await flushPromises()

    expect(mocks.createChannelGroup).not.toHaveBeenCalled()
    expect(dlg.exists(), '弹窗留在原地等待补选模型').toBe(true)
  })

  it('点左侧其他类型即切换清单（不同类型的组不串台）', async () => {
    mocks.listChannelGroups.mockResolvedValue({
      code: 200,
      data: [{ id: 9, name: '大厂A', channelType: 1, settleRate: 0.8, models: 'gpt-4o', enabled: true }]
    })
    const wrapper = mountPage()
    await flushPromises()
    await flushPromises()

    // 模拟点左侧第二行（Azure）→ current-change 换选中 → 重查
    const rows = wrapper.findAll('.el-table__row')
    expect(rows.length).toBeGreaterThan(1)
    await rows[1].trigger('click')
    await flushPromises()
    await flushPromises()

    expect(mocks.listChannelGroups.mock.calls.length).toBeGreaterThanOrEqual(2)
    expect(findBtn(wrapper, '新建分组')!.attributes('disabled')).toBeUndefined()
  })
})
