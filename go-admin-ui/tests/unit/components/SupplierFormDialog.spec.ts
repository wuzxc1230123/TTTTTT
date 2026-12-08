import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { i18n } from '@/lang'
import SupplierFormDialog from '@/components/nasub/SupplierFormDialog.vue'
import type { SupplierView } from '@/api/nasub'

/**
 * 供应商的新建 / 修改弹窗（从供应商管理页拆出）：同一组字段、两种口径。本
 * spec 锁两件事——「确认」何时可点，以及点下去提交的体：账号与昵称去空白、
 * 类型 1↔2 照带、子供应商固定 0（不变）、密码留空则不带值。
 */

const mocks = vi.hoisted(() => ({
  createSupplier: vi.fn(async() => ({ code: 200, data: null })),
  updateSupplier: vi.fn(async() => ({ code: 200, data: null }))
}))

vi.mock('@/api/nasub', () => mocks)

vi.mock('element-plus', async importOriginal => ({
  ...(await importOriginal<typeof import('element-plus')>()),
  ElMessage: { error: vi.fn(), success: vi.fn(), warning: vi.fn() }
}))

const t = (key: string) => i18n.global.t(key)

const supplier: SupplierView = {
  userId: 7, username: 'sup_a', nickName: '供应商A', status: '2', createBy: 0,
  level: 1, madeAt: 1700000000, channels: 2, usedUsd: 1.75
}

beforeAll(() => {
  // jsdom 没有 ResizeObserver（el-dialog 挂载要用）
  if (!('ResizeObserver' in globalThis)) {
    globalThis.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    }
  }
  if (!window.matchMedia) {
    window.matchMedia = ((query: string) => ({
      matches: false, media: query, onchange: null,
      addListener() {}, removeListener() {},
      addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false }
    })) as unknown as typeof window.matchMedia
  }
})

type Wrapper = Awaited<ReturnType<typeof mountDialog>>

/** 挂载即打开（visible: true）：走的是组件「打开即回填」那一条路。弹窗
 *  内容在挂载后的下一拍才渲染，挂完先落定再交给用例。 */
async function mountDialog(row: typeof supplier | null) {
  const wrapper = mount(SupplierFormDialog, {
    props: { visible: true, supplier: row },
    global: {
      plugins: [ElementPlus],
      stubs: { teleport: true }
    }
  })
  await flushPromises()
  return wrapper
}

const confirmBtn = (wrapper: Wrapper) =>
  wrapper.findAll('button').find(b => b.text().includes(t('common.dialogConfirm')))!

/** 弹窗里的文本框，按表单次序（单选框的 input 不带 el-input__inner，不算）。 */
const textInputs = (wrapper: Wrapper) => wrapper.findAll('.el-dialog input.el-input__inner')

const disabled = (wrapper: Wrapper) => confirmBtn(wrapper).attributes('disabled') !== undefined

beforeEach(() => {
  mocks.createSupplier.mockClear()
  mocks.updateSupplier.mockClear()
})

describe('SupplierFormDialog 供应商新建 / 修改', () => {
  it('新建：三项齐备才可确认；提交体去空白、类型照带', async() => {
    const wrapper = await mountDialog(null)
    expect(wrapper.find('.el-dialog__title').text()).toBe(t('nasub.users.createTitle'))
    const [username, password, nickName] = textInputs(wrapper)

    expect(disabled(wrapper)).toBe(true)
    await username.setValue(' sup_new ')
    await password.setValue('123456')
    // 昵称还空着
    expect(disabled(wrapper)).toBe(true)
    await nickName.setValue(' 供应商B ')
    expect(disabled(wrapper)).toBe(false)

    await confirmBtn(wrapper).trigger('click')
    await flushPromises()
    expect(mocks.createSupplier).toHaveBeenCalledWith({
      username: 'sup_new', password: '123456', nickName: '供应商B', level: 1
    })
    // 关窗 + 通知页面刷新，两条都对外发
    expect(wrapper.emitted('update:visible')?.at(-1)).toEqual([false])
    expect(wrapper.emitted('saved')).toHaveLength(1)
    expect(mocks.updateSupplier).not.toHaveBeenCalled()
  })

  it('新建：账号不足 3 位、或密码不足 6 位，不给确认', async() => {
    const wrapper = await mountDialog(null)
    const [username, password, nickName] = textInputs(wrapper)
    await nickName.setValue('供应商B')

    await username.setValue('ab')
    await password.setValue('123456')
    expect(disabled(wrapper)).toBe(true)
    await username.setValue('abc')
    await password.setValue('12345')
    expect(disabled(wrapper)).toBe(true)
    await password.setValue('123456')
    expect(disabled(wrapper)).toBe(false)
  })

  it('新建：选总代，提交体的类型是 2', async() => {
    const wrapper = await mountDialog(null)
    const [username, password, nickName] = textInputs(wrapper)
    await username.setValue('sup_new')
    await password.setValue('123456')
    await nickName.setValue('供应商B')
    // 两枚单选：供应商 / 总代
    await wrapper.findAll('input[type="radio"]')[1].setValue()

    await confirmBtn(wrapper).trigger('click')
    await flushPromises()
    expect(mocks.createSupplier).toHaveBeenCalledWith({
      username: 'sup_new', password: '123456', nickName: '供应商B', level: 2
    })
  })

  it('修改：账号只读、带出昵称；昵称去空白，密码留空不带值', async() => {
    const wrapper = await mountDialog(supplier)
    expect(wrapper.find('.el-dialog__title').text()).toBe(t('common.edit'))
    const [username, nickName] = textInputs(wrapper)
    expect(username.attributes('disabled')).toBeDefined()
    expect((username.element as HTMLInputElement).value).toBe('sup_a')
    expect((nickName.element as HTMLInputElement).value).toBe('供应商A')
    // 密码留空 = 不改：开窗即可确认
    expect(disabled(wrapper)).toBe(false)

    await nickName.setValue('  供应商A2  ')
    await confirmBtn(wrapper).trigger('click')
    await flushPromises()
    expect(mocks.updateSupplier).toHaveBeenCalledWith(7, {
      nickName: '供应商A2', password: undefined, level: 1
    })
    expect(mocks.createSupplier).not.toHaveBeenCalled()
    expect(wrapper.emitted('saved')).toHaveLength(1)
  })

  it('修改：填了密码就要求 6 位起，并随提交带出', async() => {
    const wrapper = await mountDialog(supplier)
    const password = textInputs(wrapper)[2]

    await password.setValue('123')
    expect(disabled(wrapper)).toBe(true)
    await password.setValue('123456')
    expect(disabled(wrapper)).toBe(false)

    await confirmBtn(wrapper).trigger('click')
    await flushPromises()
    expect(mocks.updateSupplier).toHaveBeenCalledWith(7, {
      nickName: '供应商A', password: '123456', level: 1
    })
  })

  it('修改：类型可 1↔2 互换，提交体带新类型', async() => {
    const wrapper = await mountDialog(supplier)
    await wrapper.findAll('input[type="radio"]')[1].setValue()
    await confirmBtn(wrapper).trigger('click')
    await flushPromises()
    expect(mocks.updateSupplier).toHaveBeenCalledWith(7, {
      nickName: '供应商A', password: undefined, level: 2
    })
  })

  it('修改子供应商：不出类型项，提交的类型固定 0（不变）', async() => {
    const wrapper = await mountDialog({ ...supplier, level: 3 })
    expect(wrapper.findAll('input[type="radio"]')).toHaveLength(0)

    await confirmBtn(wrapper).trigger('click')
    await flushPromises()
    expect(mocks.updateSupplier).toHaveBeenCalledWith(7, {
      nickName: '供应商A', password: undefined, level: 0
    })
  })

  it('改完类型再开新建：表单从零开始，不带上一行的类型与账号', async() => {
    const wrapper = await mountDialog({ ...supplier, level: 2 })
    await wrapper.setProps({ visible: false })
    await wrapper.setProps({ supplier: null, visible: true })
    await flushPromises()

    const [username, password, nickName] = textInputs(wrapper)
    expect((username.element as HTMLInputElement).value).toBe('')
    expect((password.element as HTMLInputElement).value).toBe('')
    expect((nickName.element as HTMLInputElement).value).toBe('')
    await username.setValue('sup_new')
    await password.setValue('123456')
    await nickName.setValue('供应商B')
    await confirmBtn(wrapper).trigger('click')
    await flushPromises()
    expect(mocks.createSupplier).toHaveBeenCalledWith({
      username: 'sup_new', password: '123456', nickName: '供应商B', level: 1
    })
  })
})
