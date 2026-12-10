import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import KeysAdminPanel from '@/components/nasub/KeysAdminPanel.vue'

/**
 * 后台「密钥管理」面板：七列清单（供应商/标签/分类/去向/推进情况/渠道消
 * 耗/最后更新时间），操作列不设——点标签开明细弹窗（后台端点：渠道行 +
 * 请求日志两轮），行级启停在弹窗里按行下发（聚批摘钥/接回或渠道级），
 * 整批停启按钮退役。
 */

const mocks = vi.hoisted(() => ({
  listChannelTypes: vi.fn(),
  listAdminSupplyKeys: vi.fn(),
  listAdminKeyChannels: vi.fn(),
  listAdminKeyLogs: vi.fn(),
  setAdminKeyStatus: vi.fn(),
  setAdminChannelStatus: vi.fn(),
  testAdminKeyChannel: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listChannelTypes: mocks.listChannelTypes,
  listAdminSupplyKeys: mocks.listAdminSupplyKeys,
  listAdminKeyChannels: mocks.listAdminKeyChannels,
  listAdminKeyLogs: mocks.listAdminKeyLogs,
  setAdminKeyStatus: mocks.setAdminKeyStatus,
  setAdminChannelStatus: mocks.setAdminChannelStatus,
  testAdminKeyChannel: mocks.testAdminKeyChannel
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
  models: 3, split: 1, newapiChannelId: 77, channelName: 'auto-20261209-n1',
  attempts: 0, lastError: '', updatedAt: 1765262400,
  keyMasked: 'sk-a****b9c2', reqSuccess: 17, reqFailed: 3, successRate: 85,
  excluded: false, wantStatus: 1, statusDirty: false, keysDirty: false, configDirty: false,
  cachedStatus: 1, cachedUsedQuota: 0, usedUsd: 0.01, remoteDeleted: false, ...over
})

const logRow = (over: Record<string, unknown> = {}) => ({
  siteName: '主站', modelName: 'claude-opus-4-5', promptTokens: 100,
  completionTokens: 50, quota: 500, quotaUsd: 0.001, useTime: 2, createdAt: 1765262400, ...over
})

async function mountPanel(ownerId?: number, includeChildren?: boolean) {
  const wrapper = mount(KeysAdminPanel, {
    props: { ownerId, includeChildren },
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
})

describe('KeysAdminPanel', () => {
  it('searches within the selected supplier family and preserves scope on reset', async() => {
    const wrapper = await mountPanel(7, true)
    expect(mocks.listAdminSupplyKeys.mock.lastCall?.[0]).toMatchObject({ ownerId: 7, includeChildren: true })
    const search = wrapper.find('form.pro-table__search')
    expect(search.findAll('input')).toHaveLength(2)
    await search.findAll('input')[1].setValue('child')
    await search.trigger('submit')
    await flushPromises()
    expect(mocks.listAdminSupplyKeys.mock.lastCall?.[0]).toMatchObject({ ownerId: 7, includeChildren: true, owner: 'child' })
    await search.findAll('button').find(b => b.text().includes('重置'))!.trigger('click')
    await flushPromises()
    expect(mocks.listAdminSupplyKeys.mock.lastCall?.[0]).toMatchObject({ ownerId: 7, includeChildren: true, owner: undefined })
  })

  it('keeps the selected sub-supplier fixed when searching and resetting', async() => {
    const wrapper = await mountPanel(42)
    expect(mocks.listAdminSupplyKeys.mock.lastCall?.[0].ownerId).toBe(42)
    const search = wrapper.find('form.pro-table__search')
    expect(search.findAll('input')).toHaveLength(1)
    await search.find('input').setValue('needle')
    await search.trigger('submit')
    await flushPromises()
    expect(mocks.listAdminSupplyKeys.mock.lastCall?.[0]).toMatchObject({ ownerId: 42, label: 'needle' })
    await search.findAll('button').find(b => b.text().includes('重置'))!.trigger('click')
    await flushPromises()
    expect(mocks.listAdminSupplyKeys.mock.lastCall?.[0]).toMatchObject({ ownerId: 42, label: undefined })
  })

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
    // 首取带上分页参数；查询体里的过滤键至少出现（未填为 undefined 不送）
    const call = mocks.listAdminSupplyKeys.mock.calls[0][0]
    expect(call.pageIndex).toBe(1)
    expect(call.pageSize).toBeGreaterThan(0)
    expect(wrapper.findAll('.el-table__row').length).toBe(2)
  })

  it('list status switch updates all keys in the submission', async() => {
    const wrapper = await mountPanel()
    const firstRow = wrapper.findAll('.el-table__row')[0]
    const buttons = firstRow.findAll('button')
    expect(buttons.length).toBeGreaterThan(0)
    expect(buttons.every(b => b.text().includes('auto-20261209-120000-ab12'))).toBe(true)
    mocks.setAdminKeyStatus.mockResolvedValue({ data: { synced: true }})
    await firstRow.find('.el-switch').trigger('click')
    await flushPromises()
    expect(mocks.setAdminKeyStatus).toHaveBeenCalledWith(11, false)
    expect(mocks.setAdminKeyStatus).toHaveBeenCalledWith(12, false)
  })

  it('点击标签：明细弹窗按提交拉后台端点（渠道 + 日志两轮）', async() => {
    const wrapper = await mountPanel()
    const label = wrapper.findAll('.el-table__row')[0].findAll('button')[0]
    await label.trigger('click')
    await flushPromises()
    expect(mocks.listAdminKeyChannels).toHaveBeenCalledTimes(1)
    expect(mocks.listAdminKeyChannels.mock.calls[0][0]).toBe('sub-1')
    expect(mocks.listAdminKeyLogs).toHaveBeenCalledTimes(1)
    const dialog = wrapper.find('.el-dialog')
    expect(dialog.text()).toContain('渠道明细 · auto-20261209-120000-ab12')
    // 明细六列：渠道名 + 站点副行、脱敏钥、成功率、已用额度、最近错误、状态
    expect(dialog.text()).toContain('auto-20261209-n1')
    expect(dialog.text()).toContain('主站')
    expect(dialog.text()).toContain('sk-a****b9c2')
    expect(dialog.text()).toContain('85.0%')
    expect(dialog.text()).toContain('$0.01')
    expect(dialog.text()).toContain('成功率')
    expect(dialog.text()).toContain('已用额度')
  })

  it('明细弹窗行级启停：建成行给开关，点击下发意图（id + enabled）', async() => {
    const wrapper = await mountPanel()
    await wrapper.findAll('.el-table__row')[0].findAll('button')[0].trigger('click')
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
    await wrapper.findAll('.el-table__row')[0].findAll('button')[0].trigger('click')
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
    await wrapper.findAll('.el-table__row')[0].findAll('button')[0].trigger('click')
    await flushPromises()
    const sw = wrapper.find('.el-dialog .el-table__row .el-switch')
    await sw.trigger('click')
    await flushPromises()
    expect(mocks.setAdminChannelStatus).toHaveBeenCalled()
    expect(wrapper.find('.el-dialog .el-table__row .el-switch').classes()).toContain('is-checked')
    expect(document.querySelector('.el-message')?.textContent ?? '').not.toContain('已停用')
  })
})
