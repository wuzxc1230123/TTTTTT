import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { nextTick } from 'vue'
import ElementPlus from 'element-plus'
import { i18n } from '@/lang'
import RequestLogsPanel from '@/components/nasub/RequestLogsPanel.vue'

/**
 * 供货管理「请求日志」面板：布局与「操作日志」页同一副 ProTable 骨架，直接
 * 平铺读明细——默认按整段保留期（最近 15 天）查，筛选原样传给后端，游标
 * 翻页（没有总数，ProTable 自带页码器关闭）。真 el-table 渲染行；日期 /
 * 下拉打桩（弹层与尺寸观察链在 jsdom 里跑不起来），API 打桩——本 spec 只
 * 验证面板自己的职责。
 */

const row = (logId: number, at: number, supplyId = 11) => ({
  pool_id: 7, log_id: logId, created_at: at, type: 2, model_name: 'gpt-x',
  prompt_tokens: 10, completion_tokens: 5, quota: 50, used: 0.5, use_time: 2,
  channel_id: 9201, channel_name: 'push-a',
  supply_id: supplyId, supply_label: supplyId === 11 ? 'batch-1' : 'batch-2',
  group_name: '', owner_user_id: 42, owner_name: 'alice'
})

const day = 86400
const mocks = vi.hoisted(() => ({
  listRequestLogs: vi.fn(),
  listOwnRequestLogs: vi.fn()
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
  mocks.listRequestLogs.mockReset().mockResolvedValue({ code: 200, data: { list: [], next: null }})
  mocks.listOwnRequestLogs.mockReset().mockResolvedValue({ code: 200, data: { list: [], next: null }})
})

async function mountPanel(extraProps: Record<string, unknown> = {}) {
  const wrapper = mount(RequestLogsPanel, {
    props: extraProps,
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        // ProTable 打桩：search/toolbar/footer 照常渲染，default 槽包进真 el-table，
        // empty 槽转给 el-table（无数据时才出）
        ProTable: {
          props: ['table', 'paginated', 'rowKey'],
          template: `<div class="protable-stub"><slot name="search" /><slot name="toolbar" /><el-table :data="table.rows"><slot /><template #empty><slot name="empty" /></template></el-table><slot name="footer" /></div>`
        },
        // 真 el-date-picker / el-select 在 jsdom 里跑不起来（弹层与尺寸观察链）；
        // 日期桩只暴露 v-model，让 spec 直接改范围；下拉桩把输入当值回吐
        'el-date-picker': {
          props: ['modelValue', 'type', 'valueFormat', 'clearable', 'disabledDate'],
          emits: ['update:modelValue', 'change'],
          template: '<div class="date-stub" />'
        },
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
  await nextTick()
  return wrapper
}

const button = (wrapper: Awaited<ReturnType<typeof mountPanel>>, text: string) =>
  wrapper.findAll('button').find(b => b.text() === text)

describe('RequestLogsPanel 请求日志（平铺明细）', () => {
  it('opens on the whole retention (the last 15 days) with the default page size', async() => {
    const before = Math.floor(Date.now() / 1000)
    mocks.listRequestLogs.mockResolvedValue({ code: 200, data: { list: [row(9, 1_799_999_995)], next: null }})
    await mountPanel()
    expect(mocks.listRequestLogs).toHaveBeenCalledTimes(1)
    const call = lastCall()
    expect(Number(call.end) - Number(call.start)).toBe(15 * day)
    expect(Number(call.end)).toBeGreaterThanOrEqual(before)
    expect(call.limit).toBe(20)
    // 第一页没有游标；归属人筛选已删，任何模式都不传 user_id；没选的不传
    expect(call.cursor_at).toBeUndefined()
    expect(call.user_id).toBeUndefined()
    expect(call.label).toBeUndefined()
    expect(call.model).toBeUndefined()
  })

  it('renders one row per consume log with its batch, numbers and owner', async() => {
    mocks.listRequestLogs.mockResolvedValue({
      code: 200, data: { list: [row(9, 1_799_999_995), row(8, 1_799_999_960, 12)], next: null }
    })
    const wrapper = await mountPanel()
    const text = wrapper.text()
    // 批次名称列：标识 + #id；模型、合并的 Tokens、额度、归属人
    expect(text).toContain('batch-1')
    expect(text).toContain('batch-2')
    expect(text).toContain('#12')
    expect(text).toContain('gpt-x')
    expect(text).toContain('10 / 5')
    expect(text).toContain('$0.50000')
    expect(text).toContain('alice')
    expect(text).toContain(t('nasub.requestLogs.rangeHint'))
  })

  it('sends the batch label and the model as filters, trimmed, back on page 1', async() => {
    const wrapper = await mountPanel()
    const vm = wrapper.vm as unknown as {
      table: { query: Record<string, unknown>; search: () => Promise<void> }
    }
    vm.table.query.label = ' batch '
    vm.table.query.model = ' gpt-x '
    await vm.table.search()
    await flushPromises()
    const call = lastCall()
    expect(call.user_id).toBeUndefined()
    expect(call.label).toBe('batch')
    expect(call.model).toBe('gpt-x')
    // 新查询回到第一页：没有游标
    expect(call.cursor_at).toBeUndefined()
  })

  it('pages forward on the cursor and back without it', async() => {
    const next = { created_at: 1_799_999_960, log_id: 8, pool_id: 7 }
    mocks.listRequestLogs
      .mockResolvedValueOnce({ code: 200, data: { list: [row(9, 1_799_999_995), row(8, 1_799_999_960)], next }})
      .mockResolvedValueOnce({ code: 200, data: { list: [row(7, 1_799_999_900)], next: null }})
    const wrapper = await mountPanel()
    expect(button(wrapper, t('nasub.requestLogs.next'))?.attributes('disabled')).toBeUndefined()
    expect(button(wrapper, t('nasub.requestLogs.prev'))?.attributes('disabled')).toBeDefined()

    await button(wrapper, t('nasub.requestLogs.next'))!.trigger('click')
    await flushPromises()
    expect(mocks.listRequestLogs).toHaveBeenCalledTimes(2)
    const call = lastCall()
    // 游标 = 上一页最后一行的三个键，原样带回；查询条件没变才推进游标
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

  it('treats a changed filter as a new query even after paging', async() => {
    const next = { created_at: 1_799_999_960, log_id: 8, pool_id: 7 }
    mocks.listRequestLogs
      .mockResolvedValueOnce({ code: 200, data: { list: [row(9, 1_799_999_995)], next }})
      .mockResolvedValue({ code: 200, data: { list: [], next: null }})
    const wrapper = await mountPanel()
    const vm = wrapper.vm as unknown as {
      table: { query: Record<string, unknown>; search: () => Promise<void>; getList: () => Promise<void> }
    }
    await button(wrapper, t('nasub.requestLogs.next'))!.trigger('click')
    await flushPromises()
    expect(lastCall().cursor_at).toBe(next.created_at)

    // 条件没变时再取一次（翻页路径）仍带着游标；条件一变（新查询）就回第一页
    await vm.table.getList()
    await flushPromises()
    expect(lastCall().cursor_at).toBe(next.created_at)
    vm.table.query.model = 'gpt-x'
    await vm.table.search()
    await flushPromises()
    expect(lastCall().cursor_at).toBeUndefined()
    expect(lastCall().model).toBe('gpt-x')
  })

  it('narrows a range wider than the cap to the cap, ending where it ended', async() => {
    const wrapper = await mountPanel()
    const vm = wrapper.vm as unknown as {
      range: [number, number]
      onRangeChange: () => void
    }
    const end = 1_800_000_000
    vm.range = [end - 40 * day, end]
    vm.onRangeChange()
    await flushPromises()
    const call = lastCall()
    expect(Number(call.end)).toBe(end)
    expect(Number(call.start)).toBe(end - 15 * day)
  })

  it('refuses dates before the retention and after today in the picker', async() => {
    // 选得到的范围不会超过上限：保留期之前的日期在选择器里就是灰的
    const wrapper = await mountPanel()
    const vm = wrapper.vm as unknown as { disabledDate: (d: Date) => boolean }
    const now = Date.now()
    expect(vm.disabledDate(new Date(now - 16 * day * 1000))).toBe(true)
    expect(vm.disabledDate(new Date(now - 14 * day * 1000))).toBe(false)
    expect(vm.disabledDate(new Date(now + day * 1000))).toBe(true)
  })

  it('shows an empty page when the request fails, keeping the cursor so paging back still works', async() => {
    mocks.listRequestLogs.mockRejectedValueOnce(new Error('HTTP 500'))
    const wrapper = await mountPanel()
    expect(wrapper.text()).toContain(t('nasub.requestLogs.empty'))
    expect(button(wrapper, t('nasub.requestLogs.next'))?.attributes('disabled')).toBeDefined()
    expect(button(wrapper, t('nasub.requestLogs.prev'))?.attributes('disabled')).toBeDefined()
  })

  it('portal mode reads its own endpoint with the same filters', async() => {
    mocks.listOwnRequestLogs.mockResolvedValue({
      code: 200, data: { list: [row(9, 1_799_999_995)], next: null }
    })
    const wrapper = await mountPanel({ portal: true })
    expect(mocks.listOwnRequestLogs).toHaveBeenCalledTimes(1)
    expect(mocks.listRequestLogs).not.toHaveBeenCalled()
    const call = mocks.listOwnRequestLogs.mock.calls.at(-1)?.[0] as Record<string, unknown>
    expect(Number(call.end) - Number(call.start)).toBe(15 * day)
    // 行照常渲染：归属人列在（工作台的可见面是调用者的家族，服务端定）
    expect(wrapper.text()).toContain('alice')
  })
})
