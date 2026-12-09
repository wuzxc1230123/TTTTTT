import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import SitePanel from '@/components/nasub/SitePanel.vue'

/**
 * 站点管理面板：守五条主线——首拉口径（状态过滤默认「启用」）、添加
 * （token 型凭据上送 / login 型两字段上送）、启停（失败回滚开关）、
 * 测试连接、编辑（凭据留空不上送 = 保持原值）。
 */

const mocks = vi.hoisted(() => ({
  listSites: vi.fn(),
  addSite: vi.fn(),
  updateSite: vi.fn(),
  setSiteStatus: vi.fn(),
  testSite: vi.fn(),
  listSitePushRules: vi.fn(),
  addSitePushRule: vi.fn(),
  updateSitePushRule: vi.fn(),
  setSitePushRuleStatus: vi.fn(),
  listSiteGroups: vi.fn(),
  listSiteModels: vi.fn(),
  listChannelTypes: vi.fn(),
  listModelConfigs: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listSites: mocks.listSites,
  addSite: mocks.addSite,
  updateSite: mocks.updateSite,
  setSiteStatus: mocks.setSiteStatus,
  testSite: mocks.testSite,
  listSitePushRules: mocks.listSitePushRules,
  addSitePushRule: mocks.addSitePushRule,
  updateSitePushRule: mocks.updateSitePushRule,
  setSitePushRuleStatus: mocks.setSitePushRuleStatus,
  listSiteGroups: mocks.listSiteGroups,
  listSiteModels: mocks.listSiteModels,
  listChannelTypes: mocks.listChannelTypes,
  listModelConfigs: mocks.listModelConfigs
}))

const row = (over: Partial<{ id: number; name: string; platform: string; enabled: boolean; proxy: string }> = {}) => ({
  id: 1, name: '主站', baseUrl: 'https://a.example.com', platform: 'newapi_token',
  proxy: '',
  enabled: true, credentialSet: true, updatedAt: 1765300000, updatedName: '张三', ...over
})

/** count 可以超过 list 长度：让分页器相信还有下一页（翻页用例需要）。 */
const pageOf = (rows: unknown[], count = rows.length) => ({ code: 200, data: { list: rows, count }})

async function mountPanel() {
  const wrapper = mount(SitePanel, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        // el-select 在 jsdom 下递归自更新（布局观察循环），状态过滤又不
        // 在本 spec 的射程内，stub 掉换稳定挂载
        'el-select': true,
        'el-option': true
      }
    }
  })
  await flushPromises()
  return wrapper
}

const buttonByText = (wrapper: ReturnType<typeof mount>, text: string) =>
  wrapper.findAll('button').find(b => b.text().includes(text))!

const dialogInput = (wrapper: ReturnType<typeof mount>, index: number) =>
  wrapper.findAll('.el-dialog .el-input__inner')[index]

beforeAll(() => {
  // jsdom 没有 ResizeObserver（el-table/el-dialog 挂载时要观察容器）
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
  mocks.listSites.mockResolvedValue(pageOf([row(), row({ id: 2, name: '登录站', platform: 'newapi_login',
    proxy: '', enabled: false })], 25))
  mocks.addSite.mockResolvedValue({ code: 200, data: row() })
  mocks.updateSite.mockResolvedValue({ code: 200, data: null })
  mocks.setSiteStatus.mockResolvedValue({ code: 200, data: null })
  mocks.testSite.mockResolvedValue({ code: 200, data: null })
  mocks.listSitePushRules.mockResolvedValue({ code: 200, data: { list: [] }})
  mocks.listSiteGroups.mockResolvedValue({ code: 200, data: { groups: ['default'] }})
  mocks.listSiteModels.mockResolvedValue({ code: 200, data: { models: [] }})
  mocks.listChannelTypes.mockResolvedValue({ code: 200, data: [] })
  mocks.addSitePushRule.mockResolvedValue({ code: 200, data: null })
  mocks.updateSitePushRule.mockResolvedValue({ code: 200, data: null })
  mocks.setSitePushRuleStatus.mockResolvedValue({ code: 200, data: null })
})

describe('SitePanel', () => {
  it('首拉带默认口径：状态过滤 enabled（进页面先看在推送的站点）', async() => {
    await mountPanel()
    expect(mocks.listSites).toHaveBeenCalledWith({
      name: undefined, status: 'enabled', pageIndex: 1, pageSize: 10
    })
  })

  it('添加 token 型站点：名称/地址/令牌上送，地址去尾斜杠', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '添加站点').trigger('click')
    await dialogInput(wrapper, 0).setValue(' 新站 ')
    await dialogInput(wrapper, 1).setValue('https://b.example.com/')
    await dialogInput(wrapper, 2).setValue('sk-token-1')
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()

    expect(mocks.addSite).toHaveBeenCalledWith({
      name: '新站', baseUrl: 'https://b.example.com', platform: 'newapi_token',
      proxy: '', token: 'sk-token-1'
    })
    expect(document.querySelector('.el-message')?.textContent).toContain('已保存')
  })

  it('添加 login 型站点：账号密码两字段上送（密码可含任意字符）', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '添加站点').trigger('click')
    await dialogInput(wrapper, 0).setValue('登录站')
    await dialogInput(wrapper, 1).setValue('https://c.example.com')
    // 平台类型切到账号密码：点第二个 radio button
    const radios = wrapper.findAll('.el-dialog .el-radio-button')
    await radios[1].find('input').setValue('newapi_login')
    await flushPromises()
    const inputs = wrapper.findAll('.el-dialog .el-input__inner')
    await inputs[2].setValue('admin')
    await inputs[3].setValue('p@ss:word')
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()

    expect(mocks.addSite).toHaveBeenCalledWith({
      name: '登录站', baseUrl: 'https://c.example.com', platform: 'newapi_login',
      proxy: '',
      username: 'admin', password: 'p@ss:word'
    })
  })

  it('添加必填校验：空表单不发请求', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '添加站点').trigger('click')
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()

    expect(mocks.addSite).not.toHaveBeenCalled()
  })

  it('行内停用：status 端点收 enabled=false；失败回滚开关', async() => {
    const wrapper = await mountPanel()

    // 第一行 enabled=true：点开关 → setSiteStatus(1, false)
    const switches = wrapper.findAll('.el-switch input')
    await switches[0].setValue(false)
    await flushPromises()
    expect(mocks.setSiteStatus).toHaveBeenCalledWith(1, false)

    // 失败路径：第二行（enabled=false）启用失败，开关回滚为 false
    mocks.setSiteStatus.mockRejectedValueOnce(new Error('site disabled elsewhere'))
    await switches[1].setValue(true)
    await flushPromises()
    expect(mocks.setSiteStatus).toHaveBeenCalledWith(2, true)
  })

  it('测试连接：行级按钮走 test 端点', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '测试连接').trigger('click')
    await flushPromises()
    expect(mocks.testSite).toHaveBeenCalledWith(1)
    expect(document.querySelector('.el-message')?.textContent).toContain('连接成功')
  })

  it('编辑 token 型站点：凭据留空不上送（保持原值）', async() => {
    const wrapper = await mountPanel()

    // 行内两个动作不折叠（少于三个永不收进「更多」）；ghost 里也有同款
    // 克隆，取可见行（actions-row）里的那个
    const editBtn = wrapper.find('.pro-table__actions-row')
      .findAll('button').find(b => b.text().includes('修改'))
    expect(editBtn).toBeTruthy()
    await editBtn!.trigger('click')
    await flushPromises()

    // 平台类型锁定：radio 组整组禁用，类型不随编辑切换
    for (const radio of wrapper.findAll('.el-dialog .el-radio-button')) {
      expect(radio.find('input').attributes('disabled')).toBeDefined()
    }

    await dialogInput(wrapper, 0).setValue('主站-新')
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()

    expect(mocks.updateSite).toHaveBeenCalledWith(1, {
      name: '主站-新', baseUrl: 'https://a.example.com', platform: 'newapi_token', proxy: ''
    })
    // 上送体里没有 token 键 = 保持原值
    const sent = mocks.updateSite.mock.calls[0][1] as Record<string, unknown>
    expect('token' in sent).toBe(false)
  })

  it('添加站点：平台类型可选（未锁定）', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '添加站点').trigger('click')
    await flushPromises()
    for (const radio of wrapper.findAll('.el-dialog .el-radio-button')) {
      expect(radio.find('input').attributes('disabled')).toBeUndefined()
    }
  })

  it('行内「推送规则」打开规则弹窗并首拉规则与分组', async() => {
    const wrapper = await mountPanel()

    // 三个动作在 jsdom 零宽测量下全部行内（avail=0 提前返回，split=-2）
    const rulesBtn = wrapper.find('.pro-table__actions-row')
      .findAll('button').find(b => b.text().includes('推送规则'))
    expect(rulesBtn).toBeTruthy()
    await rulesBtn!.trigger('click')
    await flushPromises()

    // 弹窗以当前行打开并首拉规则与分组缓存
    expect(mocks.listSitePushRules).toHaveBeenCalledWith(1)
    expect(mocks.listSiteGroups).toHaveBeenCalledWith(1)
    const dialogText = wrapper.findAll('.el-dialog').map(d => d.text()).join()
    expect(dialogText).toContain('推送规则 · 主站')
  })
})
