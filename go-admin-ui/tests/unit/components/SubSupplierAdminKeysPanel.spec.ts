import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import SubSupplierAdminKeysPanel from '@/components/nasub/SubSupplierAdminKeysPanel.vue'

/**
 * 后台「子供应商管理 · 密钥管理」弹窗面板：只看指定子供应商本人的提交
 * （后台端点 ownerId 精确锁定，无 include-children——子供应商不能再养子），
 * 搜索/重置都不许漂出这个范围。「测试连接」不弹窗：start 发起后台直测，
 * 轮询到 done 弹成败通知。
 */

const mocks = vi.hoisted(() => ({
  listChannelTypes: vi.fn(),
  listAdminSupplyKeys: vi.fn(),
  listAdminKeyChannels: vi.fn(),
  listAdminKeyLogs: vi.fn(),
  startAdminSubmitTest: vi.fn(),
  pollAdminSubmitTest: vi.fn(),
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
    const button = wrapper.findAll('button').find(b => b.text().includes('测试连接'))!
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    try {
      await button.trigger('click')
      await flushPromises()
      // start 直接发起并自动开窗：标题带标签、目标行先亮「测试中」骨架
      expect(mocks.startAdminSubmitTest).toHaveBeenCalledWith('sub-1')
      const dlg = wrapper.find('.el-dialog')
      expect(dlg.exists()).toBe(true)
      expect(dlg.text()).toContain('测试连接 · auto-20261209-120000-ab12')
      expect(dlg.text()).toContain('测试中')
      // 1s 一拍轮询：done 后成败与理由落弹窗
      await vi.advanceTimersByTimeAsync(2000)
      await flushPromises()
      expect(polls).toBe(2)
      const done = wrapper.find('.el-dialog').text()
      expect(done).toContain('正常')
    } finally {
      vi.useRealTimers()
    }
  })

  it('renders the fixed sub-supplier submissions (owner column absent)', async() => {
    const wrapper = await mountPanel()
    const text = wrapper.find('.el-table').text()
    expect(text).toContain('auto-20261209-120000-ab12')
    expect(text).toContain('anthropic')
    expect(wrapper.findAll('.el-table__row').length).toBe(1)
  })
})
