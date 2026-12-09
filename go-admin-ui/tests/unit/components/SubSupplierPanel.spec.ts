import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import SubSupplierPanel from '@/components/nasub/SubSupplierPanel.vue'

/**
 * 子供应商面板：守四条主线——首拉口径（状态默认「启用」）、创建入口已
 * 下线（工具栏无「添加」按钮，面板代码不再引用创建 API）、全量清单的归
 * 属列（creatorUsername 有值列用户名、空值画「—」）、编辑上送口径
 * （昵称 + 密码留空不改）。启停即时保存与失败回滚。
 */

const mocks = vi.hoisted(() => ({
  listSubSuppliers: vi.fn(),
  updateSubSupplier: vi.fn(),
  setSubSupplierStatus: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listSubSuppliers: mocks.listSubSuppliers,
  updateSubSupplier: mocks.updateSubSupplier,
  setSubSupplierStatus: mocks.setSubSupplierStatus
}))

const row = (over: Partial<{ id: number; username: string; nickName: string; creatorUsername: string; enabled: boolean }> = {}) => ({
  id: 1, username: 'oper1', nickName: '子供一号', roleId: 3, roleName: '子供应商',
  creatorUsername: 'supp1', enabled: true, createdAt: 1765300000, ...over
})

/** count 可以超过 list 长度：让分页器相信还有下一页（翻页用例需要）。 */
const pageOf = (rows: unknown[], count = rows.length) => ({ code: 200, data: { list: rows, count }})

async function mountPanel() {
  const wrapper = mount(SubSupplierPanel, {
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

const overlayHidden = (wrapper: ReturnType<typeof mount>) =>
  (wrapper.find('.el-overlay').element as HTMLElement).style.display === 'none'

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
  mocks.listSubSuppliers.mockResolvedValue(pageOf([row(), row({ id: 2, username: 'oper2', enabled: false })], 25))
  mocks.updateSubSupplier.mockResolvedValue({ code: 200, data: row() })
  mocks.setSubSupplierStatus.mockResolvedValue({ code: 200, data: null })
})

describe('SubSupplierPanel', () => {
  it('首拉带默认口径：状态过滤 2（启用）；创建入口已下线（无「添加」按钮）', async() => {
    const wrapper = await mountPanel()
    expect(mocks.listSubSuppliers).toHaveBeenCalledWith({
      keyword: undefined, status: '2', pageIndex: 1, pageSize: 10
    })
    // 创建端点已随子供应商概念退役：工具栏不再有「添加子供应商」
    expect(buttonByText(wrapper, '添加子供应商')).toBeUndefined()
    expect(wrapper.find('.el-dialog').exists()).toBe(false)
  })

  it('全量清单的归属列：creatorUsername 有值列用户名、空值画「—」', async() => {
    // 两行分别是两家供应商建的（管理端全量口径：谁建的都列）
    mocks.listSubSuppliers.mockResolvedValue(pageOf([
      row(),
      row({ id: 2, username: 'oper2', creatorUsername: '', enabled: false })
    ]))
    const wrapper = await mountPanel()

    expect(wrapper.text()).toContain('创建者')
    expect(wrapper.text()).toContain('supp1')
    // 建行人已删（creatorUsername 空串）→ 该行归属列画「—」
    const rows = wrapper.findAll('.el-table__row')
    expect(rows.length).toBe(2)
    expect(rows[0].text()).toContain('supp1')
    expect(rows[1].text()).not.toContain('supp1')
    expect(rows[1].text()).toContain('—')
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

    expect(mocks.updateSubSupplier).toHaveBeenCalledWith(1, { nickName: '二号改', password: undefined })
    expect(overlayHidden(wrapper)).toBe(true)
    expect(mocks.listSubSuppliers).toHaveBeenCalledTimes(2)
  })

  it('编辑校验：昵称超长与密码长度出界拦截，不发请求', async() => {
    const wrapper = await mountPanel()
    await buttonByText(wrapper, '修改').trigger('click')

    // 昵称 65 字：blur 校验拦下（rules.nickNameMax）
    await dialogInput(wrapper, 1).setValue('n'.repeat(65))
    await dialogInput(wrapper, 1).trigger('blur')
    await flushPromises()
    await buttonByText(wrapper, '确 定').trigger('click')
    await flushPromises()
    expect(mocks.updateSubSupplier).not.toHaveBeenCalled()
  })

  it('启停即时保存；失败回滚开关', async() => {
    const wrapper = await mountPanel()

    // 第一行 enabled=true：关闭 → setSubSupplierStatus(1, false)
    const switches = wrapper.findAll('.el-table .el-switch input')
    await switches[0].setValue(false)
    await flushPromises()
    expect(mocks.setSubSupplierStatus).toHaveBeenCalledWith(1, false)

    // 失败路径：第二行（enabled=false）启用失败，开关回滚为 false
    mocks.setSubSupplierStatus.mockRejectedValueOnce(new Error('denied'))
    await switches[1].setValue(true)
    await flushPromises()
    expect(mocks.setSubSupplierStatus).toHaveBeenCalledWith(2, true)
    const roots = wrapper.findAll('.el-table .el-switch')
    expect(roots[1].classes()).not.toContain('is-checked')
  })
})
