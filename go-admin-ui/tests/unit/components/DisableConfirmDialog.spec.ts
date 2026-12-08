import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { defineComponent, h, KeepAlive, ref as vueRef } from 'vue'
import ElementPlus, { ElMessage } from 'element-plus'
import DisableConfirmDialog from '@/components/nasub/DisableConfirmDialog.vue'

/**
 * 停用确认弹窗（渠道分组页与模板面板共用）：影响面预览 + 可选的级联停用。
 * 停用本身只挡新上号——不勾级联，存量渠道一条不动；勾了才逐个对象级联。
 * 影响面读不到的对象仍可停用但不给级联：看不清影响范围的事不做。
 */

const mocks = vi.hoisted(() => ({
  getDisableImpact: vi.fn(),
  runDisableCascade: vi.fn(),
  setChannelGroupStatus: vi.fn(),
  setTemplateStatus: vi.fn()
}))

vi.mock('@/api/nasub', () => mocks)

vi.mock('element-plus', async importOriginal => ({
  ...(await importOriginal<typeof import('element-plus')>()),
  ElMessage: { error: vi.fn(), success: vi.fn(), warning: vi.fn() }
}))

const group = { kind: 'group' as const, id: 11, name: '官方直连' }
const template = { kind: 'template' as const, id: 21, name: 'gpt-4o 模板' }

const impact = (channels: number) => ({ code: 200, data: { channels, pools: channels ? 2 : 0, supplies: channels ? 1 : 0, owners: channels ? 4 : 0, managed: 0 }})

beforeAll(() => {
  // jsdom 没有 ResizeObserver；弹窗里的 el-table 挂载时要观察容器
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
  mocks.getDisableImpact.mockImplementation(async(kind: string) => impact(kind === 'group' ? 3 : 2))
  mocks.runDisableCascade.mockImplementation(async() => ({ code: 200, data: { channels: 3, pools: 2, supplies: 1 }}))
  mocks.setChannelGroupStatus.mockImplementation(async() => ({ code: 200, data: null }))
  mocks.setTemplateStatus.mockImplementation(async() => ({ code: 200, data: null }))
})

async function mountDialog(targets = [group, template]) {
  const wrapper = mount(DisableConfirmDialog, {
    props: { visible: false, targets },
    global: {
      plugins: [ElementPlus],
      stubs: { teleport: true }
    }
  })
  await wrapper.setProps({ visible: true })
  await flushPromises()
  return wrapper
}

const confirmButton = (w: Awaited<ReturnType<typeof mountDialog>>) =>
  w.findAll('button').find(b => b.text().includes('确认停用'))!

const cascadeBox = (w: Awaited<ReturnType<typeof mountDialog>>) =>
  w.find('input[type="checkbox"]')

describe('DisableConfirmDialog 停用确认', () => {
  it('打开即逐个读影响面：在跑渠道 / 站点 / 批次 / 供应商摆在表里', async() => {
    const w = await mountDialog()
    expect(mocks.getDisableImpact).toHaveBeenCalledWith('group', 11)
    expect(mocks.getDisableImpact).toHaveBeenCalledWith('template', 21)
    const html = w.html()
    expect(html).toContain('官方直连')
    expect(html).toContain('gpt-4o 模板')
    expect(html).toContain('同时停用这 5 条在跑渠道')
    expect(html).toContain('在跑渠道')
    expect(html).toContain('不勾选 = 只挡新上号')
  })

  it('读影响面期间与没有对象时，「确认停用」不可点', async() => {
    const releases: Array<(v: unknown) => void> = []
    mocks.getDisableImpact.mockImplementation(() => new Promise(resolve => { releases.push(resolve) }))
    const w = await mountDialog()
    expect(releases.length, '两个对象各读一次影响面').toBe(2)
    expect(confirmButton(w).attributes('disabled')).toBeDefined()
    releases.forEach(release => release(impact(0)))
    await flushPromises()
    expect(confirmButton(w).attributes('disabled')).toBeUndefined()

    const empty = await mountDialog([])
    expect(confirmButton(empty).attributes('disabled')).toBeDefined()
  })

  it('不勾级联：确认只停用分组 / 模板自己，一条存量渠道都不动', async() => {
    const w = await mountDialog()
    await confirmButton(w).trigger('click')
    await flushPromises()
    expect(mocks.setChannelGroupStatus).toHaveBeenCalledTimes(1)
    expect(mocks.setChannelGroupStatus).toHaveBeenCalledWith(11, false)
    expect(mocks.setTemplateStatus).toHaveBeenCalledTimes(1)
    expect(mocks.setTemplateStatus).toHaveBeenCalledWith(21, false)
    expect(mocks.runDisableCascade).not.toHaveBeenCalled()
    expect(ElMessage.success).toHaveBeenCalledWith('已停用；在跑渠道未动')
    expect(w.emitted('done')).toHaveLength(1)
    expect(w.emitted('update:visible')?.at(-1)).toEqual([false])
  })

  it('名下没有在跑渠道：直说无需级联，不出勾选框', async() => {
    mocks.getDisableImpact.mockImplementation(async() => impact(0))
    const w = await mountDialog([group])
    expect(w.html()).toContain('没有仍在运行的渠道')
    expect(cascadeBox(w).exists()).toBe(false)
    await confirmButton(w).trigger('click')
    await flushPromises()
    expect(mocks.setChannelGroupStatus).toHaveBeenCalledWith(11, false)
    expect(mocks.runDisableCascade).not.toHaveBeenCalled()
  })

  it('勾了级联：逐个对象先停用、再把在跑渠道落成停用意图', async() => {
    const w = await mountDialog()
    await cascadeBox(w).setValue(true)
    await confirmButton(w).trigger('click')
    await flushPromises()
    expect(mocks.setChannelGroupStatus).toHaveBeenCalledWith(11, false)
    expect(mocks.setTemplateStatus).toHaveBeenCalledWith(21, false)
    expect(mocks.runDisableCascade).toHaveBeenCalledTimes(2)
    expect(mocks.runDisableCascade).toHaveBeenCalledWith('group', 11)
    expect(mocks.runDisableCascade).toHaveBeenCalledWith('template', 21)
    // 顺序：先关上对象的门（不再收新渠道），再停名下在跑的——反过来做，
    // 两步之间还能有新渠道上进来，成了漏网之鱼
    expect(mocks.setTemplateStatus.mock.invocationCallOrder[0])
      .toBeLessThan(mocks.runDisableCascade.mock.invocationCallOrder[1])
    expect(ElMessage.success).toHaveBeenCalledWith('已停用，并级联停用 6 条渠道')
  })

  it('影响面读不到的对象：如实报错，仍可停用，但不给级联', async() => {
    mocks.getDisableImpact.mockImplementation(async(kind: string) => {
      if (kind === 'group') throw new Error('读取超时')
      return impact(2)
    })
    const w = await mountDialog()
    expect(w.html()).toContain('影响面读取失败：读取超时')
    expect(cascadeBox(w).exists()).toBe(true)
    expect((cascadeBox(w).element as HTMLInputElement).disabled).toBe(true)
    await confirmButton(w).trigger('click')
    await flushPromises()
    expect(mocks.setChannelGroupStatus).toHaveBeenCalledWith(11, false)
    expect(mocks.setTemplateStatus).toHaveBeenCalledWith(21, false)
    expect(mocks.runDisableCascade).not.toHaveBeenCalled()
  })

  it('对象停用失败：报「几个成了几个没成」，没停成的对象不级联', async() => {
    mocks.setChannelGroupStatus.mockRejectedValueOnce(new Error('无权限'))
    const w = await mountDialog()
    await cascadeBox(w).setValue(true)
    await confirmButton(w).trigger('click')
    await flushPromises()
    expect(mocks.runDisableCascade).toHaveBeenCalledTimes(1)
    expect(mocks.runDisableCascade).toHaveBeenCalledWith('template', 21)
    expect(ElMessage.warning).toHaveBeenCalledWith(expect.stringContaining('1 个已停用，1 个失败'))
    expect(ElMessage.warning).toHaveBeenCalledWith(expect.stringContaining('官方直连: 无权限'))
    expect(ElMessage.success).not.toHaveBeenCalled()
    expect(w.emitted('done')).toHaveLength(1)
  })

  it('对象已停用、渠道没停住：报错说清是哪一步，并给得出重试的路', async() => {
    mocks.runDisableCascade.mockRejectedValueOnce(new Error('数据库繁忙'))
    const w = await mountDialog([group])
    await cascadeBox(w).setValue(true)
    await confirmButton(w).trigger('click')
    await flushPromises()
    expect(mocks.setChannelGroupStatus).toHaveBeenCalledWith(11, false)
    expect(ElMessage.error).toHaveBeenCalledTimes(1)
    const arg = (ElMessage.error as unknown as { mock: { calls: unknown[][] }}).mock.calls[0][0] as { message: string }
    expect(arg.message).toContain('级联停用失败：官方直连: 数据库繁忙')
    expect(ElMessage.success).not.toHaveBeenCalled()
    expect(w.emitted('done')).toHaveLength(1)
  })

  it('宿主页面被缓存停用时收起：按浏览器后退不会把弹窗留在别的页面上', async() => {
    const showing = vueRef(true)
    const asked: boolean[] = []
    const Host = defineComponent({
      setup: () => () => h(KeepAlive, null, {
        default: () => (showing.value
          ? h(DisableConfirmDialog, { visible: true, targets: [], 'onUpdate:visible': (v: boolean) => asked.push(v) })
          : h('div', { class: 'other-page' }, 'other'))
      })
    })
    const host = mount(Host, {
      global: {
        plugins: [ElementPlus],
        stubs: { teleport: true }
      }
    })
    await flushPromises()
    expect(host.findComponent(DisableConfirmDialog).exists()).toBe(true)
    expect(asked).toEqual([])

    showing.value = false
    await flushPromises()

    expect(host.find('.other-page').exists()).toBe(true)
    expect(asked).toEqual([false])
  })
})
