import { describe, it, expect, vi, beforeAll, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { h, nextTick, resolveComponent, type Slot } from 'vue'
import ElementPlus from 'element-plus'
import ProTable from '@/components/ProTable/index.vue'
import type { UseTableReturn } from '@/composables/useTable'

/**
 * 动作列数量定则：不超过三枚全部行内平铺；多于三枚前三枚行内、其余收进
 * 「更多」——形态只看数量，不看宽窄（列宽由 ProTable 按各行实测自适应，
 * 行内前缀永远放得下）。jsdom 没有布局，把 offsetWidth/clientWidth 桩成
 * 两档来驱动判定。
 */

type Row = { id: number; name: string }

const rows: Row[] = [
  { id: 1, name: 'gys' },
  { id: 2, name: 'zgys' }
]

const makeTable = (): UseTableReturn<Row, Record<string, never>> => ({
  rows, total: rows.length, loading: false,
  query: { pageIndex: 1, pageSize: 10 } as never,
  selection: [], selectedIds: [], single: true, multiple: true,
  getList: vi.fn(async() => {}), search: vi.fn(async() => {}),
  resetQuery: vi.fn(async() => {}),
  handleSelectionChange: vi.fn(),
  handleSortChange: vi.fn(async() => {}),
  handlePagination: vi.fn(async() => {})
})

beforeAll(() => {
  if (!('ResizeObserver' in globalThis)) {
    globalThis.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    }
  }
  // jsdom 没有 matchMedia（useNarrowScreen 要用）；桌面宽度，走表格布局。
  if (!window.matchMedia) {
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: (media: string) => ({
        matches: false, media, onchange: null,
        addEventListener: vi.fn(), removeEventListener: vi.fn(),
        addListener: vi.fn(), removeListener: vi.fn(),
        dispatchEvent: vi.fn()
      })
    })
  }
})

/**
 * 桩出布局：动作列 .cell 可用 280px；按钮宽按档位给（放不下 100px，
 * 放得下 40px）；「更多」触发器 60px。
 */
const setButtonMetrics = (mode: 'overflow' | 'fit', cellWidth = 280) => {
  const buttonW = mode === 'overflow' ? 100 : 40
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
    configurable: true,
    get(this: HTMLElement) { return this.classList.contains('cell') ? cellWidth : 100 }
  })
  Object.defineProperty(HTMLElement.prototype, 'offsetWidth', {
    configurable: true,
    get(this: HTMLElement) {
      if (this.classList.contains('el-button')) return buttonW
      if (this.classList.contains('pro-table__actions-more')) return 60
      return 0
    }
  })
}

const LABELS = ['渠道管理', '折扣', '修改', '登记结账']

const mountTable = async(buttonCount = LABELS.length) => {
  const spy = vi.fn()
  /** 行内动作按钮：和页面写法同款（link + 点击回调），回调进 spy 断言。 */
  const actionButton = (label: string) => (scope: { row: Row }) =>
    h(resolveComponent('el-button'), { link: true, type: 'primary', onClick: () => spy(scope.row) }, () => label)

  const wrapper = mount(ProTable, {
    // paginated off: jsdom 里 Pagination 的页码 el-select 量宽会递归刷屏，与本用例无关
    // mount 的 props 类型不透传组件泛型，这里放宽到约束本身
    props: { table: makeTable() as unknown as UseTableReturn<object, object>, rowKey: 'id', actionsWidth: 280, card: false, paginated: false },
    global: {
      plugins: [ElementPlus],
      stubs: { teleport: true }
    },
    slots: {
      default: () => h(resolveComponent('el-table-column'), { label: '账号', prop: 'name' }),
      actions: ((scope: { row: Row }) =>
        LABELS.slice(0, buttonCount).map(label => actionButton(label)(scope))
      ) as Slot
    }
  })
  await flushPromises()
  await nextTick()
  return { wrapper, spy }
}

describe('ProTable 动作列数量定则收纳', () => {
  beforeEach(() => setButtonMetrics('overflow'))
  afterEach(() => {
    Reflect.deleteProperty(HTMLElement.prototype, 'offsetWidth')
    Reflect.deleteProperty(HTMLElement.prototype, 'clientWidth')
  })

  it('多于三枚：前三枚行内，其余收进「更多」', async() => {
    const { wrapper } = await mountTable(4)
    const cell = wrapper.find('.el-table__body-wrapper .pro-table__actions-cell')
    const row = cell.find('.pro-table__actions-row')
    expect(row.text()).toContain('渠道管理')
    expect(row.text()).toContain('修改')
    expect(row.text()).not.toContain('登记结账')
    expect(wrapper.find('.pro-table__actions-cell > .pro-table__actions-more').exists()).toBe(true)
    wrapper.unmount()
  })

  it('点开「更多」：装不下的动作都在弹层里，点动作执行并收起', async() => {
    const { wrapper, spy } = await mountTable(4)
    await wrapper.find('.pro-table__actions-cell > .pro-table__actions-more').trigger('click')
    await nextTick()

    const flyout = wrapper.find('.pro-table__actions-flyout')
    expect(flyout.exists()).toBe(true)
    expect(flyout.text()).toContain('登记结账')

    await flyout.find('.el-button').trigger('click')
    await nextTick()
    expect(spy).toHaveBeenCalledTimes(1)
    // 点过动作就收起：弹层与遮罩都不该挂着
    expect(wrapper.find('.pro-table__actions-flyout').exists()).toBe(false)
    wrapper.unmount()
  })

  it('不超过三枚：无论量出来放不放得下都全部行内，不出「更多」', async() => {
    // 150px 的单元格装不下两枚 100px 的按钮也照平铺：列宽自适应兜底，
    // 形态只由数量决定——短行永远不出菜单（jsdom 量出「放不下」也正是
    // 旧口径在这里全行内硬挤、把「更多」裁成「更」的那口锅）
    setButtonMetrics('overflow', 150)
    const { wrapper } = await mountTable(2)
    const cell = wrapper.find('.el-table__body-wrapper .pro-table__actions-cell')
    const row = cell.find('.pro-table__actions-row')
    expect(row.text()).toContain('渠道管理')
    expect(row.text()).toContain('折扣')
    expect(wrapper.find('.pro-table__actions-cell > .pro-table__actions-more').exists()).toBe(false)
    wrapper.unmount()
  })

  it('四枚且全放得下：仍按数量收——前三枚行内，第四枚进「更多」', async() => {
    setButtonMetrics('fit')
    const { wrapper, spy } = await mountTable(4)
    const cell = wrapper.find('.el-table__body-wrapper .pro-table__actions-cell')
    const row = cell.find('.pro-table__actions-row')
    expect(row.text()).toContain('修改')
    expect(row.text()).not.toContain('登记结账')
    expect(wrapper.find('.pro-table__actions-cell > .pro-table__actions-more').exists()).toBe(true)
    await row.find('.el-button').trigger('click')
    expect(spy).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })
})
