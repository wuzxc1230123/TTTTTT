import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import ChannelsAdminPanel from '@/components/nasub/ChannelsAdminPanel.vue'

/**
 * 渠道管理面板：守五条主线——首拉口径（空过滤 + 选项缓存：启用站点与
 * 启用分类）、全局行渲染（提交定位随行：label/submitId/ownerName + 状态
 * 与站点快照）、渠道测试（成功/失败两路）、不建成行不给测试按钮、行级
 * 启停（建成行给开关：下发意图 + 失败回滚 + 自动禁用快照点名）。
 */

const mocks = vi.hoisted(() => ({
  listChannelTypes: vi.fn(),
  listSites: vi.fn(),
  listAdminChannels: vi.fn(),
  testAdminKeyChannel: vi.fn(),
  setAdminChannelStatus: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listChannelTypes: mocks.listChannelTypes,
  listSites: mocks.listSites,
  listAdminChannels: mocks.listAdminChannels,
  testAdminKeyChannel: mocks.testAdminKeyChannel,
  setAdminChannelStatus: mocks.setAdminChannelStatus
}))

const row = (over: Record<string, unknown> = {}) => ({
  id: 1, supplyKeyId: 11, submitId: 'req-a', label: '批次一-20261209-120000-abcdef',
  ownerName: 'alpha', siteId: 1, siteName: '主站', state: 'created', groupName: 'vip',
  models: 3, split: 1, newapiChannelId: 101, channelName: 'c1', attempts: 0,
  lastError: '', updatedAt: 1765300000, wantStatus: 1, statusDirty: false,
  excluded: false, keysDirty: false, configDirty: false,
  cachedStatus: 1, cachedUsedQuota: 0, usedUsd: 0, remoteDeleted: false, ...over
})

/** count 可以超过 list 长度：让分页器相信还有下一页（翻页用例需要）。 */
const pageOf = (rows: unknown[], count = rows.length) => ({ code: 200, data: { list: rows, count }})

async function mountPanel() {
  const wrapper = mount(ChannelsAdminPanel, {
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
  // jsdom 没有 ResizeObserver（el-table 挂载时要观察容器）
  if (!('ResizeObserver' in globalThis)) {
    globalThis.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    }
  }
  // jsdom 也没有 matchMedia（ProTable 的窄屏换卡片判断要用）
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
  // 上一条用例的 ElMessage 还挂在 body 上（3 秒后才关），先清掉再挂载
  document.body.innerHTML = ''
  mocks.listChannelTypes.mockResolvedValue({ code: 200, data: [
    { id: 1, value: 'anthropic', name: 'Anthropic', typeCode: 14, enabled: true },
    { id: 2, value: 'glm', name: 'GLM', typeCode: 0, enabled: false }
  ] })
  mocks.listSites.mockResolvedValue({ code: 200, data: { list: [
    { id: 1, name: '主站', baseUrl: 'https://a.example.com', platform: 'newapi_token',
      enabled: true, credentialSet: true, updatedAt: 1765300000, updatedName: '', proxy: '' }
  ], count: 1 }})
  mocks.listAdminChannels.mockResolvedValue(pageOf([
    row(),
    row({ id: 2, submitId: 'req-b', label: '批次二-20261209-120100-ffffff', ownerName: 'beta',
      siteName: '备用站', state: 'failed', newapiChannelId: null, lastError: '站点拒绝',
      remoteDeleted: true, cachedStatus: 0 })
  ]))
  mocks.testAdminKeyChannel.mockResolvedValue({ code: 200, data: { ok: true, msg: '', seconds: 1.2 }})
  mocks.setAdminChannelStatus.mockResolvedValue({ code: 200, data: { synced: true, message: '' }})
})

describe('ChannelsAdminPanel', () => {
  it('首拉带空过滤与分页，站点/分类选项按启用目录拉取', async() => {
    await mountPanel()
    expect(mocks.listAdminChannels).toHaveBeenCalledWith({
      state: undefined, siteId: undefined, channelType: undefined, label: undefined,
      pageIndex: 1, pageSize: 10
    })
    expect(mocks.listSites).toHaveBeenCalledWith({ status: 'enabled', pageIndex: 1, pageSize: 100 })
    expect(mocks.listChannelTypes).toHaveBeenCalled()
  })

  it('全局行渲染：提交定位随行（submitId · ownerName）+ 状态与错误点名', async() => {
    const wrapper = await mountPanel()
    const text = wrapper.find('.el-table').text()
    // 提交列两行各带幂等键与提交人
    expect(text).toContain('req-a')
    expect(text).toContain('alpha')
    expect(text).toContain('req-b')
    expect(text).toContain('beta')
    // 状态标签与失败错误红色点名、已建成行带站点渠道号
    expect(text).toContain('已建成')
    expect(text).toContain('失败')
    expect(text).toContain('站点拒绝')
    expect(text).toContain('#101')
    // 消耗列（快照口径）：建成行带美元读数，未建成行占位
    expect(text).toContain('消耗')
    expect(text).toContain('$0.00000')
  })

  it('行内渠道测试：走测试端点并按结果反馈', async() => {
    const wrapper = await mountPanel()
    const testBtn = wrapper.find('.pro-table__actions-row')
      .findAll('button').find(b => b.text().includes('测试'))
    expect(testBtn).toBeTruthy()
    await testBtn!.trigger('click')
    await flushPromises()
    expect(mocks.testAdminKeyChannel).toHaveBeenCalledWith(1)
    expect(document.querySelector('.el-message')?.textContent).toContain('测试通过')
  })

  it('测试失败是结果不是错误：warning 带站点答复', async() => {
    mocks.testAdminKeyChannel.mockResolvedValueOnce({ code: 200, data: { ok: false, msg: '余额不足', seconds: 0.4 }})
    const wrapper = await mountPanel()
    const testBtn = wrapper.find('.pro-table__actions-row')
      .findAll('button').find(b => b.text().includes('测试'))
    await testBtn!.trigger('click')
    await flushPromises()
    expect(document.querySelector('.el-message')?.textContent).toContain('余额不足')
  })

  it('未建成或站点已删的行不给测试按钮', async() => {
    const wrapper = await mountPanel()
    // 两行只有一行有动作按钮（第二行 newapiChannelId=null 且 remoteDeleted）
    const testBtns = wrapper.find('.pro-table__actions-row').findAll('button')
      .filter(b => b.text().includes('测试'))
    expect(testBtns.length).toBe(1)
  })

  it('行级启停：只有建成且站点还在的行给开关（未建成/站点已删仍读标签）', async() => {
    const wrapper = await mountPanel()
    // 两行里只有第一行（created + newapiChannelId + 未删）有开关
    const switches = wrapper.findAll('.el-table__row .el-switch')
    expect(switches.length).toBe(1)
    // 第二行 remoteDeleted 仍点名「站点已删」，不换开关
    expect(wrapper.find('.el-table').text()).toContain('站点已删')
  })

  it('行级启停：点击开关下发意图（id + enabled），当场同步到站点并刷新清单', async() => {
    const wrapper = await mountPanel()
    const sw = wrapper.find('.el-table__row .el-switch')
    await sw.trigger('click')
    await flushPromises()
    expect(mocks.setAdminChannelStatus).toHaveBeenCalledWith(1, false)
    expect(document.querySelector('.el-message')?.textContent).toContain('已停用（已同步到站点）')
    // 成功后重拉清单（意图与站点快照对齐，摘除标等跟上来）
    expect(mocks.listAdminChannels.mock.calls.length).toBeGreaterThan(1)
  })

  it('行级启停未同步到：意图已保存，如实报稍后自动重试并带原因', async() => {
    mocks.setAdminChannelStatus.mockResolvedValueOnce({
      code: 200, data: { synced: false, message: '站点繁忙（限流/熔断），稍后自动同步' }
    })
    const wrapper = await mountPanel()
    const sw = wrapper.find('.el-table__row .el-switch')
    await sw.trigger('click')
    await flushPromises()
    expect(mocks.setAdminChannelStatus).toHaveBeenCalledWith(1, false)
    const toast = document.querySelector('.el-message')?.textContent ?? ''
    expect(toast).toContain('稍后自动重试')
    expect(toast).toContain('站点繁忙')
  })

  it('行级启停失败回滚：开关回到原位且不误报成功', async() => {
    mocks.setAdminChannelStatus.mockRejectedValue(new Error('boom'))
    const wrapper = await mountPanel()
    const sw = wrapper.find('.el-table__row .el-switch')
    await sw.trigger('click')
    await flushPromises()
    expect(mocks.setAdminChannelStatus).toHaveBeenCalled()
    const switchCls = wrapper.find('.el-table__row .el-switch').classes()
    expect(switchCls).toContain('is-checked') // 回滚到 1（启用态）
    expect(document.querySelector('.el-message')?.textContent ?? '').not.toContain('已停用')
  })

  it('开关跟站点走：快照停用（他处禁用/自动禁用）灭灯，拨回即下发启用', async() => {
    mocks.listAdminChannels.mockResolvedValueOnce(pageOf([
      row({ cachedStatus: 2 })
    ]))
    const wrapper = await mountPanel()
    const firstRow = wrapper.find('.el-table__row')
    // 站点现状 2（手动停用）→ 开关灭灯（意图列还是 1，定时回读刷的快照说了算）
    const switchCls = firstRow.find('.el-switch').classes()
    expect(switchCls).not.toContain('is-checked')
    await firstRow.find('.el-switch').trigger('click')
    await flushPromises()
    expect(mocks.setAdminChannelStatus).toHaveBeenCalledWith(1, true)
  })

  it('摘出的行开关灭灯：本钥不在站点钥串里（聚批逐钥停用）', async() => {
    mocks.listAdminChannels.mockResolvedValueOnce(pageOf([
      row({ excluded: true, wantStatus: 2 })
    ]))
    const wrapper = await mountPanel()
    const firstRow = wrapper.find('.el-table__row')
    expect(firstRow.find('.el-switch').classes()).not.toContain('is-checked')
  })

  it('脏标还在的行点名「同步中」，站点跟上后点名消失', async() => {
    mocks.listAdminChannels.mockResolvedValueOnce(pageOf([
      row({ statusDirty: true })
    ]))
    const wrapper = await mountPanel()
    const firstRow = wrapper.find('.el-table__row')
    expect(firstRow.find('.el-switch').exists()).toBe(true)
    expect(firstRow.find('.site-pending').text()).toContain('同步中')
  })

  it('自动禁用快照与开关并存：异常点名看得到，拨回开关就是处置', async() => {
    mocks.listAdminChannels.mockResolvedValueOnce(pageOf([
      row({ cachedStatus: 3 })
    ]))
    const wrapper = await mountPanel()
    const firstRow = wrapper.find('.el-table__row')
    expect(firstRow.find('.el-switch').exists()).toBe(true)
    expect(firstRow.find('.site-anomaly').text()).toContain('自动禁用')
  })
})
