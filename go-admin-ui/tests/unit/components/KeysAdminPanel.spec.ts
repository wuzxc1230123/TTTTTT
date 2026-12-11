import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import KeysAdminPanel from '@/components/nasub/KeysAdminPanel.vue'

/**
 * 后台「密钥管理」页面板（全量视角，无 owner 限定——供应商/子供应商弹
 * 窗的同款清单已拆到 SupplierKeysPanel / SubSupplierAdminKeysPanel）：七列
 * 清单（供应商/标签/分类/去向/推进情况/渠道消耗/最后更新时间）+ 五条件
 * 筛选（标签/渠道分类/供应商/状态/时间——状态默认启用，批内任一停用即
 * 整批算停用；时间落在批次最后更新上）+ 操作列「渠道管理」（开渠道明细弹
 * 窗——单面渠道清单，无请求日志 tab）与「测试连接」（按提交拉建成渠道
 * 行，逐模型跑真实调用）；标签列只作展示。行级启停在弹窗里按行下发
 * （聚批摘钥/接回或渠道级），整批停启按钮退役。
 */

const mocks = vi.hoisted(() => ({
  listChannelTypes: vi.fn(),
  listAdminSupplyKeys: vi.fn(),
  listAdminKeyChannels: vi.fn(),
  listAdminKeyLogs: vi.fn(),
  setAdminKeyStatus: vi.fn(),
  setAdminChannelStatus: vi.fn(),
  startAdminSubmitTest: vi.fn(),
  pollAdminSubmitTest: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listChannelTypes: mocks.listChannelTypes,
  listAdminSupplyKeys: mocks.listAdminSupplyKeys,
  listAdminKeyChannels: mocks.listAdminKeyChannels,
  listAdminKeyLogs: mocks.listAdminKeyLogs,
  setAdminKeyStatus: mocks.setAdminKeyStatus,
  setAdminChannelStatus: mocks.setAdminChannelStatus,
  startAdminSubmitTest: mocks.startAdminSubmitTest,
  pollAdminSubmitTest: mocks.pollAdminSubmitTest
}))

const keyItem = (over: Record<string, unknown> = {}) => ({
  submitId: 'sub-1', label: 'auto-20261209-120000-ab12', channelType: 'anthropic',
  keyCount: 2, tasks: 4, pending: 1, created: 2, failed: 1,
  createdAt: 1765262400, keyUpdatedAt: 0, updatedAt: 1765272400, status: 1, keyIds: [11, 12],
  logCount: 0, usedPromptTokens: 0, usedCompletionTokens: 0, usedQuota: 0,
  channelUsedUsd: 0.0042,
  ownerUserId: 21, ownerName: 'alpha', ...over
})

const channelRow = (over: Record<string, unknown> = {}) => ({
  id: 1, supplyKeyId: 1, siteId: 1, siteName: '主站', state: 'created', groupName: 'vip',
  models: 3, modelNames: ['claude-opus-4-5'], split: 1, newapiChannelId: 77, channelName: 'auto-20261209-n1',
  attempts: 0, lastError: '', updatedAt: 1765262400,
  keyMasked: 'sk-a****b9c2', reqSuccess: 17, reqFailed: 3, successRate: 85,
  excluded: false, wantStatus: 1, statusDirty: false, keysDirty: false, configDirty: false,
  cachedStatus: 1, cachedUsedQuota: 0, stateReadStatus: 'healthy', usedUsd: 0.01, remoteDeleted: false, ...over
})

const logRow = (over: Record<string, unknown> = {}) => ({
  siteName: '主站', modelName: 'claude-opus-4-5', promptTokens: 100,
  completionTokens: 50, quota: 500, quotaUsd: 0.001, useTime: 2, createdAt: 1765262400, ...over
})

async function mountPanel() {
  const wrapper = mount(KeysAdminPanel, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        // el-select 在 jsdom 下递归自更新（布局观察循环），过滤不在射程内
        'el-select': true,
        'el-option': true
      }
    }
  })
  await flushPromises()
  return wrapper
}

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
      matches: false, media: query, onchange: null,
      addEventListener() { /* noop */ }, removeEventListener() { /* noop */ },
      addListener() { /* noop */ }, removeListener() { /* noop */ }, dispatchEvent: () => false
    }) as MediaQueryList
  }
})

beforeEach(() => {
  vi.clearAllMocks()
  document.body.innerHTML = ''
  mocks.listChannelTypes.mockResolvedValue({ code: 200, data: [] })
  mocks.listAdminSupplyKeys.mockResolvedValue({
    code: 200, data: {
      list: [
        keyItem(),
        keyItem({ submitId: 'sub-2', label: 'beta-20261209-090000-cd34', ownerUserId: 22, ownerName: 'beta' })
      ],
      count: 2
    }
  })
  mocks.listAdminKeyChannels.mockResolvedValue({
    code: 200, data: { list: [channelRow()], count: 1 }
  })
  mocks.listAdminKeyLogs.mockResolvedValue({
    code: 200, data: { list: [logRow()], count: 1 }
  })
  mocks.setAdminChannelStatus.mockResolvedValue({ code: 200, data: { synced: true, message: '' }})
  mocks.startAdminSubmitTest.mockResolvedValue({
    code: 200, data: { testId: 'admin-sub-1-1', submitId: 'sub-1', done: false, ok: false, msg: '' }
  })
  mocks.pollAdminSubmitTest.mockResolvedValue({
    code: 200, data: { testId: 'admin-sub-1-1', submitId: 'sub-1', done: true, ok: true, msg: '测试通过' }
  })
})

describe('KeysAdminPanel', () => {
  it('全量清单：两个归属人的提交都可见，七列口径齐备，过滤参数上送', async() => {
    const wrapper = await mountPanel()
    const text = wrapper.find('.el-table').text()
    expect(text).toContain('alpha')
    expect(text).toContain('beta')
    expect(text).toContain('auto-20261209-120000-ab12')
    expect(text).toContain('beta-20261209-090000-cd34')
    // 七列：去向（密钥数→渠道数）、推进三计数、渠道消耗、最后更新时间
    expect(text).toContain('去向')
    expect(text).toContain('推进情况')
    expect(text).toContain('渠道消耗')
    expect(text).toContain('0.0042')
    expect(text).toContain('待推 1')
    expect(text).toContain('已建成 2')
    expect(text).toContain('失败 1')
    // 首取带上分页参数；状态默认「启用」（运维视角先进来看活着的批次），
    // 时间未填不上送
    const call = mocks.listAdminSupplyKeys.mock.calls[0][0]
    expect(call.pageIndex).toBe(1)
    expect(call.pageSize).toBeGreaterThan(0)
    expect(call.status).toBe(1)
    expect(call.start).toBeUndefined()
    expect(call.end).toBeUndefined()
    expect(wrapper.findAll('.el-table__row').length).toBe(2)
  })

  it('清单五条件筛选：标签→渠道分类→供应商→状态→时间，文本条件上送（模糊口径）', async() => {
    const wrapper = await mountPanel()
    // 状态是 stub 的下拉、时间是范围选择器——按 form-item 逐位取，顺序即口味
    const items = wrapper.findAll('.pro-table__search .el-form-item')
    expect(items.length).toBe(5)
    expect(items[0].text()).toContain('标签')
    expect(items[1].text()).toContain('渠道分类')
    expect(items[2].text()).toContain('供应商')
    expect(items[3].text()).toContain('状态')
    expect(items[4].text()).toContain('时间范围')
    await items[0].find('input').setValue('auto')
    await items[2].find('input').setValue('gys')
    await wrapper.find('.pro-table__search').trigger('submit')
    await flushPromises()
    const last = mocks.listAdminSupplyKeys.mock.calls.at(-1)![0]
    expect(last).toMatchObject({ owner: 'gys', label: 'auto', status: 1, pageIndex: 1 })
  })

  it('list status switch updates all keys in the submission', async() => {
    const wrapper = await mountPanel()
    const firstRow = wrapper.findAll('.el-table__row')[0]
    const buttons = firstRow.findAll('button')
    expect(buttons.length).toBeGreaterThan(0)
    // 操作列两个入口：渠道管理（开渠道明细弹窗）+ 测试连接；标签列不再可点
    expect(buttons.some(b => b.text().includes('渠道管理'))).toBe(true)
    expect(buttons.some(b => b.text().includes('测试连接'))).toBe(true)
    expect(firstRow.find('.label-cell').element.tagName).toBe('SPAN')
    mocks.setAdminKeyStatus.mockResolvedValue({ data: { synced: true }})
    await firstRow.find('.el-switch').trigger('click')
    await flushPromises()
    expect(mocks.setAdminKeyStatus).toHaveBeenCalledWith(11, false)
    expect(mocks.setAdminKeyStatus).toHaveBeenCalledWith(12, false)
  })

  it('操作列渠道管理：渠道明细弹窗单面（无请求日志 tab），按提交拉后台端点', async() => {
    const wrapper = await mountPanel()
    const manageBtn = wrapper.findAll('.el-table__row')[0].findAll('button')
      .find(b => b.text().includes('渠道管理'))
    expect(manageBtn).toBeTruthy()
    await manageBtn!.trigger('click')
    await flushPromises()
    expect(mocks.listAdminKeyChannels).toHaveBeenCalledTimes(1)
    expect(mocks.listAdminKeyChannels.mock.calls[0][0]).toBe('sub-1')
    expect(mocks.listAdminKeyChannels.mock.calls[0][1]).toMatchObject({ pageIndex: 1, pageSize: 10 })
    // 请求日志 tab 退役：日志端点一次都不调
    expect(mocks.listAdminKeyLogs).not.toHaveBeenCalled()
    const dialog = wrapper.find('.el-dialog')
    expect(dialog.text()).toContain('渠道明细 · auto-20261209-120000-ab12')
    expect(dialog.find('.el-tabs').exists()).toBe(false)
    // 明细七列分列：渠道名称、站点、模型、已用额度、时间、最近错误、状态（成功率列已退场）
    expect(dialog.text()).toContain('auto-20261209-n1')
    expect(dialog.text()).toContain('主站')
    expect(dialog.text()).toContain('claude-opus-4-5')
    expect(dialog.text()).toContain('$0.01')
    expect(dialog.text()).toContain('渠道名称')
    expect(dialog.text()).toContain('模型')
    expect(dialog.text()).toContain('已用额度')
    expect(dialog.text()).toContain('时间')
    expect(dialog.text()).toContain('最近错误')
    expect(dialog.text()).not.toContain('成功率')
    // 与站点管理页同款布局：渠道名称模糊查询（占位挂在输入框上）+ 分页托管
    const searchInput = dialog.find('.pro-table__search input')
    expect(searchInput.attributes('placeholder')).toContain('渠道名称')
    expect(dialog.find('.el-dialog .el-pagination').exists()).toBe(true)
  })

  it('明细弹窗四条件查询：渠道名/站点/供应商上送（模糊口径）', async() => {
    const wrapper = await mountPanel()
    await wrapper.findAll('.el-table__row')[0].findAll('button')
      .find(b => b.text().includes('渠道管理'))!.trigger('click')
    await flushPromises()
    // 逐条件定位（渠道名/站点/供应商）：文本条件在前三项，状态是 stub 的
    // 下拉、时间是范围选择器——按 form-item 取各自的 input，不数裸 input
    const items = wrapper.findAll('.el-dialog .pro-table__search .el-form-item')
    expect(items.length).toBe(5)
    await items[0].find('input').setValue('zz99')
    await items[1].find('input').setValue('主站')
    await items[2].find('input').setValue('gys')
    // .pro-table__search 本身就是搜索表单（el-form），submit 即查
    await wrapper.find('.el-dialog .pro-table__search').trigger('submit')
    await flushPromises()
    const last = mocks.listAdminKeyChannels.mock.calls.at(-1)!
    expect(last[0]).toBe('sub-1')
    expect(last[1]).toMatchObject({ channelName: 'zz99', siteName: '主站', owner: 'gys', pageIndex: 1 })
  })

  it('操作列测试连接：立即开窗——目标先亮「测试中」，轮询 done 落成功与耗时', async() => {
    let polls = 0
    mocks.startAdminSubmitTest.mockResolvedValue({
      code: 200, data: { testId: 'admin-sub-1-1', submitId: 'sub-1', target: '主站（sk-a****b9c2）', done: false, ok: false, msg: '', seconds: 0 }
    })
    mocks.pollAdminSubmitTest.mockImplementation(async() => {
      polls++
      if (polls >= 2) {
        return { code: 200, data: { testId: 'admin-sub-1-1', submitId: 'sub-1', target: '主站（sk-a****b9c2）', done: true, ok: true, msg: '测试通过', seconds: 1.2 }}
      }
      return { code: 200, data: { testId: 'admin-sub-1-1', submitId: 'sub-1', target: '主站（sk-a****b9c2）', done: false, ok: false, msg: '', seconds: 0 }}
    })
    const wrapper = await mountPanel()
    const testBtn = wrapper.findAll('.el-table__row')[0].findAll('button')
      .find(b => b.text().includes('测试连接'))
    expect(testBtn).toBeTruthy()
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    try {
      await testBtn!.trigger('click')
      await flushPromises()
      // start 直接发起并自动开窗：标题带标签、目标行先亮「测试中」骨架
      expect(mocks.startAdminSubmitTest).toHaveBeenCalledWith('sub-1')
      const dlg = wrapper.find('.el-dialog')
      expect(dlg.exists()).toBe(true)
      expect(dlg.text()).toContain('测试连接 · auto-20261209-120000-ab12')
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

  it('操作列测试连接失败：弹窗落失败态，站点理由随结果与摘要如实透出', async() => {
    mocks.startAdminSubmitTest.mockResolvedValue({
      code: 200, data: { testId: 'admin-sub-1-1', submitId: 'sub-1', target: '主站', done: false, ok: false, msg: '', seconds: 0 }
    })
    mocks.pollAdminSubmitTest.mockResolvedValue({
      code: 200, data: { testId: 'admin-sub-1-1', submitId: 'sub-1', target: '主站', done: true, ok: false, msg: '无可用渠道', seconds: 0.3 }
    })
    const wrapper = await mountPanel()
    const testBtn = wrapper.findAll('.el-table__row')[0].findAll('button')
      .find(b => b.text().includes('测试连接'))
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    try {
      await testBtn!.trigger('click')
      await flushPromises()
      await vi.advanceTimersByTimeAsync(1000)
      await flushPromises()
      const dlg = wrapper.find('.el-dialog').text()
      expect(dlg).toContain('无可用渠道')
    } finally {
      vi.useRealTimers()
    }
  })

  it('明细弹窗行级启停：建成行给开关，点击下发意图（id + enabled）', async() => {
    const wrapper = await mountPanel()
    await wrapper.findAll('.el-table__row')[0].findAll('button').find(b => b.text().includes('渠道管理'))!.trigger('click')
    await flushPromises()
    const sw = wrapper.find('.el-dialog .el-table__row .el-switch')
    expect(sw.exists()).toBe(true)
    await sw.trigger('click')
    await flushPromises()
    expect(mocks.setAdminChannelStatus).toHaveBeenCalledWith(1, false)
    expect(document.querySelector('.el-message')?.textContent).toContain('已停用（已同步到站点）')
    // 成功后重拉渠道清单（意图与站点快照对齐）
    expect(mocks.listAdminKeyChannels.mock.calls.length).toBeGreaterThan(1)
  })

  it('明细弹窗行级启停未同步：如实报「稍后自动重试」并带站点原因', async() => {
    mocks.setAdminChannelStatus.mockResolvedValue({ code: 200, data: { synced: false, message: '站点已停用' }})
    const wrapper = await mountPanel()
    await wrapper.findAll('.el-table__row')[0].findAll('button').find(b => b.text().includes('渠道管理'))!.trigger('click')
    await flushPromises()
    await wrapper.find('.el-dialog .el-table__row .el-switch').trigger('click')
    await flushPromises()
    const toast = document.querySelector('.el-message')?.textContent ?? ''
    expect(toast).toContain('稍后自动重试')
    expect(toast).toContain('站点已停用')
  })

  it('明细弹窗行级启停失败回滚：开关回到原位且不误报成功', async() => {
    mocks.setAdminChannelStatus.mockRejectedValue(new Error('boom'))
    const wrapper = await mountPanel()
    await wrapper.findAll('.el-table__row')[0].findAll('button').find(b => b.text().includes('渠道管理'))!.trigger('click')
    await flushPromises()
    const sw = wrapper.find('.el-dialog .el-table__row .el-switch')
    await sw.trigger('click')
    await flushPromises()
    expect(mocks.setAdminChannelStatus).toHaveBeenCalled()
    expect(wrapper.find('.el-dialog .el-table__row .el-switch').classes()).toContain('is-checked')
    expect(document.querySelector('.el-message')?.textContent ?? '').not.toContain('已停用')
  })
})
