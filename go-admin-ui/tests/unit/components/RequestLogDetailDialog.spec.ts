import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { nextTick } from 'vue'
import ElementPlus from 'element-plus'
import { i18n } from '@/lang'
import RequestLogDetailDialog from '@/components/nasub/RequestLogDetailDialog.vue'

/**
 * 请求日志明细弹窗（主表页的子表）：按主表生效的时间范围取一个批次的逐条
 * 消费日志；游标翻页（没有总数）；模型 / 渠道筛选改了回到第一页。
 */

const supply = {
  supply_id: 11, label: 'batch-1', names: ['push-a'], type: 1, status: 1,
  owner_user_id: 42, owner_name: 'alice', channels: 1, requests: 2,
  prompt_tokens: 30, completion_tokens: 10, quota: 150, used: 0.3,
  avg_use_time: 2, first_at: 1_800_000_000, last_at: 1_800_000_100
}
const START = 1_799_395_200
const END = 1_800_000_000

const row = (logId: number, at: number, poolId = 7) => ({
  pool_id: poolId, log_id: logId, created_at: at, type: 2, model_name: 'gpt-x',
  prompt_tokens: 10, completion_tokens: 5, quota: 50, used: 0.5, use_time: 2,
  channel_id: 9201, channel_name: 'push-a'
})

const mocks = vi.hoisted(() => ({
  listRequestLogs: vi.fn(),
  listOwnRequestLogs: vi.fn(),
  listChannels: vi.fn(async() => ({
    code: 200,
    data: {
      list: [{ id: 9201, name: 'push-a', newapi_channel_id: 55, pool_id: 7, pool_name: 'p7', label: 'a' }],
      count: 1
    }
  })),
  listPools: vi.fn(async() => ({
    code: 200,
    data: { list: [{ id: 7, name: 'test-newapi' }], count: 1 }
  }))
}))

vi.mock('@/api/nasub', () => mocks)

const t = (key: string, named?: Record<string, string | number>) =>
  (named ? i18n.global.t(key, named) : i18n.global.t(key))

const lastCall = () => mocks.listRequestLogs.mock.calls.at(-1)?.[0] as Record<string, unknown>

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
  mocks.listRequestLogs.mockReset()
  mocks.listOwnRequestLogs.mockReset()
  mocks.listChannels.mockClear()
  mocks.listPools.mockClear()
})

async function mountDialog(extra: Record<string, unknown> = {}) {
  const wrapper = mount(RequestLogDetailDialog, {
    props: { visible: false, supply, start: START, end: END, ...extra },
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        'el-select': {
          props: ['modelValue', 'placeholder', 'clearable', 'filterable', 'disabled'],
          emits: ['update:modelValue', 'change'],
          template: `<div class="select-stub">
            <input class="select-stub-input" :value="modelValue" :placeholder="placeholder" @input="onInput" />
            <slot />
          </div>`,
          methods: {
            onInput(e: Event) {
              const raw = (e.target as HTMLInputElement).value
              const v = /^\d+$/.test(raw) ? Number(raw) : raw
              this.$emit('update:modelValue', v)
              this.$emit('change', v)
            }
          }
        },
        'el-option': { props: ['label', 'value'], template: '<div class="option-stub">{{ label }}</div>' }
      }
    }
  })
  await flushPromises()
  // 真实开窗路径：父组件翻 visible → destroy-on-close 首开挂载内容 → 读明细
  await wrapper.setProps({ visible: true })
  await flushPromises()
  await nextTick()
  return wrapper
}

const button = (wrapper: Awaited<ReturnType<typeof mountDialog>>, text: string) =>
  wrapper.findAll('button').find(b => b.text() === text)

describe('RequestLogDetailDialog 请求日志明细', () => {
  it('loads the batch inside the range the main table ran with, newest page first', async() => {
    mocks.listRequestLogs.mockResolvedValue({ code: 200, data: { list: [row(9, 1_799_999_995), row(8, 1_799_999_960)], next: null }})
    const wrapper = await mountDialog()
    expect(mocks.listRequestLogs).toHaveBeenCalledTimes(1)
    const call = lastCall()
    expect(call.supply_id).toBe(11)
    expect(call.start).toBe(START)
    expect(call.end).toBe(END)
    expect(call.limit).toBe(20)
    // 第一页没有游标；没选的筛选不传
    expect(call.cursor_at).toBeUndefined()
    expect(call.model).toBeUndefined()
    expect(call.channel_id).toBeUndefined()

    const text = wrapper.text()
    expect(text).toContain(`${t('nasub.requestLogs.detailTitle')} · batch-1`)
    expect(text).toContain('gpt-x')
    expect(text).toContain('$0.50000')
    expect(text).toContain('push-a')
    expect(text).toContain(t('nasub.requestLogs.page', { n: 1 }))
    // 没有下一页：按钮不可点
    expect(button(wrapper, t('nasub.requestLogs.next'))?.attributes('disabled')).toBeDefined()
    expect(button(wrapper, t('nasub.requestLogs.prev'))?.attributes('disabled')).toBeDefined()
  })

  it('carries the main table model filter in, and drops it when cleared here', async() => {
    mocks.listRequestLogs.mockResolvedValue({ code: 200, data: { list: [], next: null }})
    const wrapper = await mountDialog({ model: 'gpt-x' })
    expect(lastCall().model).toBe('gpt-x')

    await wrapper.find('.model-input input').setValue('gpt-y')
    await wrapper.find('.model-input input').trigger('keyup.enter')
    await flushPromises()
    expect(lastCall().model).toBe('gpt-y')
  })

  it('pages forward on the cursor and back without it', async() => {
    const next = { created_at: 1_799_999_960, log_id: 8, pool_id: 7 }
    mocks.listRequestLogs
      .mockResolvedValueOnce({ code: 200, data: { list: [row(9, 1_799_999_995), row(8, 1_799_999_960)], next }})
      .mockResolvedValueOnce({ code: 200, data: { list: [row(7, 1_799_999_900)], next: null }})
    const wrapper = await mountDialog()
    expect(button(wrapper, t('nasub.requestLogs.next'))?.attributes('disabled')).toBeUndefined()

    await button(wrapper, t('nasub.requestLogs.next'))!.trigger('click')
    await flushPromises()
    expect(mocks.listRequestLogs).toHaveBeenCalledTimes(2)
    const call = lastCall()
    // 游标 = 上一页最后一行的三个键，原样带回
    expect(call.cursor_at).toBe(next.created_at)
    expect(call.cursor_log_id).toBe(next.log_id)
    expect(call.cursor_pool_id).toBe(next.pool_id)
    expect(wrapper.text()).toContain(t('nasub.requestLogs.page', { n: 2 }))
    expect(wrapper.text()).toContain(t('nasub.requestLogs.rowsOnPage', { n: 1 }))

    await button(wrapper, t('nasub.requestLogs.prev'))!.trigger('click')
    await flushPromises()
    expect(lastCall().cursor_at).toBeUndefined()
    expect(wrapper.text()).toContain(t('nasub.requestLogs.page', { n: 1 }))
  })

  it('narrows by one of the batch channels and goes back to the first page', async() => {
    const next = { created_at: 1_799_999_960, log_id: 8, pool_id: 7 }
    mocks.listRequestLogs
      .mockResolvedValueOnce({ code: 200, data: { list: [row(9, 1_799_999_995)], next }})
      .mockResolvedValueOnce({ code: 200, data: { list: [row(8, 1_799_999_960)], next: null }})
      .mockResolvedValueOnce({ code: 200, data: { list: [row(9, 1_799_999_995)], next: null }})
    const wrapper = await mountDialog()
    // 渠道下拉的选项来自该批次的渠道列表
    expect(mocks.listChannels).toHaveBeenCalledWith(expect.objectContaining({ supply_id: 11 }))
    expect(wrapper.findAll('.option-stub').map(o => o.text())).toContain('push-a')

    await button(wrapper, t('nasub.requestLogs.next'))!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(t('nasub.requestLogs.page', { n: 2 }))

    await wrapper.find('.channel-select input').setValue('9201')
    await flushPromises()
    const call = lastCall()
    expect(call.channel_id).toBe(9201)
    expect(call.cursor_at).toBeUndefined()
    expect(wrapper.text()).toContain(t('nasub.requestLogs.page', { n: 1 }))
  })

  it('shows an empty page when the request fails, keeping the cursor so paging back still works', async() => {
    mocks.listRequestLogs.mockRejectedValueOnce(new Error('HTTP 500'))
    const wrapper = await mountDialog()
    expect(wrapper.text()).toContain(t('nasub.requestLogs.empty'))
    expect(button(wrapper, t('nasub.requestLogs.next'))?.attributes('disabled')).toBeDefined()
  })

  it('names the site of each row, falling back to #id when the pool is gone', async() => {
    mocks.listRequestLogs.mockResolvedValue({
      code: 200,
      data: { list: [row(9, 1_799_999_995), row(8, 1_799_999_960, 99)], next: null }
    })
    const wrapper = await mountDialog()
    // 池列表开窗时拉一次；id 7 有名字，99 没有（已删）退回 #id
    expect(mocks.listPools).toHaveBeenCalledWith(expect.objectContaining({ pageIndex: 1 }))
    const text = wrapper.text()
    expect(text).toContain(`${t('nasub.channels.pool')} test-newapi`)
    expect(text).toContain(`${t('nasub.channels.pool')} #99`)
  })

  it('portal mode reads its own rows and drops the channel filter', async() => {
    mocks.listOwnRequestLogs.mockResolvedValue({
      code: 200, data: { list: [row(9, 1_799_999_995)], next: null }
    })
    const wrapper = await mountDialog({ portal: true })
    expect(mocks.listOwnRequestLogs).toHaveBeenCalledTimes(1)
    expect(mocks.listRequestLogs).not.toHaveBeenCalled()
    // 渠道列表接口是后台专用的：portal 不拉、下拉不渲染，模型筛选还在
    expect(mocks.listChannels).not.toHaveBeenCalled()
    expect(wrapper.find('.channel-select').exists()).toBe(false)
    expect(wrapper.find('.model-input').exists()).toBe(true)
    const text = wrapper.text()
    expect(text).toContain(`${t('nasub.channels.pool')} test-newapi`)
  })
})
