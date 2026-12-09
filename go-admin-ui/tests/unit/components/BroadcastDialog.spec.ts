import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus from 'element-plus'
import BroadcastDialog from '@/components/nasub/BroadcastDialog.vue'
import { useBroadcastStore } from '@/stores/broadcast'

/**
 * 每日播报弹窗：显隐自己驱动——挂载首拉生效播报，有未确认的就弹；点「确认」
 * 记账收摊，同一条当天不再弹。这里守三条主线：弹的时机（首拉、当天新发布
 * 的播报单独弹）、不弹的时机（账本已记）、跨天清零重弹；再守账本落盘的
 * 形状（day + ids）与「关窗只留确认一条路」。
 */

const mocks = vi.hoisted(() => ({
  listActiveBroadcasts: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listActiveBroadcasts: mocks.listActiveBroadcasts
}))

const LEDGER_KEY = 'nasub.broadcast.confirmed'

/** 与组件同款的本地日期串：偏移 0 是今天，-1 是昨天。 */
const dayOffset = (days: number) => {
  const d = new Date(Date.now() + days * 86_400_000)
  const two = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`
}

const maintenance = { id: 1, title: '例行维护', content: '今晚 02:00-03:00 停机维护', enabled: true, createdAt: 1700000000 }
const newModel = { id: 2, title: '新模型上线', content: '', enabled: true, createdAt: 1700000100 }
/** 今天刚发布的播报（unix 秒，取当前钟点）：验证「新」标与今天时间标签。 */
const freshNow = (id: number) => ({ id, title: '限时活动', content: '今日充值 9 折', enabled: true, createdAt: Math.floor(Date.now() / 1000) })

const activeList = (items: { id: number }[]) => ({ code: 200, data: { list: items }})

/** jsdom 的 isVisible 不跟随 v-show 的行内样式，直接读遮罩的 display。 */
const overlayUp = (wrapper: ReturnType<typeof mount>) => {
  const overlay = wrapper.find('.el-overlay').element as HTMLElement | undefined
  return !!overlay && overlay.style.display !== 'none'
}

/** 弹窗自驱显隐：挂载即完事（ensure 首拉 + watch 弹开），宿主不用碰 v-model。 */
async function mountDialog() {
  const wrapper = mount(BroadcastDialog, {
    global: { plugins: [ElementPlus], stubs: { teleport: true }}
  })
  await flushPromises()
  return wrapper
}

const confirmButtonOf = (wrapper: ReturnType<typeof mount>) =>
  wrapper.findAll('button').find(b => b.text().includes('确认'))!

beforeAll(() => {
  // jsdom 没有 ResizeObserver（el-dialog 挂载时要观察容器）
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
  localStorage.clear()
  setActivePinia(createPinia())
  mocks.listActiveBroadcasts.mockResolvedValue(activeList([newModel, maintenance]))
})

describe('BroadcastDialog 每日播报弹窗', () => {
  it('无账本：挂载首拉完即弹，标题今日播报，列出全部生效播报', async() => {
    const wrapper = await mountDialog()

    expect(overlayUp(wrapper)).toBe(true)
    expect(wrapper.find('.el-dialog__title').text()).toBe('今日播报')
    expect(wrapper.find('.el-dialog').text()).toContain('例行维护')
    expect(wrapper.find('.el-dialog').text()).toContain('新模型上线')
    expect(localStorage.getItem(LEDGER_KEY)).toBeNull()
  })

  it('弹窗头下带待确认计数与发布时间：两条待确认 + 每条一行时间', async() => {
    const wrapper = await mountDialog()

    expect(wrapper.find('.dialog-sub').text()).toContain('2 条待确认')
    const times = wrapper.findAll('.broadcast-item .item-time').map(t => t.text())
    expect(times).toHaveLength(2)
    expect(times[0]).toMatch(/\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/)
    // 行形：每条播报带左侧要点圆点
    expect(wrapper.findAll('.broadcast-item .item-dot').length).toBe(2)
  })

  it('列表按发布时间倒序：后端给的顺序再乱，最新的也排最上', async() => {
    // 后端倒序兜底失效时（旧库/手工插行），前端仍按 createdAt 倒序展示
    mocks.listActiveBroadcasts.mockResolvedValue(activeList([maintenance, newModel]))
    const wrapper = await mountDialog()

    const titles = wrapper.findAll('.broadcast-item .item-title').map(t => t.text())
    expect(titles).toEqual(['新模型上线', '例行维护'])
    // 序号细节：时间前带 1. / 2.
    expect(wrapper.find('.broadcast-item .time-idx').text()).toBe('1.')
  })

  it('当天新发布的播报带「新」标与今天时间标签；旧播报不带', async() => {
    mocks.listActiveBroadcasts.mockResolvedValue(activeList([freshNow(3), maintenance]))
    const wrapper = await mountDialog()

    const freshRow = wrapper.findAll('.broadcast-item')[0]
    expect(freshRow.text()).toContain('限时活动')
    expect(freshRow.find('.item-new').exists()).toBe(true)
    expect(freshRow.find('.item-time').text()).toContain('今天')

    const oldRow = wrapper.findAll('.broadcast-item')[1]
    expect(oldRow.find('.item-new').exists()).toBe(false)
    expect(oldRow.find('.item-time').text()).not.toContain('今天')
  })

  it('点确认：账本按今天 + 全部 id 落盘，弹窗收起；同数据再挂不再弹', async() => {
    const wrapper = await mountDialog()
    expect(overlayUp(wrapper)).toBe(true)

    await confirmButtonOf(wrapper).trigger('click')
    await flushPromises()
    expect(overlayUp(wrapper)).toBe(false)

    const ledger = JSON.parse(localStorage.getItem(LEDGER_KEY)!)
    expect(ledger.day).toBe(dayOffset(0))
    expect(ledger.ids).toEqual(expect.arrayContaining([1, 2]))

    wrapper.unmount()
    const again = await mountDialog()
    expect(overlayUp(again)).toBe(false)
    expect(again.findAll('button').length).toBe(0)
  })

  it('账本已记一条：只弹剩下的那条', async() => {
    localStorage.setItem(LEDGER_KEY, JSON.stringify({ day: dayOffset(0), ids: [1] }))
    const wrapper = await mountDialog()

    expect(overlayUp(wrapper)).toBe(true)
    const dialog = wrapper.find('.el-dialog').text()
    expect(dialog).not.toContain('例行维护')
    expect(dialog).toContain('新模型上线')
  })

  it('跨天：昨日的账本作废，全部重弹', async() => {
    localStorage.setItem(LEDGER_KEY, JSON.stringify({ day: dayOffset(-1), ids: [1, 2] }))
    const wrapper = await mountDialog()

    expect(overlayUp(wrapper)).toBe(true)
    expect(wrapper.find('.el-dialog').text()).toContain('例行维护')
    expect(wrapper.find('.el-dialog').text()).toContain('新模型上线')
  })

  it('当天新发布的播报：不在账本里，轮询拉到后单独弹', async() => {
    localStorage.setItem(LEDGER_KEY, JSON.stringify({ day: dayOffset(0), ids: [1] }))
    mocks.listActiveBroadcasts.mockResolvedValue(activeList([maintenance]))
    const wrapper = await mountDialog()
    expect(overlayUp(wrapper)).toBe(false)

    // 5 分钟轮询的节拍在测试里等不起，直接驱动同一拍的事：store 再拉一次
    mocks.listActiveBroadcasts.mockResolvedValue(activeList([newModel, maintenance]))
    await useBroadcastStore().fetchActive()
    await flushPromises()

    expect(overlayUp(wrapper)).toBe(true)
    const dialog = wrapper.find('.el-dialog').text()
    expect(dialog).toContain('新模型上线')
    expect(dialog).not.toContain('例行维护')
  })

  it('关窗只留「确认」一条路：无右上叉，footer 也只有一枚按钮', async() => {
    const wrapper = await mountDialog()

    expect(wrapper.find('.el-dialog__headerbtn').exists()).toBe(false)
    expect(wrapper.findAll('.el-dialog__footer button').length).toBe(1)
  })
})
