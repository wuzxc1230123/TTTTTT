import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import SubSupplierPortalPanel from '@/components/nasub/SubSupplierPortalPanel.vue'

/**
 * 工作台子供应商面板：守四条主线——首拉口径（状态默认「启用」、走 portal
 * 端点）、创建上送口径（用户名/密码/昵称，昵称留空上送 undefined）、编辑
 * 上送口径（昵称 + 密码留空不改）、启停即时保存与失败回滚。
 */

const mocks = vi.hoisted(() => ({
  listPortalSubSuppliers: vi.fn(),
  createPortalSubSupplier: vi.fn(),
  updatePortalSubSupplier: vi.fn(),
  setPortalSubSupplierStatus: vi.fn(),
  listPortalLogs: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listPortalSubSuppliers: mocks.listPortalSubSuppliers,
  createPortalSubSupplier: mocks.createPortalSubSupplier,
  updatePortalSubSupplier: mocks.updatePortalSubSupplier,
  setPortalSubSupplierStatus: mocks.setPortalSubSupplierStatus,
  listPortalLogs: mocks.listPortalLogs
}))

const row = (over: Partial<{ id: number; username: string; nickName: string; enabled: boolean }> = {}) => ({
  id: 1, username: 'oper1', nickName: '子供一号', roleId: 3, roleName: '子供应商',
  enabled: true, createdAt: 1765300000, ...over
})

/** count 可以超过 list 长度：让分页器相信还有下一页（翻页用例需要）。 */
const pageOf = (rows: unknown[], count = rows.length) => ({ code: 200, data: { list: rows, count }})

async function mountPanel() {
  const wrapper = mount(SubSupplierPortalPanel, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        SubSupplierPortalLogsPanel: { props: ['supplierId'], template: '<div class="request-logs-stub" :data-owner="supplierId" />' },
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

const overlayHidden = (wrapper: ReturnType<typeof mount>) =>
  !wrapper.findAll('.el-overlay').some(overlay => (overlay.element as HTMLElement).style.display !== 'none')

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
  mocks.listPortalSubSuppliers.mockResolvedValue(pageOf([row(), row({ id: 2, username: 'oper2', enabled: false })], 25))
  mocks.createPortalSubSupplier.mockResolvedValue({ code: 200, data: row({ id: 9, username: 'newbie' }) })
  mocks.updatePortalSubSupplier.mockResolvedValue({ code: 200, data: row() })
  mocks.setPortalSubSupplierStatus.mockResolvedValue({ code: 200, data: null })
})

describe('SubSupplierPortalPanel', () => {
  it('首拉带默认口径：状态过滤 2（启用），走工作台端点', async() => {
    const wrapper = await mountPanel()
    expect(mocks.listPortalSubSuppliers).toHaveBeenCalledWith({
      keyword: undefined, status: '2', createdFrom: undefined, createdTo: undefined, pageIndex: 1, pageSize: 10
    })
    // 工作台有创建入口（与管理端面板的「已下线」口径不同）
    expect(buttonByText(wrapper, '创建子供应商')).toBeDefined()
    expect(wrapper.find('.el-dialog').exists()).toBe(false)
  })

  it('创建：必填齐后上送用户名/密码/昵称（留空昵称上送 undefined），成功后重拉清单', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '创建子供应商').trigger('click')
    // 创建弹窗三个输入：用户名 / 昵称 / 密码（show-password 的 el-input 同款 inner）
    await dialogInput(wrapper, 0).setValue('newbie')
    await dialogInput(wrapper, 2).setValue('pass1234')
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()

    expect(mocks.createPortalSubSupplier).toHaveBeenCalledWith({
      username: 'newbie', nickName: undefined, password: 'pass1234'
    })
    expect(overlayHidden(wrapper)).toBe(true)
    expect(mocks.listPortalSubSuppliers).toHaveBeenCalledTimes(2)
  })

  it('创建校验：密码长度出界拦截，不发请求', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '创建子供应商').trigger('click')
    await dialogInput(wrapper, 0).setValue('newbie')
    await dialogInput(wrapper, 2).setValue('123')
    await dialogInput(wrapper, 2).trigger('blur')
    await flushPromises()
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()
    expect(mocks.createPortalSubSupplier).not.toHaveBeenCalled()
    expect(overlayHidden(wrapper)).toBe(false)
  })

  it('编辑：行内按钮回填弹窗（用户名不可改），昵称与密码上送 update', async() => {
    const wrapper = await mountPanel()

    // 操作列按钮走 common.edit（「修改」）
    await buttonByText(wrapper, '修改').trigger('click')
    const username = dialogInput(wrapper, 0)
    expect((username.element as HTMLInputElement).value).toBe('oper1')
    expect((username.element as HTMLInputElement).disabled).toBe(true)
    expect((dialogInput(wrapper, 1).element as HTMLInputElement).value).toBe('子供一号')

    // 密码留空 = 不修改：上送里 password 是 undefined
    await dialogInput(wrapper, 1).setValue('二号改')
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()

    expect(mocks.updatePortalSubSupplier).toHaveBeenCalledWith(1, { nickName: '二号改', password: undefined })
    expect(overlayHidden(wrapper)).toBe(true)
    expect(mocks.listPortalSubSuppliers).toHaveBeenCalledTimes(2)
  })

  it('启停即时保存；失败回滚开关', async() => {
    const wrapper = await mountPanel()

    // 第一行 enabled=true：关闭 → setPortalSubSupplierStatus(1, false)
    const switches = wrapper.findAll('.el-table .el-switch input')
    await switches[0].setValue(false)
    await flushPromises()
    expect(mocks.setPortalSubSupplierStatus).toHaveBeenCalledWith(1, false)

    // 失败路径：第二行（enabled=false）启用失败，开关回滚为 false
    mocks.setPortalSubSupplierStatus.mockRejectedValueOnce(new Error('denied'))
    await switches[1].setValue(true)
    await flushPromises()
    expect(mocks.setPortalSubSupplierStatus).toHaveBeenCalledWith(2, true)
    const roots = wrapper.findAll('.el-table .el-switch')
    expect(roots[1].classes()).not.toContain('is-checked')
  })

  it('opens request logs for the selected sub supplier', async() => {
    mocks.listPortalSubSuppliers.mockResolvedValue(pageOf([row({ id: 18 })]))
    const wrapper = await mountPanel()
    await buttonByText(wrapper, '请求日志').trigger('click')
    await flushPromises()
    expect(wrapper.find('.request-logs-stub').attributes('data-owner')).toBe('18')
    wrapper.unmount()
  })
})
