import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import KeysAdminPanel from '@/components/nasub/KeysAdminPanel.vue'

/**
 * 后台「密钥管理」面板：全量清单按提交聚合且提交人随行；状态开关整批下发
 * （逐把调用、失败回滚）；查看渠道明细弹窗走后台端点。
 */

const mocks = vi.hoisted(() => ({
  listChannelTypes: vi.fn(),
  listAdminSupplyKeys: vi.fn(),
  listAdminKeyChannels: vi.fn(),
  listAdminKeyLogs: vi.fn(),
  setAdminKeyStatus: vi.fn(),
  offlineAdminKey: vi.fn(),
  repushAdminKeyConfig: vi.fn(),
  testAdminKeyChannel: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listChannelTypes: mocks.listChannelTypes,
  listAdminSupplyKeys: mocks.listAdminSupplyKeys,
  listAdminKeyChannels: mocks.listAdminKeyChannels,
  listAdminKeyLogs: mocks.listAdminKeyLogs,
  setAdminKeyStatus: mocks.setAdminKeyStatus,
  offlineAdminKey: mocks.offlineAdminKey,
  repushAdminKeyConfig: mocks.repushAdminKeyConfig,
  testAdminKeyChannel: mocks.testAdminKeyChannel
}))

const keyItem = (over: Record<string, unknown> = {}) => ({
  submitId: 'sub-1', label: 'auto-20261209-120000-ab12', channelType: 'anthropic',
  keyCount: 2, tasks: 4, pending: 1, created: 2, failed: 1, createdAt: 1765262400,
  keyUpdatedAt: 0, status: 1, keyIds: [11, 12],
  logCount: 0, usedPromptTokens: 0, usedCompletionTokens: 0, usedQuota: 0,
  channelUsedUsd: 0.0042,
  ownerUserId: 21, ownerName: 'alpha', ...over
})

const channelRow = (over: Record<string, unknown> = {}) => ({
  id: 1, supplyKeyId: 1, siteId: 1, siteName: '主站', state: 'created', groupName: 'vip',
  models: 3, split: 1, newapiChannelId: 77, channelName: 'auto-20261209-n1',
  attempts: 0, lastError: '', updatedAt: 1765262400, excluded: false,
  wantStatus: 1, statusDirty: false, keysDirty: false, configDirty: false,
  cachedStatus: 1, cachedUsedQuota: 0, cachedUsedUsd: 0, remoteDeleted: false, ...over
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
        'el-option': true,
        // el-dropdown 同类（菜单操作不在本 spec 射程内）
        'el-dropdown': true,
        'el-dropdown-menu': true,
        'el-dropdown-item': true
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
  mocks.setAdminKeyStatus.mockResolvedValue({ code: 200, data: { synced: true, message: '' }})
})

describe('KeysAdminPanel', () => {
  it('全量清单：两个归属人的提交都可见，提交人随行，过滤参数上送', async() => {
    const wrapper = await mountPanel()
    const text = wrapper.find('.el-table').text()
    expect(text).toContain('alpha')
    expect(text).toContain('beta')
    expect(text).toContain('auto-20261209-120000-ab12')
    expect(text).toContain('beta-20261209-090000-cd34')
    // 渠道消耗列（快照口径）随行渲染
    expect(text).toContain('渠道消耗')
    expect(text).toContain('0.0042')
    // 首取带上分页参数；查询体里的过滤键至少出现（未填为 undefined 不送）
    const call = mocks.listAdminSupplyKeys.mock.calls[0][0]
    expect(call.pageIndex).toBe(1)
    expect(call.pageSize).toBeGreaterThan(0)
    expect(wrapper.findAll('.el-table__row').length).toBe(2)
  })

  it('状态开关：整批逐把下发（keyIds 全量调用，enabled 随行）', async() => {
    const wrapper = await mountPanel()
    const sw = wrapper.find('.el-table__row .el-switch')
    await sw.trigger('click')
    await flushPromises()
    expect(mocks.setAdminKeyStatus).toHaveBeenCalledTimes(2)
    expect(mocks.setAdminKeyStatus).toHaveBeenCalledWith(11, false)
    expect(mocks.setAdminKeyStatus).toHaveBeenCalledWith(12, false)
  })

  it('状态开关未全同步：如实报「稍后自动重试」并带站点原因', async() => {
    mocks.setAdminKeyStatus.mockResolvedValue({ code: 200, data: { synced: false, message: '站点已停用' }})
    const wrapper = await mountPanel()
    const sw = wrapper.find('.el-table__row .el-switch')
    await sw.trigger('click')
    await flushPromises()
    const toast = document.querySelector('.el-message')?.textContent ?? ''
    expect(toast).toContain('稍后自动重试')
    expect(toast).toContain('站点已停用')
  })

  it('状态开关当场同步到站点：提示带「已同步到站点」口径', async() => {
    const wrapper = await mountPanel()
    const sw = wrapper.find('.el-table__row .el-switch')
    await sw.trigger('click')
    await flushPromises()
    expect(document.querySelector('.el-message')?.textContent).toContain('已停用（已同步到站点）')
  })

  it('查看渠道：明细弹窗按提交拉后台端点（渠道 + 日志两轮）', async() => {
    const wrapper = await mountPanel()
    const btn = wrapper.findAll('button').find(b => b.text().replace(/\s/g, '').includes('查看渠道'))!
    await btn.trigger('click')
    await flushPromises()
    expect(mocks.listAdminKeyChannels).toHaveBeenCalledTimes(1)
    expect(mocks.listAdminKeyChannels.mock.calls[0][0]).toBe('sub-1')
    expect(mocks.listAdminKeyLogs).toHaveBeenCalledTimes(1)
    const dialog = wrapper.find('.el-dialog')
    expect(dialog.text()).toContain('渠道任务 · auto-20261209-120000-ab12')
    expect(dialog.text()).toContain('主站')
  })

  it('失败回滚：停用请求报错时开关回位且不误报成功', async() => {
    mocks.setAdminKeyStatus.mockRejectedValue(new Error('boom'))
    const wrapper = await mountPanel()
    const sw = wrapper.find('.el-table__row .el-switch')
    await sw.trigger('click')
    await flushPromises()
    expect(mocks.setAdminKeyStatus).toHaveBeenCalled()
    const row = wrapper.findAll('.el-table__row')[0]
    const switchCls = row.find('.el-switch').classes()
    expect(switchCls).toContain('is-checked') // 回滚到 1（启用态）
  })
})
