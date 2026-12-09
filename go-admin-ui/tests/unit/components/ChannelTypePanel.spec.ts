import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import ChannelTypePanel from '@/components/nasub/ChannelTypePanel.vue'

/**
 * 渠道分类管理面板：守四条主线——清单非分页全量拉取、新建（value trim +
 * 格式前置校验）、编辑（value 灰显锁定、显示名与类型码可改）、启停（行内
 * 开关即时保存，失败回滚）。
 */

const mocks = vi.hoisted(() => ({
  listChannelTypes: vi.fn(),
  addChannelType: vi.fn(),
  updateChannelType: vi.fn(),
  setChannelTypeStatus: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listChannelTypes: mocks.listChannelTypes,
  addChannelType: mocks.addChannelType,
  updateChannelType: mocks.updateChannelType,
  setChannelTypeStatus: mocks.setChannelTypeStatus
}))

const row = (over: Partial<{ id: number; value: string; name: string; sort: number; enabled: boolean; typeCode: number }> = {}) => ({
  id: 1, value: 'anthropic', name: 'Anthropic', sort: 1, enabled: true, typeCode: 14, ...over
})

const catalogOf = (rows: unknown[]) => ({ code: 200, data: rows })

async function mountPanel() {
  const wrapper = mount(ChannelTypePanel, {
    global: {
      plugins: [ElementPlus],
      stubs: { teleport: true }
    }
  })
  await flushPromises()
  return wrapper
}

const buttonByText = (wrapper: ReturnType<typeof mount>, text: string) =>
  wrapper.findAll('button').find(b => b.text().replace(/\s/g, '').includes(text))!

const dialogInput = (wrapper: ReturnType<typeof mount>, index: number) =>
  wrapper.findAll('.el-dialog .el-input__inner')[index]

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
  document.body.innerHTML = ''
  mocks.listChannelTypes.mockResolvedValue(catalogOf([
    row(),
    row({ id: 2, value: 'openai', name: 'OpenAI', sort: 2 }),
    row({ id: 3, value: 'retired', name: 'Retired', sort: 3, enabled: false })
  ]))
  mocks.addChannelType.mockResolvedValue({ code: 200, data: row({ id: 4, value: 'deepseek', name: 'DeepSeek', sort: 9 }) })
  mocks.updateChannelType.mockResolvedValue({ code: 200, data: null })
  mocks.setChannelTypeStatus.mockResolvedValue({ code: 200, data: null })
})

describe('ChannelTypePanel', () => {
  it('清单全量展示（含停用行），非分页一次拉取', async() => {
    const wrapper = await mountPanel()
    const cells = wrapper.findAll('.el-table__body tr')
    expect(cells).toHaveLength(3)
    const text = wrapper.find('.el-table').text()
    expect(text).toContain('anthropic')
    expect(text).toContain('Retired')
    expect(mocks.listChannelTypes).toHaveBeenCalledTimes(1)
  })

  it('新建：value trim 上送、格式不合法不发请求', async() => {
    const wrapper = await mountPanel()

    await buttonByText(wrapper, '新建分类').trigger('click')
    await dialogInput(wrapper, 0).setValue(' DeepSeek ')
    await dialogInput(wrapper, 1).setValue('DeepSeek')
    // 前置格式校验：大写开头被拦，请求不发、弹窗不关
    await buttonByText(wrapper, '确定').trigger('click')
    await flushPromises()
    expect(mocks.addChannelType).not.toHaveBeenCalled()

    await dialogInput(wrapper, 0).setValue('deepseek')
    await buttonByText(wrapper, '确定').trigger('click')
    await flushPromises()

    expect(mocks.addChannelType).toHaveBeenCalledWith({ value: 'deepseek', name: 'DeepSeek', typeCode: 0 })
    expect(document.querySelector('.el-message')?.textContent).toContain('已保存')
    expect(mocks.listChannelTypes).toHaveBeenCalledTimes(2)
  })

  it('编辑：value 灰显锁定，只送显示名与类型码', async() => {
    const wrapper = await mountPanel()

    const editBtn = wrapper.findAll('.el-table__body tr')[0]
      .findAll('button').find(b => b.text().includes('修改'))
    await editBtn!.trigger('click')
    await flushPromises()

    // value 输入框禁用（创建后锁定）
    const valueInput = dialogInput(wrapper, 0).element as HTMLInputElement
    expect(valueInput.value).toBe('anthropic')
    expect(valueInput.disabled).toBe(true)

    await dialogInput(wrapper, 1).setValue('Claude 家族')
    // 类型码输入框（el-input-number 第三格）：补 21
    await dialogInput(wrapper, 2).setValue(21)
    await buttonByText(wrapper, '确定').trigger('click')
    await flushPromises()

    expect(mocks.updateChannelType).toHaveBeenCalledWith(1, { value: 'anthropic', name: 'Claude 家族', typeCode: 21 })
    expect(mocks.addChannelType).not.toHaveBeenCalled()
  })

  it('启停：开关即时保存；失败回滚', async() => {
    const wrapper = await mountPanel()

    // 第一行 enabled=true：点开关 → setChannelTypeStatus(1, false)
    const switches = wrapper.findAll('.el-switch input')
    await switches[0].setValue(false)
    await flushPromises()
    expect(mocks.setChannelTypeStatus).toHaveBeenCalledWith(1, false)

    // 失败路径：第三行（enabled=false）启用失败，开关回滚为 false
    mocks.setChannelTypeStatus.mockRejectedValueOnce(new Error('locked elsewhere'))
    await switches[2].setValue(true)
    await flushPromises()
    expect(mocks.setChannelTypeStatus).toHaveBeenCalledWith(3, true)
    const roots = wrapper.findAll('.el-switch')
    expect(roots[2].classes()).not.toContain('is-checked')
  })
})
