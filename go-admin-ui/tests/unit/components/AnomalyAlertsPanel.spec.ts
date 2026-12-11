import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import AnomalyAlertsPanel from '@/components/nasub/AnomalyAlertsPanel.vue'

/**
 * 渠道预警面板：守四条主线——首拉缺省只看活跃（status=open）、六档类型
 * 胶囊与快照列随行（渠道名/站点/标签/供应商/次数）、站点级行与现场证据
 * tooltip、只读面。台账历史价值在「已平息」切换，缺省视图只认活跃行。
 */

const mocks = vi.hoisted(() => ({
  listAnomalies: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listAnomalies: mocks.listAnomalies
}))

const row = (over: Record<string, unknown> = {}) => ({
  id: 1, kind: 'remote_deleted', category: 'lifecycle', rowId: 101, supplyKeyId: 11,
  siteId: 1, siteName: '主站', channelName: 'c1', label: '批次一-20261209-120000-abcdef',
  channelType: 'anthropic', ownerName: 'alpha', newapiChannelId: 900,
  detail: '{"state":"created","wantStatus":1,"cachedStatus":0,"attempts":0,"lastError":""}',
  occurrences: 2, firstSeenAt: 1765200000, lastSeenAt: 1765300000, resolvedAt: 0, resolved: false,
  ...over
})

const pageOf = (rows: unknown[], count = rows.length) => ({ code: 200, data: { list: rows, count }})

async function mountPanel() {
  const wrapper = mount(AnomalyAlertsPanel, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        // el-select 在 jsdom 下递归自更新（布局观察循环），筛选项断言不在
        // 本 spec 的射程内，stub 掉换稳定挂载；el-tooltip 的 stub 不渲染
        // 默认插槽（VTU 已知行为），给透传模板保住类型胶囊的渲染
        'el-select': true,
        'el-option': true,
        'el-option-group': true,
        'el-tooltip': { template: '<span><slot /></span>' }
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
  // 六档各一行（status=open 的服务端契约 = 只回活跃行，mock 照此办理：
  // 缺省视图的「已平息不出现在这里」由服务端过滤保证，不是前端职责）
  mocks.listAnomalies.mockResolvedValue(pageOf([
    row({ id: 1, kind: 'remote_deleted', category: 'lifecycle' }),
    row({ id: 2, kind: 'auto_disabled', category: 'lifecycle', channelName: 'c2' }),
    row({ id: 3, kind: 'still_enabled', category: 'lifecycle', channelName: 'c3', occurrences: 5 }),
    row({ id: 4, kind: 'push_stuck', category: 'push', channelName: 'c4',
      detail: '{"state":"failed","wantStatus":1,"cachedStatus":1,"attempts":8,"lastError":"站点拒绝"}' }),
    row({ id: 5, kind: 'delivery_stuck', category: 'push', channelName: 'c5' }),
    row({ id: 6, kind: 'site_read_error', category: 'site', rowId: 0, channelName: '', label: '' })
  ]))
})

describe('AnomalyAlertsPanel', () => {
  it('首拉缺省只看活跃（status=open），时间与过滤面全空', async() => {
    await mountPanel()
    expect(mocks.listAnomalies).toHaveBeenCalledWith({
      status: 'open', category: undefined, kind: undefined,
      owner: undefined, label: undefined,
      start: undefined, end: undefined,
      pageIndex: 1, pageSize: 10
    })
  })

  it('快照列随行：类型胶囊、定位列、次数与活跃标签', async() => {
    const wrapper = await mountPanel()
    const text = wrapper.find('.el-table').text()
    expect(text).toContain('站点已删除')
    expect(text).toContain('自动禁用')
    expect(text).toContain('停用未生效')
    expect(text).toContain('推送未收口')
    expect(text).toContain('变更未送达')
    expect(text).toContain('站点回读异常')
    expect(text).toContain('主站')
    expect(text).toContain('alpha')
    expect(text).toContain('× 5')
    expect(text).toContain('活跃')
    expect(text).not.toContain('已平息')
  })

  it('已平息行渲染 info 标签（status=resolved 的服务端回包）', async() => {
    mocks.listAnomalies.mockResolvedValue(pageOf([
      row({ id: 9, kind: 'push_stuck', category: 'push', channelName: 'c9', resolved: true, resolvedAt: 1765400000 })
    ]))
    const wrapper = await mountPanel()
    expect(wrapper.find('.el-table').text()).toContain('已平息')
  })

  it('站点级行（row_id=0）渠道名退「站点级」占位', async() => {
    const wrapper = await mountPanel()
    expect(wrapper.find('.el-table').text()).toContain('站点级')
  })

  it('空态即口径：没有活跃预警时明说一切正常', async() => {
    mocks.listAnomalies.mockResolvedValue(pageOf([]))
    const wrapper = await mountPanel()
    expect(wrapper.find('.el-table').text()).toContain('没有活跃预警')
  })
})
