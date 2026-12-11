import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import LostChannelsPanel from '@/components/nasub/LostChannelsPanel.vue'

/**
 * 失联渠道面板：守四条主线——首拉口径（无来源过滤 + 分类选项缓存）、
 * 六类来源胶囊逐类点名（意图/站点现状分立两列，不一致就是这两列不相
 * 等）、现状列四态（未知/启用/手动停用/自动禁用 + 站点已删）、只读面
 * （无操作列、无开关）。
 */

const mocks = vi.hoisted(() => ({
  listChannelTypes: vi.fn(),
  listLostChannels: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listChannelTypes: mocks.listChannelTypes,
  listLostChannels: mocks.listLostChannels
}))

const row = (over: Record<string, unknown> = {}) => ({
  id: 1, supplyKeyId: 11, submitId: 'req-a', label: '批次一-20261209-120000-abcdef',
  ownerName: 'alpha', siteId: 1, siteName: '主站', state: 'created', groupName: 'vip',
  models: 3, modelNames: ['claude-opus-4-5'], split: 1, newapiChannelId: 101, channelName: 'c1',
  attempts: 0, lastError: '', updatedAt: 1765300000, wantStatus: 1, statusDirty: false,
  excluded: false, keysDirty: false, configDirty: false,
  cachedStatus: 1, cachedUsedQuota: 0, stateReadStatus: 'healthy', usedUsd: 0.01,
  remoteDeleted: false, channelType: 'anthropic', cachedUpdatedAt: 1765300000,
  lostSource: 'site_disabled', ...over
})

const pageOf = (rows: unknown[], count = rows.length) => ({ code: 200, data: { list: rows, count }})

async function mountPanel() {
  const wrapper = mount(LostChannelsPanel, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        // el-select 在 jsdom 下递归自更新（布局观察循环），筛选项断言不在
        // 本 spec 的射程内，stub 掉换稳定挂载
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
  mocks.listChannelTypes.mockResolvedValue({ code: 200, data: [
    { id: 1, value: 'anthropic', name: 'Anthropic', typeCode: 14, enabled: true },
    { id: 2, value: 'glm', name: 'GLM', typeCode: 0, enabled: false }
  ] })
  // 六类来源各一行（与后端 key_lost_test.go 的种子按同一把尺子对齐）
  mocks.listLostChannels.mockResolvedValue(pageOf([
    row({ id: 101, state: 'failed', attempts: 8, lastError: '站点拒绝', lostSource: 'push_failed' }),
    row({ id: 102, state: 'pending', attempts: 2, cachedStatus: 0, lostSource: 'push_retrying' }),
    row({ id: 103, remoteDeleted: true, cachedStatus: 0, lostSource: 'remote_deleted' }),
    row({ id: 104, statusDirty: true, lostSource: 'delivery_pending' }),
    row({ id: 105, cachedStatus: 2, lostSource: 'site_disabled' }),
    row({ id: 106, cachedStatus: 3, lostSource: 'site_disabled' }),
    row({ id: 107, wantStatus: 2, cachedStatus: 1, lostSource: 'still_enabled' })
  ]))
})

describe('LostChannelsPanel', () => {
  it('首拉不带来源过滤（空 = 全部），分类选项按启用目录拉取', async() => {
    await mountPanel()
    expect(mocks.listLostChannels).toHaveBeenCalledWith({
      source: undefined, siteName: undefined, channelType: undefined,
      label: undefined, channelName: undefined, owner: undefined,
      start: undefined, end: undefined,
      pageIndex: 1, pageSize: 10
    })
    expect(mocks.listChannelTypes).toHaveBeenCalled()
  })

  it('六类来源逐类点名：意图/现状分立两列，来源胶囊红黄按需人工/自愈', async() => {
    const wrapper = await mountPanel()
    const text = wrapper.find('.el-table').text()
    // 提交定位随行
    expect(text).toContain('alpha')
    expect(text).toContain('批次一-20261209-120000-abcdef')
    // 六类来源胶囊
    expect(text).toContain('推送失败')
    expect(text).toContain('推送重试中')
    expect(text).toContain('站点已删')
    expect(text).toContain('变更未送达')
    expect(text).toContain('站点把它关了')
    expect(text).toContain('停用未生效')
    // 意图列两态都在（107 行意图停用，其余启用）
    expect(text).toContain('启用')
    expect(text).toContain('停用')
    // 重试计数与失败原因随行
    expect(text).toContain('8')
    expect(text).toContain('站点拒绝')
  })

  it('站点现状列四态：未知/手动停用/自动禁用，站点已删点名', async() => {
    const wrapper = await mountPanel()
    const text = wrapper.find('.el-table').text()
    expect(text).toContain('未知') // 102 行重试中未建成回读过（cached=0）
    expect(text).toContain('手动停用') // 105 行 cached=2
    expect(text).toContain('自动禁用') // 106 行 cached=3
    // 站点已删点名优先于快照（103 行 remoteDeleted）
    expect(text).toContain('站点已删')
    // 分类列走启用目录的映射（value → name）
    expect(text).toContain('Anthropic')
  })

  it('只读面：无开关、无操作列', async() => {
    const wrapper = await mountPanel()
    expect(wrapper.findAll('.el-table__row .el-switch').length).toBe(0)
    expect(wrapper.findComponent({ name: 'ProTable' }).vm.$slots.actions).toBeUndefined()
  })

  it('空态即口径：没有失联渠道时明说「全部对齐」', async() => {
    mocks.listLostChannels.mockResolvedValue(pageOf([]))
    const wrapper = await mountPanel()
    expect(wrapper.find('.el-table').text()).toContain('没有失联渠道')
  })
})
