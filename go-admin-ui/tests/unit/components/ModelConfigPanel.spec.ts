import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import ModelConfigPanel from '@/components/nasub/ModelConfigPanel.vue'

/**
 * 模型配置面板：左侧渠道分类目录（接口拉取，启用项）、右侧该分类的模型
 * 名单。这里守五条主线：目录先落地再定默认选中（目录没来不空搜）、首拉
 * 口径（默认第一类 + 状态过滤「启用」）、切分类重查（页码回 1）、批量添加
 * （逗号拆分/去重/回执计数）、启停（状态列即开关，行内与批量走同一 status
 * 端点，失败回滚开关）。
 */

const mocks = vi.hoisted(() => ({
  listModelConfigs: vi.fn(),
  addModelConfigs: vi.fn(),
  setModelConfigsStatus: vi.fn(),
  listChannelTypes: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listModelConfigs: mocks.listModelConfigs,
  addModelConfigs: mocks.addModelConfigs,
  setModelConfigsStatus: mocks.setModelConfigsStatus,
  listChannelTypes: mocks.listChannelTypes
}))

const row = (id: number, model: string, enabled = true) => ({ id, channelType: 'anthropic', model, enabled })

/** count 可以超过 list 长度：让分页器相信还有下一页（翻页用例需要）。 */
const pageOf = (rows: { id: number }[], count = rows.length) => ({
  code: 200,
  data: { list: rows, count }
})

/** 批量添加的回执：added/skipped 都进成功提示。 */
const addOk = (added: number, skipped: number) => ({ code: 200, data: { added, skipped }})

/** 分类目录（data 直接是数组）：anthropic 在前，openai 第二；disabled 型不进菜单。 */
const catalogPage = () => ({
  code: 200,
  data: [
    { id: 1, value: 'anthropic', name: 'Anthropic', sort: 1, newApiType: 0, enabled: true },
    { id: 2, value: 'openai', name: 'OpenAI', sort: 2, newApiType: 0, enabled: true },
    { id: 3, value: 'retired', name: 'Retired', sort: 3, newApiType: 0, enabled: false }
  ]
})

async function mountPanel() {
  const wrapper = mount(ModelConfigPanel, {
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

const typeItems = (wrapper: ReturnType<typeof mount>) => wrapper.findAll('.type-item')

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
  // 上一条用例的 ElMessage 还挂在 body 上（3 秒后才关），先清掉再挂载
  document.body.innerHTML = ''
  mocks.listModelConfigs.mockResolvedValue(pageOf([row(1, 'claude-opus-4-5'), row(2, 'claude-haiku-4-5', false)], 25))
  mocks.addModelConfigs.mockResolvedValue(addOk(2, 1))
  mocks.setModelConfigsStatus.mockResolvedValue({ code: 200, data: null })
  mocks.listChannelTypes.mockResolvedValue(catalogPage())
})

describe('ModelConfigPanel', () => {
  it('左侧目录来自接口（启用项）：含 Anthropic/OpenAI，停用分类与未知名不进菜单', async() => {
    const wrapper = await mountPanel()
    const items = typeItems(wrapper)
    expect(items).toHaveLength(2)
    const labels = items.map(i => i.text())
    expect(labels).toEqual(['Anthropic', 'OpenAI'])
    // 默认选中第一类（Anthropic）
    expect(items[0].classes()).toContain('is-active')
    expect(items[1].classes()).not.toContain('is-active')
  })

  it('目录落地后才首搜：默认第一类 channelType + 状态过滤 enabled', async() => {
    await mountPanel()
    expect(mocks.listModelConfigs).toHaveBeenCalledTimes(1)
    expect(mocks.listModelConfigs).toHaveBeenCalledWith({
      channelType: 'anthropic', keyword: undefined, status: 'enabled', pageIndex: 1, pageSize: 10
    })
  })

  it('点左侧分类重查：channelType 换、页码回 1', async() => {
    const wrapper = await mountPanel()

    // 先翻到第 2 页，再切分类——切分类必须回到第 1 页
    await wrapper.find('.btn-next').trigger('click')
    await flushPromises()
    expect(mocks.listModelConfigs).toHaveBeenLastCalledWith(
      expect.objectContaining({ pageIndex: 2, channelType: 'anthropic' })
    )

    await typeItems(wrapper)[1].trigger('click')
    await flushPromises()
    expect(mocks.listModelConfigs).toHaveBeenLastCalledWith(
      expect.objectContaining({ channelType: 'openai', pageIndex: 1 })
    )
    expect(typeItems(wrapper)[1].classes()).toContain('is-active')
  })

  it('批量添加：逗号拆分（中英文逗号都认）/去空项/请求内去重，回执计数进提示', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '批量添加模型').trigger('click')
    const textarea = wrapper.find('.el-dialog textarea')
    await textarea.setValue(' claude-opus-4-5 ,,，claude-haiku-4-5, claude-opus-4-5 ，')
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()

    expect(mocks.addModelConfigs).toHaveBeenCalledWith({
      channelType: 'anthropic',
      names: ['claude-opus-4-5', 'claude-haiku-4-5']
    })
    // 成功提示带 added/skipped 计数
    const message = document.querySelector('.el-message')?.textContent ?? ''
    expect(message).toContain('已添加 2 个模型')
    expect(message).toContain('跳过已存在 1 个')
    // 关窗并刷新清单。jsdom 不跑关窗动画，遮罩的 v-show display 即关窗标志
    // （isVisible 不跟随行内样式，直接读 display——同 BroadcastDialog.spec）
    const overlay = wrapper.find('.el-overlay').element as HTMLElement
    expect(overlay.style.display).toBe('none')
    expect(mocks.listModelConfigs).toHaveBeenCalledTimes(2)
  })

  it('批量添加空输入不请求', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '批量添加模型').trigger('click')
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()

    expect(mocks.addModelConfigs).not.toHaveBeenCalled()
    expect(document.querySelector('.el-message')?.textContent).toContain('请输入至少一个模型名')
  })

  it('状态列即开关：翻开关走单条 status 端点，成功后重查清单', async() => {
    const wrapper = await mountPanel()

    // 第一行 enabled=true：点开关 → setModelConfigsStatus([1], false)
    const switches = wrapper.findAll('.el-switch input')
    expect(switches).toHaveLength(2)
    await switches[0].setValue(false)
    await flushPromises()

    expect(mocks.setModelConfigsStatus).toHaveBeenCalledWith([1], false)
    // 默认过滤「启用」：停用即重查清单，行从在册视图里退场（与播报管理同口径）
    expect(mocks.listModelConfigs).toHaveBeenCalledTimes(2)
  })

  it('启停失败：开关回滚、不重查清单（拦截器已报过错，这里只还原状态）', async() => {
    const wrapper = await mountPanel()
    mocks.setModelConfigsStatus.mockRejectedValueOnce(new Error('network down'))

    // 第二行 enabled=false：翻开关启用失败，开关回滚为停用
    const switches = wrapper.findAll('.el-switch input')
    await switches[1].setValue(true)
    await flushPromises()

    expect(mocks.setModelConfigsStatus).toHaveBeenCalledWith([2], true)
    expect(mocks.listModelConfigs).toHaveBeenCalledTimes(1)
    const roots = wrapper.findAll('.el-switch')
    expect(roots[1].classes()).not.toContain('is-checked')
  })

  it('批量启停走 selectedIds', async() => {
    const wrapper = await mountPanel()

    // 勾选两行，再点批量禁用。jsdom 不转发 label 点击、合成 click 也不产生
    // change，而 el-table 的行勾选挂在 input 的 change 上——逐行 trigger('change')；
    // 选择器点名勾选框自己的类，避开状态列开关（同为 checkbox 输入）
    const rowChecks = wrapper.findAll('.el-table__body-wrapper .el-checkbox__original')
    await rowChecks[0].trigger('change')
    await rowChecks[1].trigger('change')
    await flushPromises()
    await buttonByText(wrapper, '批量禁用').trigger('click')
    await flushPromises()

    expect(mocks.setModelConfigsStatus).toHaveBeenCalledWith([1, 2], false)
    expect(mocks.listModelConfigs).toHaveBeenCalledTimes(2)
  })
})
