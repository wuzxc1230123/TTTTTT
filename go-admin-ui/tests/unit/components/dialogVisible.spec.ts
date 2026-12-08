import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { defineComponent, h, nextTick, ref, type Component } from 'vue'
import ElementPlus from 'element-plus'
import { readFileSync, readdirSync } from 'node:fs'
import { resolve } from 'node:path'
import { i18n } from '@/lang'
import ChannelDetailDialog from '@/components/nasub/ChannelDetailDialog.vue'
import ChannelEditDialog from '@/components/nasub/ChannelEditDialog.vue'
import JsonBatchDialog from '@/components/nasub/JsonBatchDialog.vue'
import SupplyViewDialog from '@/components/nasub/SupplyViewDialog.vue'
import UploadResultDialog from '@/components/nasub/UploadResultDialog.vue'
import type { ChannelItem, SupplyRow } from '@/api/nasub'

/**
 * 共享弹窗的显隐只有一个写法：el-dialog 上 v-model="visible"，背后是
 * defineModel('visible')。此前 15 个弹窗各写一遍——只绑 :model-value 再手转
 * emit 的、本地 ref 镜像加两条对向 watch 的——父级清一色 v-model:visible，
 * 弹窗里却几种写法并存，关窗后「本地什么时候变」也各不相同。
 *
 * 这里守两件事：写法按源码守住（再手写一套，测试直接报出来）；开与关按
 * 页面里的真实写法走一遍（v-model:visible 接在宿主的 ref 上）。只经宿主
 * 才测得出关窗有没有真的传到页面——弹窗自己把自己收起来的那种「能用」，
 * 页面上的开关并不跟着变。
 *
 * 关窗只走弹窗自己的按钮。右上角叉 / ESC 那条路要等退场动画结束才发
 * update:modelValue（Element Plus 的 afterLeave），jsdom 里过渡是替身，
 * 钩子不会响——那条路留给浏览器里的目视回归。
 */

const mocks = vi.hoisted(() => ({
  listChannelTypes: vi.fn(async(): Promise<{ code: number; data: Array<Record<string, unknown>> }> => (
    { code: 200, data: [] }
  ))
}))

vi.mock('@/api/nasub', () => mocks)

const t = (key: string) => i18n.global.t(key)

const channel = {
  id: 5, name: 'k1', label: 'gpt-4o', type: 1, pool_id: 2, pool_name: 'default',
  template_id: 7, template_name: 'gpt-4o 模板', group: '官方直连',
  models: 'gpt-4o,gpt-4o-mini', status: 1, created_time: 1700000000
} as unknown as ChannelItem

const supply = {
  id: 11, label: 'batch-11', type: 1, group_id: 3, models: 'gpt-4o', mode: 'multi_to_single',
  status: 1, key_count: 2, channels: 2, used: 1.75, settlement: 1, pending: 0.75,
  created_time: 1700000000
} as unknown as SupplyRow

beforeAll(() => {
  // jsdom 没有 ResizeObserver（el-dialog / el-tabs 挂载时要观察容器）
  if (!('ResizeObserver' in globalThis)) {
    globalThis.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    }
  }
})

beforeEach(() => {
  vi.clearAllMocks()
  mocks.listChannelTypes.mockResolvedValue({ code: 200, data: [] })
})

/**
 * 宿主照页面里的写法挂弹窗：v-model:visible 接在自己的 ref 上。置 shown
 * 即「页面打开 / 收起」；弹窗里关窗应从 update:visible 回来把 shown 翻成
 * false。inner 是页面经 ref 拿到的弹窗实例（修改渠道走 open(row)）。
 */
function hostOf(dialog: Component, props: Record<string, unknown> = {}, stubs: Record<string, unknown> = {}) {
  const shown = ref(false)
  const inner = ref<{ open?: (row: ChannelItem) => void }>()
  const Host = defineComponent({
    setup: () => () => h(dialog, {
      ...props,
      ref: inner,
      visible: shown.value,
      'onUpdate:visible': (v: boolean) => { shown.value = v }
    })
  })
  const wrapper = mount(Host, {
    global: { plugins: [ElementPlus], stubs: { teleport: true, ...stubs }}
  })
  return { wrapper, shown, inner }
}

type Host = ReturnType<typeof hostOf>

/** jsdom 的 isVisible 不跟随 v-show 的行内样式，直接读遮罩的 display。 */
const overlayUp = (host: Host) => {
  const overlay = host.wrapper.find('.el-overlay').element as HTMLElement | undefined
  return !!overlay && overlay.style.display !== 'none'
}

const buttonOf = (host: Host, text: string) =>
  host.wrapper.findAll('button').find(b => b.text().includes(text))!

// 真 el-select 在 jsdom 里递归更新到爆栈（见 TemplatesPanel.spec）；这两个
// 弹窗只测显隐这条线，下拉换替身即可
const selectStub = {
  'el-select': { props: ['modelValue'], template: '<div class="select-stub" />' },
  'el-option': true
}

describe('共享弹窗的显隐', () => {
  it('弹窗目录下每个 Dialog：el-dialog 绑 v-model="visible"，背后是 defineModel，不再各写一套', () => {
    const dir = resolve(import.meta.dirname, '../../../src/components/nasub')
    const dialogs = readdirSync(dir)
      .filter(name => name.endsWith('Dialog.vue'))
      .map(name => ({ name, src: readFileSync(resolve(dir, name), 'utf8') }))
    expect(dialogs.length).toBeGreaterThan(0)
    for (const { name, src } of dialogs) {
      expect(src, `${name} 的显隐走 defineModel('visible')`).toContain('defineModel<boolean>(\'visible\'')
      expect(src, `${name} 的 el-dialog 绑 v-model`).toMatch(/<el-dialog\s+v-model="visible"/)
      expect(src, `${name} 不再读 props.visible`).not.toMatch(/props\.visible\b/)
      expect(src, `${name} 不再手发 update:visible`).not.toContain('update:visible')
    }
  })

  it('原「只绑 :model-value、手转 emit」的弹窗：点关闭，宿主的 v-model 收到 false；宿主再置 true 能重开', async() => {
    const host = hostOf(ChannelDetailDialog, { channel })
    expect(overlayUp(host)).toBe(false)

    host.shown.value = true
    await flushPromises()
    expect(overlayUp(host)).toBe(true)
    expect(host.wrapper.find('.el-dialog').text()).toContain('gpt-4o-mini')

    await buttonOf(host, t('common.close')).trigger('click')
    await flushPromises()
    expect(host.shown.value).toBe(false)
    expect(overlayUp(host)).toBe(false)

    host.shown.value = true
    await flushPromises()
    expect(overlayUp(host)).toBe(true)
    expect(host.wrapper.find('.el-dialog').text()).toContain('gpt-4o-mini')
  })

  it('修改渠道弹窗：open() 经 v-model 让宿主打开，点取消宿主收起，再 open() 能重开', async() => {
    const host = hostOf(ChannelEditDialog, { admin: true }, {
      ...selectStub,
      CodeJsonEditor: true,
      ProviderFields: true
    })
    expect(overlayUp(host)).toBe(false)

    host.inner.value!.open!(channel)
    await flushPromises()
    expect(host.shown.value).toBe(true)
    expect(overlayUp(host)).toBe(true)
    expect(host.wrapper.find('.rate-context').text()).toContain('k1')

    await buttonOf(host, t('common.dialogCancel')).trigger('click')
    await flushPromises()
    expect(host.shown.value).toBe(false)
    expect(overlayUp(host)).toBe(false)

    host.inner.value!.open!({ ...channel, id: 6, name: 'k2' })
    await flushPromises()
    expect(host.shown.value).toBe(true)
    expect(overlayUp(host)).toBe(true)
    expect(host.wrapper.find('.rate-context').text()).toContain('k2')
  })

  it('原「本地 ref 镜像 + 两条对向 watch」的弹窗：打开时拉一次类型目录，宿主收起再打开沿用', async() => {
    mocks.listChannelTypes.mockResolvedValue({
      code: 200, data: [{ type: 1, group_id: 3, group_name: '官方直连' }]
    })
    const host = hostOf(SupplyViewDialog, { supply })
    expect(mocks.listChannelTypes).not.toHaveBeenCalled()

    host.shown.value = true
    await flushPromises()
    expect(mocks.listChannelTypes).toHaveBeenCalledTimes(1)
    expect(host.wrapper.find('.el-dialog').text()).toContain('batch-11')
    // 分组名按目录解析出来（拉不到时退 #3）
    expect(host.wrapper.find('.el-dialog').text()).toContain('官方直连')

    await buttonOf(host, t('common.dialogConfirm')).trigger('click')
    await flushPromises()
    expect(host.shown.value).toBe(false)

    host.shown.value = true
    await flushPromises()
    expect(mocks.listChannelTypes).toHaveBeenCalledTimes(1)
    expect(host.wrapper.find('.el-dialog').text()).toContain('batch-11')
  })

  it('批量生成映射：应用时把结果交给宿主并关窗，取消只关窗', async() => {
    const host = hostOf(
      JsonBatchDialog, { candidates: ['a', 'b'], current: '', name: '模型映射' }, selectStub
    )
    host.shown.value = true
    await flushPromises()

    const dialog = host.wrapper.findComponent(JsonBatchDialog)
    const state = dialog.vm as unknown as { selected: string[]; affix: string }
    state.selected = ['a', 'b']
    state.affix = '-x'
    await nextTick()
    await host.wrapper.find('.el-dialog__footer .el-button--primary').trigger('click')
    await flushPromises()
    expect(dialog.emitted('apply')).toHaveLength(1)
    expect(host.shown.value).toBe(false)

    host.shown.value = true
    await flushPromises()
    await buttonOf(host, t('common.dialogCancel')).trigger('click')
    await flushPromises()
    expect(host.shown.value).toBe(false)
    expect(dialog.emitted('apply')).toHaveLength(1)
  })

  it('上号回执弹窗：点确定即关窗', async() => {
    const host = hostOf(UploadResultDialog, {
      label: 'batch-11', matches: [], replayed: false, replayedCount: 0
    })
    host.shown.value = true
    await flushPromises()
    expect(overlayUp(host)).toBe(true)

    await buttonOf(host, t('common.dialogConfirm')).trigger('click')
    await flushPromises()
    expect(host.shown.value).toBe(false)
    expect(overlayUp(host)).toBe(false)
  })
})
