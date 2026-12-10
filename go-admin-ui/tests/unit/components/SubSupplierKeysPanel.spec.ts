import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import SubSupplierKeysPanel from '@/components/nasub/SubSupplierKeysPanel.vue'

/**
 * 工作台「子供应商 · 密钥管理」弹窗面板：家族模式的窄视角——只看指定子
 * 供应商一人的提交（family=true + owner=子供应商 id；服务端可见集写死在
 * 调用者家族内），搜索/重置都不许漂出这个范围。
 */

const mocks = vi.hoisted(() => ({
  listSupplyKeyOptions: vi.fn(),
  listSupplyKeys: vi.fn(),
  setKeyStatus: vi.fn()
}))

vi.mock('@/api/nasub', () => ({ ...mocks }))

const pageOf = (rows: unknown[], count = rows.length) => ({ code: 200, data: { list: rows, count }})

const row = (over: Record<string, unknown> = {}) => ({
  submitId: 's1', label: 'batch-one', channelType: 'openai', keyCount: 1, tasks: 1,
  pending: 0, created: 1, failed: 0, status: 1, keyIds: [11], createdAt: 1765300000,
  ...over
})

async function mountPanel() {
  const wrapper = mount(SubSupplierKeysPanel, {
    props: { supplierId: 42 },
    global: {
      plugins: [ElementPlus],
      stubs: { teleport: true, 'el-select': true, 'el-option': true }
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
  mocks.listSupplyKeyOptions.mockResolvedValue({ code: 200, data: [] })
  mocks.listSupplyKeys.mockResolvedValue(pageOf([row()]))
})

describe('SubSupplierKeysPanel', () => {
  it('keeps the selected sub-supplier scope on search', async() => {
    const wrapper = await mountPanel()
    // 家族口径上送：family=true + owner 锁定子供应商 id
    expect(mocks.listSupplyKeys.mock.calls[0][0]).toMatchObject({ owner: 42, family: true })
    const search = wrapper.find('form.pro-table__search')
    await search.find('input').setValue('needle')
    await search.trigger('submit')
    await flushPromises()
    expect(mocks.listSupplyKeys.mock.lastCall?.[0]).toMatchObject({ owner: 42, family: true, label: 'needle' })
    await search.findAll('button').find(b => b.text().includes('重置'))!.trigger('click')
    await flushPromises()
    expect(mocks.listSupplyKeys.mock.lastCall?.[0]).toMatchObject({ owner: 42, family: true, label: undefined })
  })

  it('renders submissions of the fixed sub-supplier and toggles status', async() => {
    mocks.listSupplyKeys.mockResolvedValue(pageOf([{ ...row(), label: 'child-batch' }]))
    mocks.setKeyStatus.mockResolvedValue({ data: { synced: true }})
    const wrapper = await mountPanel()
    expect(wrapper.text()).toContain('child-batch')
    await wrapper.find('.el-switch').trigger('click')
    await flushPromises()
    expect(mocks.setKeyStatus).toHaveBeenCalledWith(11, false)
  })
})
