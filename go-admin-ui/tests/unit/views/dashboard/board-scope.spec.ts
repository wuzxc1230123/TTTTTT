import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import BoardPanel from '@/views/dashboard/board/BoardPanel.vue'

/**
 * 供应商看板的收窄视图（方案决策点 D2）：信封里的 scoped/scope 落进组件，
 * 轮询把 scope 随 version 一起回传——渠道到达/离开站点而平台包未动时，
 * 服务端靠它整包重发而不是误判「无变化」。取数节奏本身在 board-polling。
 */

const mocks = vi.hoisted(() => ({ getBoard: vi.fn() }))

vi.mock('@/api/nasub', () => ({ getBoard: mocks.getBoard }))
vi.mock('@/views/dashboard/board/BoardChart.vue', () => ({
  default: { name: 'BoardChart', template: '<div class="board-chart-stub" />' }
}))

/** 管理员口径的整包回答（scoped/scope 缺省）。 */
const adminAt = (generatedAt: number) =>
  ({ data: { package: null, worker_stale: false, generated_at: generatedAt }})

/** 供应商口径：站点清单戳随信封下发。 */
const supplierAt = (generatedAt: number, scope: string) =>
  ({ data: { package: null, worker_stale: false, generated_at: generatedAt, scoped: true, scope }})

async function mountBoard() {
  const wrapper = mount(BoardPanel, { global: { plugins: [ElementPlus] }})
  await flushPromises()
  return wrapper
}

describe('BoardPanel 供应商视图的 scope 回传', () => {
  beforeEach(() => {
    mocks.getBoard.mockReset()
    mocks.getBoard.mockResolvedValue(adminAt(1000))
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('首拉不带 scope；信封发了 scope 之后轮询原样回传', async() => {
    const wrapper = await mountBoard()
    // 管理员口径：首拉与轮询都只有 version 一个参数位。
    expect(mocks.getBoard.mock.calls[0]).toEqual([undefined, undefined])

    wrapper.unmount()
    mocks.getBoard.mockReset()
    mocks.getBoard.mockResolvedValue(supplierAt(2000, '1,3'))
    const scoped = await mountBoard()
    expect(mocks.getBoard.mock.calls[0]).toEqual([undefined, undefined])

    vi.advanceTimersByTime(180_000)
    await flushPromises()
    const poll = mocks.getBoard.mock.calls[1]
    expect(poll[0]).toBe(2000)
    expect(poll[1]).toBe('1,3')
    scoped.unmount()
  })

  it('服务端没给 scope（管理员口径）时轮询不带该参数', async() => {
    const wrapper = await mountBoard()
    vi.advanceTimersByTime(180_000)
    await flushPromises()
    expect(mocks.getBoard.mock.calls[1]).toEqual([1000, undefined])
    wrapper.unmount()
  })
})
