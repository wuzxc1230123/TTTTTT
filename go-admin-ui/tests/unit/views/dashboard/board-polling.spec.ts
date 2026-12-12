import { describe, it, expect, vi, beforeAll, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { h, KeepAlive, nextTick, ref, type FunctionalComponent } from 'vue'
import ElementPlus from 'element-plus'
import BoardPanel from '@/views/dashboard/board/BoardPanel.vue'

/**
 * 控制台本地统计的取数节奏：接口现查本地库、响应小，不再有版本短路——
 * 每一次（首挂、节拍、手动刷新、keep-alive 回来）都是整包取。轮询的可见
 * 性与缓存纪律在 useVisiblePolling（另有测试），这里钉的是看板接得对不
 * 对：页面隐藏停、回来补、缓存回来重取。
 */

const mocks = vi.hoisted(() => ({ getBoardStats: vi.fn() }))

vi.mock('@/api/nasub', () => ({ getBoardStats: mocks.getBoardStats }))

const POLL_MS = 180_000

/** document.hidden is a read-only getter in jsdom; the tests set it directly. */
function setHidden(hidden: boolean) {
  Object.defineProperty(document, 'hidden', { value: hidden, configurable: true })
}

const visibilityChange = () => document.dispatchEvent(new Event('visibilitychange'))

/** What the API answers: an all-zero local stats package. */
const statsAt = () =>
  ({
    data: {
      keys: { total: 0, enabled: 0, disabled: 0 },
      usage: {
        requests: 0, tokens: 0, quota_usd: 0,
        tokens_total: 0, quota_usd_total: 0, series: [], daily: []
      }
    }
  })

const calls = () => mocks.getBoardStats.mock.calls.length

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
    mocks.getBoardStats.mockReset()
    mocks.getBoardStats.mockResolvedValue(statsAt())
    // 只接管 interval：flushPromises 靠 setTimeout/setImmediate，保持真表
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    setHidden(false)
  })
  afterEach(() => {
    vi.useRealTimers()
    setHidden(false)
  })

  it('首次进入取一次，之后每拍整包轮询', async() => {
    const wrapper = await mountBoard()
    expect(calls()).toBe(1)

    vi.advanceTimersByTime(POLL_MS)
    await flushPromises()
    vi.advanceTimersByTime(POLL_MS)
    await flushPromises()
    expect(calls()).toBe(3)
    wrapper.unmount()
  })

  it('页面隐藏时不取，回到可见立即补一次', async() => {
    const wrapper = await mountBoard()

    setHidden(true)
    vi.advanceTimersByTime(POLL_MS * 100)
    await flushPromises()
    expect(calls()).toBe(1)

    setHidden(false)
    visibilityChange()
    await flushPromises()
    expect(calls()).toBe(2)
    wrapper.unmount()
  })

  it('手动刷新按钮重取一次', async() => {
    const wrapper = await mountBoard()
    await wrapper.get('.board-toolbar .el-button').trigger('click')
    await flushPromises()
    expect(calls()).toBe(2)
    wrapper.unmount()
  })

  it('从 keep-alive 缓存回到首页：离开期间不轮询，回来重取', async() => {
    const shown = ref(true)
    const Root: FunctionalComponent = () =>
      h(KeepAlive, null, { default: () => (shown.value ? h(BoardPanel) : null) })
    const wrapper = mount(Root, { global: { plugins: [ElementPlus] }})
    await flushPromises()
    expect(calls()).toBe(1)

    // 去别的页面：这个组件只是 deactivated
    shown.value = false
    await nextTick()
    vi.advanceTimersByTime(POLL_MS * 100)
    await flushPromises()
    expect(calls()).toBe(1)

    // 回到首页：重取一次，随后照常轮询
    shown.value = true
    await nextTick()
    await flushPromises()
    expect(calls()).toBe(2)

    vi.advanceTimersByTime(POLL_MS * 2)
    await flushPromises()
    expect(calls()).toBe(4)
    wrapper.unmount()
  })
})
