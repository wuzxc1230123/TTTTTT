import ChannelModelTestDialog from '@/components/nasub/ChannelModelTestDialog.vue'
import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import SubSupplierAdminKeysPanel from '@/components/nasub/SubSupplierAdminKeysPanel.vue'

/**
 * 后台「子供应商管理 · 密钥管理」弹窗面板：只看指定子供应商本人的提交
 * （后台端点 ownerId 精确锁定，无 include-children——子供应商不能再养子），
 * 搜索/重置都不许漂出这个范围。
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
  ownerUserId: 42, ownerName: 'sub', ...over
})

async function mountPanel() {
  const wrapper = mount(SubSupplierAdminKeysPanel, {
    props: { ownerId: 42 },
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

describe('SubSupplierAdminKeysPanel', () => {
  it('keeps the selected sub-supplier fixed when searching and resetting', async() => {
    const wrapper = await mountPanel()
    const first = mocks.listAdminSupplyKeys.mock.lastCall?.[0]
    expect(first.ownerId).toBe(42)
    // 无归属人筛选（可见集就是这一人），无 include-children
    expect(first.owner).toBeUndefined()
    expect(first.includeChildren).toBeUndefined()
    const search = wrapper.find('form.pro-table__search')
    await search.find('input').setValue('needle')
    await search.trigger('submit')
    await flushPromises()
    expect(mocks.listAdminSupplyKeys.mock.lastCall?.[0]).toMatchObject({ ownerId: 42, label: 'needle' })
    await search.findAll('button').find(b => b.text().includes('重置'))!.trigger('click')
    await flushPromises()
    expect(mocks.listAdminSupplyKeys.mock.lastCall?.[0]).toMatchObject({ ownerId: 42, label: undefined })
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

  it('renders the fixed sub-supplier submissions (owner column absent)', async() => {
    const wrapper = await mountPanel()
    const text = wrapper.find('.el-table').text()
    expect(text).toContain('auto-20261209-120000-ab12')
    expect(text).toContain('anthropic')
    expect(wrapper.findAll('.el-table__row').length).toBe(1)
  })
})
