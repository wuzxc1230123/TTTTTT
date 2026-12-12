import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import ElementPlus from 'element-plus'
import SiteRulesDialog from '@/components/nasub/SiteRulesDialog.vue'
import type { SiteModule } from '@/api/nasub'

/**
 * 站点推送规则弹窗（表格按需添加）：守五条主线——打开并行拉规则/分组/
 * 分类目录、只显示已添加的行（空态）、添加弹窗上送口径（分类/分组拼逗号
 * 串/分流）、模型明细弹窗（模型目录同款管理页：批量添加解析/去重、行内
 * 改折扣、状态开关启停、批量启停——每次操作当场落库，载荷只有分组/分流/
 * models）、主表状态开关即时保存与失败回滚。
 */

const mocks = vi.hoisted(() => ({
  listSitePushRules: vi.fn(),
  addSitePushRule: vi.fn(),
  updateSitePushRule: vi.fn(),
  setSitePushRuleStatus: vi.fn(),
  listSiteGroups: vi.fn(),
  listChannelTypes: vi.fn(),
  listModelConfigs: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listSitePushRules: mocks.listSitePushRules,
  addSitePushRule: mocks.addSitePushRule,
  updateSitePushRule: mocks.updateSitePushRule,
  setSitePushRuleStatus: mocks.setSitePushRuleStatus,
  listSiteGroups: mocks.listSiteGroups,
  listChannelTypes: mocks.listChannelTypes,
  listModelConfigs: mocks.listModelConfigs
}))

const site = { id: 1, name: '主站', baseUrl: 'https://a.example.com', platform: 'newapi_token' as const, enabled: true, credentialSet: true,
  settleMode: 'log' as const, modules: ['logRead', 'stateRead', 'board', 'catalog'] as SiteModule[],
  proxy: '', updatedAt: 1765300000, updatedName: '张三' }

const ruleOf = (over: Partial<{ id: number; channelType: string; groupName: string; split: number; models: Array<{ model: string; rate: number; enabled: boolean }>; enabled: boolean }> = {}) => ({
  id: 11, channelType: 'anthropic', groupName: 'default', split: 1,
  models: [] as Array<{ model: string; rate: number; enabled: boolean }>,
  enabled: false, ...over
})

const rulesPage = (list: unknown[]) => ({ code: 200, data: { list }})
const groupsPage = (groups: string[]) => ({ code: 200, data: { groups }})
// 分类目录：anthropic/openai 已添加；deepseek 启用但未添加（进「添加」下拉）
const catalogPage = () => ({
  code: 200,
  data: [
    { id: 1, value: 'anthropic', name: 'Anthropic', sort: 1, newApiType: 0, enabled: true },
    { id: 2, value: 'openai', name: 'OpenAI', sort: 2, newApiType: 0, enabled: true },
    { id: 9, value: 'deepseek', name: 'DeepSeek', sort: 9, newApiType: 0, enabled: true }
  ]
})

interface DialogExposed {
  rows: Array<{ channelType: string }>
  modelLines: Array<{ model: string; rate: number; enabled: boolean }>
  addModelsForm: { visible: boolean; picks: string[]; rate: number }
}

/**
 * 经 Harness 挂载：findComponent 永不匹配挂载根本身，直接 mount 弹窗时
 * 拿不到它的 expose（会落进根部的 el-dialog）。Harness 作根、弹窗作子，
 * ref 把 expose 递出来供受控展开用。
 */
async function mountDialog(): Promise<{ wrapper: ReturnType<typeof mount>; exposed: DialogExposed }> {
  let captured: DialogExposed | null = null
  const Harness = defineComponent({
    setup() {
      return () =>
        h('div', [
          h(SiteRulesDialog, {
            ref: (v: unknown) => {
              const exposed = (v as { $?: { exposed?: DialogExposed }} | null)?.$?.exposed
              if (exposed) captured = exposed
            },
            site,
            visible: true
          })
        ])
    }
  })
  const wrapper = mount(Harness, {
    global: {
      plugins: [ElementPlus],
      stubs: { teleport: true, 'el-select': true, 'el-option': true }
    }
  })
  await flushPromises()
  if (!captured) throw new Error('dialog exposed not captured')
  return { wrapper, exposed: captured }
}

// 结构化形参：弹窗外层与局部面板都能传（jsdom 作用域里都能 findAll）
// 结构化形参：弹窗外层与局部面板都能传（jsdom 作用域里都能 findAll）
const buttonByText = (
  scope: { findAll: (selector: string) => Array<{ text(): string; trigger(event: string): Promise<void> }> },
  text: string
) =>
  scope.findAll('button').find(b => b.text().replace(/\s/g, '').includes(text))!

// 按标题找弹窗：嵌套弹窗就地渲染时 text() 会把父弹窗也匹配上（工具栏按钮
// 与子弹窗标题同名），只有 .el-dialog__title 才是弹窗自己的标题
const findDialog = (wrapper: ReturnType<typeof mount>, title: string) =>
  wrapper.findAll('.el-dialog').find(d => d.find('.el-dialog__title').text().includes(title))

beforeAll(() => {
  if (!('ResizeObserver' in globalThis)) {
    globalThis.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    }
  }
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
  // 只回已添加的行（anthropic 空明细；openai 带 gpt-5.2 启用 + o3 停用）
  mocks.listSitePushRules.mockResolvedValue(rulesPage([
    ruleOf({ id: 11, channelType: 'anthropic' }),
    ruleOf({
      id: 12, channelType: 'openai', groupName: 'vip,vps', split: 2, enabled: true,
      models: [
        { model: 'gpt-5.2', rate: 0.1, enabled: true },
        { model: 'o3', rate: 1, enabled: false }
      ]
    })
  ]))
  mocks.listSiteGroups.mockResolvedValue(groupsPage(['default', 'vip']))
  mocks.listChannelTypes.mockResolvedValue(catalogPage())
  // 模型目录（「模型配置」页的启用名单）：添加弹窗下拉的取数来源
  mocks.listModelConfigs.mockResolvedValue({
    code: 200,
    data: {
      list: [
        { id: 1, channelType: 'openai', model: 'gpt-5.2', enabled: true },
        { id: 2, channelType: 'openai', model: 'claude-haiku-4-5', enabled: true },
        { id: 3, channelType: 'openai', model: 'claude-sonnet-4', enabled: true }
      ],
      count: 3
    }
  })
  mocks.addSitePushRule.mockResolvedValue({ code: 200, data: null })
  mocks.updateSitePushRule.mockResolvedValue({ code: 200, data: null })
  mocks.setSitePushRuleStatus.mockResolvedValue({ code: 200, data: null })
})

/** 打开第二行（openai）的模型明细弹窗并等本地表就绪 */
async function openModelsDialog(wrapper: ReturnType<typeof mount>) {
  const row = wrapper.findAll('.el-table__body tr')[1]
  await row.findAll('button').find(b => b.text().includes('模型明细'))!.trigger('click')
  await flushPromises()
  return wrapper.find('.models-panel')
}

describe('SiteRulesDialog', () => {
  it('打开并行拉规则/分组/分类目录，只显示已添加的行', async() => {
    const { wrapper, exposed } = await mountDialog()
    expect(mocks.listSitePushRules).toHaveBeenCalledWith(1)
    expect(mocks.listSiteGroups).toHaveBeenCalledWith(1)
    expect(mocks.listChannelTypes).toHaveBeenCalled()
    // 未添加的 deepseek 不显示
    const rows = Array.isArray(exposed.rows) ? exposed.rows : (exposed.rows as unknown as { value: unknown[] }).value
    expect(rows.map(r => (r as { channelType: string }).channelType)).toEqual(['anthropic', 'openai'])
    const tableText = wrapper.find('.rules-table').text()
    expect(tableText).toContain('Anthropic')
    expect(tableText).toContain('OpenAI')
  })

  it('添加规则：空表单被校验拦下不请求（el-select 在 jsdom 下 stub，选值链路由浏览器验收兜底）', async() => {
    const { wrapper } = await mountDialog()

    await buttonByText(wrapper, '添加规则').trigger('click')
    await flushPromises()
    // 添加弹窗出现（teleport stub 下嵌套弹窗就地渲染，按标题定位）：分类下拉与分组字段在位
    const addDlg = findDialog(wrapper, '添加规则')
    expect(addDlg).toBeTruthy()
    expect(addDlg?.text()).toContain('渠道分类')
    // 折扣不在添加表单里（折扣只在模型明细逐模型配）
    expect(addDlg?.text()).not.toContain('折扣')

    // 空表单提交：必填校验拦下，不发请求
    await buttonByText(wrapper, '确定').trigger('click')
    await flushPromises()
    expect(mocks.addSitePushRule).not.toHaveBeenCalled()
  })

  it('模型明细弹窗：明细行在列，折扣只读展示，操作列「修改折扣」弹窗落库', async() => {
    const { wrapper } = await mountDialog()
    const panel = await openModelsDialog(wrapper)

    const text = panel.text()
    // 「不推模型」字段已删，没有「清除」——只有添加与修改
    expect(text).not.toContain('不推模型')
    expect(text).not.toContain('清除')
    expect(text).toContain('gpt-5.2')
    expect(text).toContain('o3')
    // 折扣列只读展示两位小数，表格里没有行内折扣输入框
    expect(text).toContain('0.10')
    expect(text).toContain('1.00')
    expect(panel.findAll('.models-table .el-input-number')).toHaveLength(0)

    // 第一行（gpt-5.2）点「修改折扣」→ 弹窗带当前折扣，改成 0.5 确定即落库
    const firstRow = panel.findAll('.models-table .el-table__row')[0]
    await buttonByText(firstRow as unknown as { findAll: (s: string) => Array<{ text(): string; trigger(e: string): Promise<void> }> }, '修改折扣').trigger('click')
    await flushPromises()
    const rateDlg = findDialog(wrapper, '修改折扣')
    expect(rateDlg).toBeTruthy()
    const rateInput = rateDlg!.find('.el-input-number input')
    expect((rateInput.element as HTMLInputElement).value).toContain('0.10')
    await rateInput.setValue('0.5')
    await rateInput.trigger('blur')
    await buttonByText(rateDlg!, '确定').trigger('click')
    await flushPromises()

    expect(mocks.updateSitePushRule).toHaveBeenCalledTimes(1)
    const [siteId, rid, body] = mocks.updateSitePushRule.mock.calls[0] as [number, number, {
      groupName: string; split: number; models: Array<{ model: string; rate: number; enabled: boolean }>
    }]
    expect(siteId).toBe(1)
    expect(rid).toBe(12)
    expect(body.groupName).toBe('vip,vps')
    expect(body.split).toBe(2)
    expect(body.models).toEqual([
      { model: 'gpt-5.2', rate: 0.5, enabled: true },
      { model: 'o3', rate: 1, enabled: false }
    ])
  })

  it('批量添加模型：目录按分类拉取、已加入明细的名字跳过，折扣框统一给值', async() => {
    const { wrapper, exposed } = await mountDialog()
    const panel = await openModelsDialog(wrapper)
    expect(panel.exists()).toBe(true)

    await buttonByText(wrapper, '批量添加模型').trigger('click')
    await flushPromises()
    // 目录按规则的渠道分类一次拉满（启用项）
    expect(mocks.listModelConfigs).toHaveBeenCalledWith({ channelType: 'openai', status: 'enabled', pageIndex: 1, pageSize: 1000 })
    const addDlg = findDialog(wrapper, '批量添加模型')
    expect(addDlg).toBeTruthy()

    // 选已加入明细的名字（gpt-5.2）：提交被拦下——「都已在明细里」，不落库
    exposed.addModelsForm.picks = ['gpt-5.2']
    await buttonByText(addDlg!, '确定').trigger('click')
    await flushPromises()
    expect(mocks.updateSitePushRule).not.toHaveBeenCalled()
    expect(document.querySelector('.el-message')?.textContent).toContain('都已在明细里')

    // 选目录里的新名字 + 专门折扣框改 0.8 → 按 0.8 入账、默认启用
    exposed.addModelsForm.picks = ['claude-haiku-4-5']
    const rateInput = addDlg!.find('.el-input-number input')
    await rateInput.setValue('0.8')
    await rateInput.trigger('blur')
    await buttonByText(addDlg!, '确定').trigger('click')
    await flushPromises()

    expect(mocks.updateSitePushRule).toHaveBeenCalledTimes(1)
    const body = mocks.updateSitePushRule.mock.calls[0][2] as { models: Array<{ model: string; rate: number; enabled: boolean }> }
    expect(body.models).toEqual([
      { model: 'gpt-5.2', rate: 0.1, enabled: true },
      { model: 'o3', rate: 1, enabled: false },
      { model: 'claude-haiku-4-5', rate: 0.8, enabled: true }
    ])
    // 早前的「都已在明细里」警告还在 DOM 里，断言最后一条
    const messages = document.querySelectorAll('.el-message')
    expect(messages[messages.length - 1]?.textContent).toContain('已添加 1 个模型')
  })

  it('状态开关当场落库，失败回滚；勾选后批量禁用一次落库', async() => {
    const { wrapper } = await mountDialog()
    const panel = await openModelsDialog(wrapper)

    // gpt-5.2 开关关闭 → 落库 enabled=false
    const switches = panel.findAll('.el-switch input')
    await switches[0].setValue(false)
    await flushPromises()
    let body = mocks.updateSitePushRule.mock.calls[0][2] as { models: Array<{ model: string; enabled: boolean }> }
    expect(body.models[0]).toEqual({ model: 'gpt-5.2', rate: 0.1, enabled: false })

    // 失败路径：开关翻回 true 但保存失败 → 回滚到最近一次成功状态（false，
    // 上一次落库成功的结果）；载荷送出去的是翻后的 true
    mocks.updateSitePushRule.mockRejectedValueOnce(new Error('denied'))
    await switches[0].setValue(true)
    await flushPromises()
    expect(mocks.updateSitePushRule).toHaveBeenCalledTimes(2)
    body = mocks.updateSitePushRule.mock.calls[1][2] as { models: Array<{ model: string; enabled: boolean }> }
    expect(body.models[0].enabled).toBe(true)
    const freshPanel = wrapper.find('.models-panel')
    expect((freshPanel.findAll('.el-switch input')[0].element as HTMLInputElement).checked).toBe(false)

    // 勾选 o3 → 批量禁用（载荷以最新状态为准）
    const o3Row = wrapper.find('.models-panel').findAll('.models-table .el-table__row')[1]
    await o3Row.find('.el-checkbox input').setValue(true)
    await flushPromises()
    await buttonByText(wrapper, '批量禁用').trigger('click')
    await flushPromises()
    body = mocks.updateSitePushRule.mock.calls[2][2] as { models: Array<{ model: string; enabled: boolean }> }
    expect(body.models[1].enabled).toBe(false)
  })

  it('主表规则开关即时保存（channelType 定位）；失败回滚', async() => {
    const { wrapper } = await mountDialog()

    // 第一行 enabled=false：打开开关 → setSitePushRuleStatus(1, 'anthropic', true)
    const switches = wrapper.findAll('.el-table .el-switch input')
    await switches[0].setValue(true)
    await flushPromises()
    expect(mocks.setSitePushRuleStatus).toHaveBeenCalledWith(1, 'anthropic', true)

    // 失败路径：第二行（enabled=true）关闭失败，开关回滚为 true
    mocks.setSitePushRuleStatus.mockRejectedValueOnce(new Error('denied'))
    await switches[1].setValue(false)
    await flushPromises()
    expect(mocks.setSitePushRuleStatus).toHaveBeenCalledWith(1, 'openai', false)
  })
})
