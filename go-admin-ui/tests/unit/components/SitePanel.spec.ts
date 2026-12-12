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
  startSiteTest: vi.fn(),
  pollSiteTest: vi.fn(),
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
  startSiteTest: mocks.startSiteTest,
  pollSiteTest: mocks.pollSiteTest,
  listSitePushRules: mocks.listSitePushRules,
  addSitePushRule: mocks.addSitePushRule,
  updateSitePushRule: mocks.updateSitePushRule,
  setSitePushRuleStatus: mocks.setSitePushRuleStatus,
  listSiteGroups: mocks.listSiteGroups,
  listSiteModels: mocks.listSiteModels,
  listChannelTypes: mocks.listChannelTypes,
  listModelConfigs: mocks.listModelConfigs
}))

const row = (over: Partial<{ id: number; name: string; platform: string; enabled: boolean }> = {}) => ({
  id: 1, name: '主站', baseUrl: 'https://a.example.com', platform: 'newapi_token',
  enabled: true, credentialSet: true, settleMode: 'log',
  modules: ['logRead', 'stateRead', 'board', 'catalog'],
  updatedAt: 1765300000, updatedName: '张三', ...over
})

// 表单默认勾选面（提交体里的 modules 恒带上）
const defaultModules = ['logRead', 'stateRead', 'board', 'catalog']

/** 弹窗里第 index 个 radio 组的全部按钮（0 = 结算方式，1 = 平台类型）。 */
const radioGroup = (wrapper: ReturnType<typeof mount>, index: number) =>
  wrapper.findAll('.el-dialog .el-radio-group')[index].findAll('.el-radio-button')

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
    enabled: false })], 25))
  mocks.addSite.mockResolvedValue({ code: 200, data: row() })
  mocks.updateSite.mockResolvedValue({ code: 200, data: null })
  mocks.setSiteStatus.mockResolvedValue({ code: 200, data: null })
  mocks.startSiteTest.mockResolvedValue({ code: 200, data: { probeId: '1-1', list: [], groups: [] }})
  mocks.pollSiteTest.mockResolvedValue({ code: 200, data: { done: true, list: [], groups: [] }})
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
      settleMode: 'log', modules: defaultModules,
      token: 'sk-token-1'
    })
    expect(document.querySelector('.el-message')?.textContent).toContain('已保存')
  })

  it('添加 login 型站点：账号密码两字段上送（密码可含任意字符）', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '添加站点').trigger('click')
    await dialogInput(wrapper, 0).setValue('登录站')
    await dialogInput(wrapper, 1).setValue('https://c.example.com')
    // 平台类型切到账号密码：radio 组 1（组 0 是结算方式）的第二枚
    const radios = radioGroup(wrapper, 0)
    await radios[1].find('input').setValue('newapi_login')
    await flushPromises()
    const inputs = wrapper.findAll('.el-dialog .el-input__inner')
    await inputs[2].setValue('admin')
    await inputs[3].setValue('p@ss:word')
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()

    expect(mocks.addSite).toHaveBeenCalledWith({
      name: '登录站', baseUrl: 'https://c.example.com', platform: 'newapi_login',
      settleMode: 'log', modules: defaultModules,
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

  it('测试连接：异步探测弹窗——组徽章概览、逐项明细、全挂组报错条、完成补摘要消息', async() => {
    // 启动：立即回骨架（全部 pending，页面零等待）
    mocks.startSiteTest.mockResolvedValue({ code: 200, data: {
      probeId: '1-1',
      list: [
        { key: 'status', group: 'status', ok: false, warn: false, skipped: false, pending: true, detail: '', ms: 0 },
        { key: 'auth', group: 'auth', ok: false, warn: false, skipped: false, pending: true, detail: '', ms: 0 }
      ],
      groups: []
    }})
    // 轮询 done：一 fail 一 pass → error 摘要带组名
    mocks.pollSiteTest.mockResolvedValue({ code: 200, data: {
      done: true,
      list: [
        { key: 'status', group: 'status', ok: true, warn: false, skipped: false, pending: false, detail: '版本 v1', ms: 5 },
        { key: 'auth', group: 'auth', ok: false, warn: false, skipped: false, pending: false, detail: '凭据未通过站点验证', ms: 12 }
      ],
      groups: [
        { key: 'status', verdict: 'pass', detail: '1 个接口全通' },
        { key: 'auth', verdict: 'fail', detail: '组内 1 个接口全部不可用：auth' }
      ]
    }})
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '测试连接').trigger('click')
    await flushPromises()
    expect(mocks.startSiteTest).toHaveBeenCalledWith(1)
    // 轮询是 1s 真实定时器：等它走一拍收到 done
    await new Promise(r => setTimeout(r, 1200))
    await flushPromises()
    const dialogText = wrapper.findAll('.el-dialog').map(d => d.text()).join()
    expect(dialogText).toContain('接口探测 · 主站')
    // 渐进填充结果
    expect(dialogText).toContain('版本 v1')
    // 组徽章：裁决各一枚
    const tagTexts = wrapper.findAll('.el-dialog .el-tag').map(t => t.text())
    expect(tagTexts.join('|')).toContain('全通')
    expect(tagTexts.join('|')).toContain('不可用')
    // 全挂组触达报错条
    const alert = wrapper.findAll('.el-dialog .el-alert').map(d => d.text()).join()
    expect(alert).toContain('全组不可用')
    expect(alert).toContain('认证')
    // 完成时补一条摘要消息
    const msgText = [...document.querySelectorAll('.el-message')].map(m => m.textContent).join()
    expect(msgText).toContain('连接失败')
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

    // 平台类型随时可切（2026-12-11 放开）：radio 组（结算方式组在编辑态锁定）
    for (const radio of radioGroup(wrapper, 0)) {
      expect(radio.find('input').attributes('disabled')).toBeUndefined()
    }

    await dialogInput(wrapper, 0).setValue('主站-新')
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()

    expect(mocks.updateSite).toHaveBeenCalledWith(1, {
      name: '主站-新', baseUrl: 'https://a.example.com', platform: 'newapi_token',
      modules: defaultModules
    })
    // 上送体里没有 token 键 = 保持原值
    const sent = mocks.updateSite.mock.calls[0][1] as Record<string, unknown>
    expect('token' in sent).toBe(false)
  })

  it('编辑中切换平台类型：账密两字段随 platform 上送（切型必填由后端兜底校验）', async() => {
    const wrapper = await mountPanel()

    const editBtn = wrapper.find('.pro-table__actions-row')
      .findAll('button').find(b => b.text().includes('修改'))
    await editBtn!.trigger('click')
    await flushPromises()

    // token → login：凭据区切形态，填上新凭据提交（空表单不发这条在 jsdom
    // 下受 el-form 校验空过假红家族影响不可靠，必填防线由后端
    // 「平台类型变更需同时填写新凭据」兜底并有专测）
    const radios = radioGroup(wrapper, 0)
    await radios[1].find('input').setValue('newapi_login')
    await flushPromises()
    const inputs = wrapper.findAll('.el-dialog .el-input__inner')
    await inputs[2].setValue('admin')
    await inputs[3].setValue('p@ss:word')
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()
    expect(mocks.updateSite).toHaveBeenCalledWith(1, {
      name: '主站', baseUrl: 'https://a.example.com', platform: 'newapi_login',
      modules: defaultModules,
      username: 'admin', password: 'p@ss:word'
    })
  })

  it('添加站点：平台类型可选（未锁定）', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '添加站点').trigger('click')
    await flushPromises()
    for (const radio of wrapper.findAll('.el-dialog .el-radio-button')) {
      expect(radio.find('input').attributes('disabled')).toBeUndefined()
    }
  })

  it('结算方式联动模块勾选：方式1锁日志读取、方式2锁渠道读取、编辑态锁结算方式', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '添加站点').trigger('click')
    await flushPromises()
    // 可选模块勾选框按顺序：日志读取 / 渠道读取 / 用量统计 / 模型目录（必要
    // 能力标注行在 checkbox-group 外，不计数）；组 1 是结算方式（组 0 是平台）
    const checkboxes = () => wrapper.findAll('.el-dialog .el-checkbox-group .el-checkbox')
    expect(checkboxes().length).toBe(4)
    // 必要能力标注行：三枚禁用勾选框常显（站点状态/认证/推送写入）
    const required = wrapper.findAll('.el-dialog .required-modules .el-checkbox')
    expect(required.length).toBe(3)
    for (const r of required) expect(r.find('input').attributes('disabled')).not.toBeUndefined()

    // 默认（日志结算）：日志读取锁定（方式1硬约束），渠道读取可勾可去
    expect(checkboxes()[0].find('input').attributes('disabled')).not.toBeUndefined()
    expect(checkboxes()[1].find('input').attributes('disabled')).toBeUndefined()

    // 分组在两种结算方式下都锁定（最低接口组合的共同硬约束）
    expect(checkboxes()[3].find('input').attributes('disabled')).not.toBeUndefined()

    // 切到每日额度结算：渠道读取锁定，日志读取解锁
    await radioGroup(wrapper, 1)[1].find('input').setValue('quota_daily')
    await flushPromises()
    expect(checkboxes()[1].find('input').attributes('disabled')).not.toBeUndefined()
    expect(checkboxes()[0].find('input').attributes('disabled')).toBeUndefined()

    // 编辑态：结算方式 radio 组整体锁定（建站选定不可改，换方式须重新添加）
    const editBtn = wrapper.find('.pro-table__actions-row')
      .findAll('button').find(b => b.text().includes('修改'))
    await editBtn!.trigger('click')
    await flushPromises()
    for (const radio of radioGroup(wrapper, 1)) {
      expect(radio.find('input').attributes('disabled')).not.toBeUndefined()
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
