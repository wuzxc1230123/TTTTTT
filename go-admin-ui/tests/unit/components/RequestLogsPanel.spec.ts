import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { nextTick } from 'vue'
import ElementPlus from 'element-plus'
import { i18n } from '@/lang'
import RequestLogsPanel from '@/components/nasub/RequestLogsPanel.vue'

/**
 * 供货管理「请求日志」页的主表面板：默认按整段保留期（最近 15 天）查，时间
 * 范围与筛选原样传给后端；点批次把「列表实际生效的」时间范围与模型交给明细
 * 弹窗。ProTable 与明细弹窗打桩，API 打桩——本 spec 只验证面板自己的职责。
 */

const page = {
  code: 200,
  data: {
    list: [
      {
        supply_id: 11, label: 'batch-1', names: ['push-a', 'push-b'], type: 1, status: 1,
        owner_user_id: 42, owner_name: 'alice', channels: 2, requests: 15,
        prompt_tokens: 1000, completion_tokens: 500, quota: 3_000_000, used: 1.2,
        avg_use_time: 3, first_at: 1_800_000_000, last_at: 1_800_004_200
      }
    ],
    count: 1,
    total: {
      supplies: 1, channels: 2, requests: 15, prompt_tokens: 1000, completion_tokens: 500,
      quota: 3_000_000, used: 1.2
    },
    start: 1_799_395_200, end: 1_800_000_000, by_model: false
  }
}

const mocks = vi.hoisted(() => ({
  listRequestLogSupplies: vi.fn<(params: Record<string, unknown>) => Promise<typeof page>>(async() => page),
  listOwnRequestLogSupplies: vi.fn<(params: Record<string, unknown>) => Promise<typeof page>>(async() => page),
  listRequestLogs: vi.fn(async() => ({ code: 200, data: { list: [], next: null }})),
  listSuppliers: vi.fn(async() => ({
    code: 200,
    data: {
      list: [{ userId: 42, username: 'alice', nickName: 'Alice', level: 1 }],
      count: 1
    }
  })),
  listChannels: vi.fn(async() => ({ code: 200, data: { list: [], count: 0 }}))
}))

vi.mock('@/api/nasub', () => mocks)

const t = (key: string, named?: Record<string, string | number>) =>
  (named ? i18n.global.t(key, named) : i18n.global.t(key))

const day = 86400
const lastCall = () => mocks.listRequestLogSupplies.mock.calls.at(-1)?.[0] as Record<string, unknown>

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
  mocks.listRequestLogSupplies.mockReset().mockResolvedValue(page)
  mocks.listOwnRequestLogSupplies.mockReset().mockResolvedValue(page)
  mocks.listSuppliers.mockClear()
  openEvents.length = 0
})

const openEvents: unknown[][] = []

async function mountPanel(extraProps: Record<string, unknown> = {}) {
  const wrapper = mount(RequestLogsPanel, {
    props: extraProps,
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        // ProTable 打桩：search/toolbar/footer 照常渲染，default 槽包进真 el-table
        ProTable: {
          props: ['table'],
          template: `<div class="protable-stub"><slot name="search" /><slot name="toolbar" /><el-table :data="table.rows"><slot /></el-table><slot name="footer" /></div>`
        },
        // 明细弹窗不在本测范围，只记下它收到的开窗条件
        RequestLogDetailDialog: {
          props: ['visible', 'supply', 'start', 'end', 'model'],
          template: '<div class="dialog-stub" />',
          watch: {
            visible(v: boolean) {
              if (v) openEvents.push([this.supply, this.start, this.end, this.model])
            }
          }
        },
        // 真 el-date-picker / el-select 在 jsdom 里跑不起来（弹层与尺寸观察链）；
        // 日期桩只暴露 v-model，让 spec 直接改范围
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

describe('RequestLogsPanel 请求日志主表', () => {
  it('opens on the whole retention (the last 15 days) and asks with the range plus paging', async() => {
    const before = Math.floor(Date.now() / 1000)
    await mountPanel()
    expect(mocks.listRequestLogSupplies).toHaveBeenCalledTimes(1)
    const call = lastCall()
    expect(Number(call.end) - Number(call.start)).toBe(15 * day)
    expect(Number(call.end)).toBeGreaterThanOrEqual(before)
    expect(call.pageIndex).toBe(1)
    // 没选的筛选不传
    expect(call.user_id).toBeUndefined()
    expect(call.label).toBeUndefined()
    expect(call.model).toBeUndefined()
  })

  it('renders one row per batch with its numbers and the totals of the filter', async() => {
    const wrapper = await mountPanel()
    const text = wrapper.text()
    expect(text).toContain('batch-1')
    expect(text).toContain('push-a')
    expect(text).toContain(t('nasub.supplies.andMore', { n: 1 }))
    expect(text).toContain('alice')
    expect(text).toContain('$1.20000')
    expect(text).toContain('3.00')
    // 页脚合计是筛选结果的全部，不是本页
    expect(text).toContain(t('nasub.requestLogs.summary', {
      supplies: '1', requests: '15', prompt: '1,000', completion: '500', used: '1.20000'
    }))
    expect(text).toContain(t('nasub.requestLogs.rangeHint'))
  })

  it('sends the person, the batch label and the model as filters', async() => {
    const wrapper = await mountPanel()
    const vm = wrapper.vm as unknown as {
      table: { query: Record<string, unknown>; search: () => Promise<void> }
    }
    vm.table.query.user_id = 42
    vm.table.query.label = 'batch'
    vm.table.query.model = ' gpt-x '
    vm.table.query.status = 2
    await vm.table.search()
    await flushPromises()
    const call = lastCall()
    expect(call.user_id).toBe(42)
    expect(call.label).toBe('batch')
    expect(call.model).toBe('gpt-x')
    expect(call.status).toBe(2)
  })

  it('hands the batch the range and the model the list actually ran with', async() => {
    // 这一轮站点答「按模型汇总」：页脚随之挂标记
    mocks.listRequestLogSupplies.mockResolvedValue({ ...page, data: { ...page.data, by_model: true }})
    const wrapper = await mountPanel()
    const vm = wrapper.vm as unknown as {
      table: { query: Record<string, unknown>; search: () => Promise<void> }
      openDetail: (row: unknown) => void
    }
    vm.table.query.model = 'gpt-x'
    await vm.table.search()
    await flushPromises()
    vm.openDetail(page.data.list[0])
    await nextTick()
    expect(openEvents).toHaveLength(1)
    const [supply, start, end, model] = openEvents[0] as [typeof page.data.list[0], number, number, string]
    expect(supply.supply_id).toBe(11)
    expect(end - start).toBe(15 * day)
    expect(model).toBe('gpt-x')
    expect(wrapper.text()).toContain(t('nasub.requestLogs.byModel', { model: 'gpt-x' }))
    mocks.listRequestLogSupplies.mockResolvedValue(page)
  })

  it('narrows a range wider than the cap to the cap, ending where it ended', async() => {
    const wrapper = await mountPanel()
    const vm = wrapper.vm as unknown as {
      range: [number, number]
      onRangeChange: () => void
      table: { query: Record<string, unknown>; search: () => Promise<void> }
    }
    const end = 1_800_000_000
    vm.range = [end - 40 * day, end]
    vm.onRangeChange()
    await flushPromises()
    const call = lastCall()
    expect(Number(call.end)).toBe(end)
    expect(Number(call.start)).toBe(end - 15 * day)
  })

  it('keeps the same cap when filtering by model', async() => {
    // 上限只有一个数：按模型不再收窄，整段保留期照旧一次查得完
    const wrapper = await mountPanel()
    const vm = wrapper.vm as unknown as {
      range: [number, number]
      onModelSearch: () => void
      table: { query: Record<string, unknown>; search: () => Promise<void> }
    }
    const end = 1_800_000_000
    vm.table.query.model = 'gpt-x'
    vm.range = [end - 15 * day, end]
    vm.onModelSearch()
    await flushPromises()
    const call = lastCall()
    expect(Number(call.start)).toBe(end - 15 * day)
    expect(Number(call.end)).toBe(end)
    expect(call.model).toBe('gpt-x')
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

  it('portal mode reads its own supplies and drops the owner filter and account list', async() => {
    const wrapper = await mountPanel({ portal: true })
    expect(mocks.listOwnRequestLogSupplies).toHaveBeenCalledTimes(1)
    expect(mocks.listRequestLogSupplies).not.toHaveBeenCalled()
    // 供应商只见自己：归属人筛选（含账号下拉）不渲染、账号表不拉
    expect(mocks.listSuppliers).not.toHaveBeenCalled()
    expect(wrapper.text()).not.toContain(t('nasub.requestLogs.ownerPh'))
    const call = mocks.listOwnRequestLogSupplies.mock.calls.at(-1)?.[0] as Record<string, unknown>
    expect(Number(call.end) - Number(call.start)).toBe(15 * day)
  })
})
