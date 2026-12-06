import { describe, it, expect, vi, beforeAll, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { h, KeepAlive, nextTick, ref, type FunctionalComponent } from 'vue'
import ElementPlus from 'element-plus'
import BoardPanel from '@/views/dashboard/board/BoardPanel.vue'

/**
 * 工作台看板的取数节奏：首次进入整包取一次，之后每 3 分钟带 version 轻量
 * 轮询；页面隐藏不取、回到可见补一次；从 keep-alive 缓存回到首页时整包重
 * 取。轮询的可见性与缓存纪律在 useVisiblePolling（另有测试），这里钉的是
 * 看板接得对不对：哪一次该整包、哪一次该带 version。
 */

const mocks = vi.hoisted(() => ({ getBoard: vi.fn() }))

vi.mock('@/api/nasub', () => ({ getBoard: mocks.getBoard }))
// 图表是 echarts，与取数节奏无关
vi.mock('@/views/dashboard/board/BoardChart.vue', () => ({
  default: { name: 'BoardChart', template: '<div class="board-chart-stub" />' }
}))

const POLL_MS = 180_000

/** document.hidden is a read-only getter in jsdom; the tests set it directly. */
function setHidden(hidden: boolean) {
  Object.defineProperty(document, 'hidden', { value: hidden, configurable: true })
}

const visibilityChange = () => document.dispatchEvent(new Event('visibilitychange'))

/** What the site answers: an empty board stamped with the given version. */
const boardAt = (generatedAt: number) =>
  ({ data: { package: null, worker_stale: false, generated_at: generatedAt }})

/** The argument of each load so far: undefined = whole package, a number = the version short-circuit. */
const asks = () => mocks.getBoard.mock.calls.map(call => call[0])

async function mountBoard() {
  const wrapper = mount(BoardPanel, { global: { plugins: [ElementPlus] }})
  await flushPromises()
  return wrapper
}

describe('BoardPanel 取数节奏', () => {
  beforeAll(() => {
    if (!('ResizeObserver' in globalThis)) {
      globalThis.ResizeObserver = class {
        observe() { /* noop */ }
        unobserve() { /* noop */ }
        disconnect() { /* noop */ }
      }
    }
  })
  beforeEach(() => {
    mocks.getBoard.mockReset()
    mocks.getBoard.mockResolvedValue(boardAt(1000))
    // 只接管 interval：flushPromises 靠 setTimeout/setImmediate，保持真表
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    setHidden(false)
  })
  afterEach(() => {
    vi.useRealTimers()
    setHidden(false)
  })

  it('首次进入整包取一次，之后每拍带 version 轻量轮询', async() => {
    const wrapper = await mountBoard()
    expect(asks()).toEqual([undefined])

    vi.advanceTimersByTime(POLL_MS)
    await flushPromises()
    vi.advanceTimersByTime(POLL_MS)
    await flushPromises()
    expect(asks()).toEqual([undefined, 1000, 1000])
    wrapper.unmount()
  })

  it('页面隐藏时不取，回到可见立即带 version 补一次', async() => {
    const wrapper = await mountBoard()

    setHidden(true)
    vi.advanceTimersByTime(POLL_MS * 100)
    await flushPromises()
    expect(asks()).toEqual([undefined])

    setHidden(false)
    visibilityChange()
    await flushPromises()
    expect(asks()).toEqual([undefined, 1000])
    wrapper.unmount()
  })

  it('手动刷新按钮整包重取', async() => {
    const wrapper = await mountBoard()
    await wrapper.get('.board-toolbar .el-button').trigger('click')
    await flushPromises()
    expect(asks()).toEqual([undefined, undefined])
    wrapper.unmount()
  })

  it('从 keep-alive 缓存回到首页：离开期间不轮询，回来整包重取', async() => {
    const shown = ref(true)
    const Root: FunctionalComponent = () =>
      h(KeepAlive, null, { default: () => (shown.value ? h(BoardPanel) : null) })
    const wrapper = mount(Root, { global: { plugins: [ElementPlus] }})
    await flushPromises()
    expect(asks()).toEqual([undefined])

    // 去别的页面：这个组件只是 deactivated
    shown.value = false
    await nextTick()
    vi.advanceTimersByTime(POLL_MS * 100)
    await flushPromises()
    expect(asks()).toEqual([undefined])

    // 回到首页：整包重取（不带 version），随后照常轮询
    shown.value = true
    await nextTick()
    await flushPromises()
    expect(asks()).toEqual([undefined, undefined])

    vi.advanceTimersByTime(POLL_MS * 2)
    await flushPromises()
    expect(asks()).toEqual([undefined, undefined, 1000, 1000])
    wrapper.unmount()
  })
})
