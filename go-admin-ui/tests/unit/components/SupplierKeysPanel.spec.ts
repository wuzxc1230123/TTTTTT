import ChannelModelTestDialog from '@/components/nasub/ChannelModelTestDialog.vue'
import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import SupplierKeysPanel from '@/components/nasub/SupplierKeysPanel.vue'

/**
 * 后台「供应商管理 · 密钥管理」弹窗面板：指定供应商名下全家的提交（后
 * 台端点 ownerId + includeChildren 固定开），归属人可筛——搜索/重置都不
 * 许漂出这个范围。
 */

const mocks = vi.hoisted(() => ({
  listChannelTypes: vi.fn(),
  listAdminSupplyKeys: vi.fn(),
  listAdminKeyChannels: vi.fn(),
  listAdminKeyLogs: vi.fn(),
  testAdminKeyChannel: vi.fn(),
  setAdminChannelStatus: vi.fn(),
  setAdminKeyStatus: vi.fn()
}))

vi.mock('@/api/nasub', () => ({ ...mocks }))

const keyItem = (over: Record<string, unknown> = {}) => ({
  submitId: 'sub-1', label: 'auto-20261209-120000-ab12', channelType: 'anthropic',
  keyCount: 2, tasks: 4, pending: 1, created: 2, failed: 1,
  createdAt: 1765262400, keyUpdatedAt: 0, updatedAt: 1765272400, status: 1, keyIds: [11, 12],
  channelUsedUsd: 0.0042,
  ownerUserId: 21, ownerName: 'alpha', ...over
})

async function mountPanel() {
  const wrapper = mount(SupplierKeysPanel, {
    props: { ownerId: 7 },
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
    code: 200, data: { list: [keyItem()], count: 1 }
  })
})

describe('SupplierKeysPanel', () => {
  it('searches within the fixed supplier family and preserves scope on reset', async() => {
    const wrapper = await mountPanel()
    expect(mocks.listAdminSupplyKeys.mock.lastCall?.[0]).toMatchObject({ ownerId: 7, includeChildren: true })
    const search = wrapper.find('form.pro-table__search')
    await search.find('input').setValue('child')
    await search.trigger('submit')
    await flushPromises()
    expect(mocks.listAdminSupplyKeys.mock.lastCall?.[0]).toMatchObject({ ownerId: 7, includeChildren: true, label: 'child' })
    await search.findAll('button').find(b => b.text().includes('重置'))!.trigger('click')
    await flushPromises()
    expect(mocks.listAdminSupplyKeys.mock.lastCall?.[0]).toMatchObject({ ownerId: 7, includeChildren: true, label: undefined })
  })

  it('opens model connection tests for the submission', async() => {
    mocks.listAdminKeyChannels.mockResolvedValue({ data: { list: [{ id: 31, siteName: 'site', modelNames: ['model-a'] }] }})
    const wrapper = await mountPanel()
    const button = wrapper.findAll('button').find(b => b.text().includes('测试连接'))!
    await button.trigger('click')
    await flushPromises()
    expect(mocks.listAdminKeyChannels).toHaveBeenCalledWith('sub-1', { state: 'created', pageIndex: 1, pageSize: 200 })
    const dialog = wrapper.findComponent(ChannelModelTestDialog)
    expect(dialog.props('visible')).toBe(true)
    expect(dialog.props('models')).toEqual(['model-a'])
  })

  it('renders the family submissions (owner column absent)', async() => {
    const wrapper = await mountPanel()
    const text = wrapper.find('.el-table').text()
    expect(text).toContain('auto-20261209-120000-ab12')
    expect(text).toContain('anthropic')
    expect(wrapper.findAll('.el-table__row').length).toBe(1)
  })
})
