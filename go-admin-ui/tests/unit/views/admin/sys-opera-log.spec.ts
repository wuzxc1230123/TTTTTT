import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus from 'element-plus'
import OperLogPage from '@/views/admin/sys-opera-log/index.vue'

/**
 * 操作日志页（系统管理 → 操作日志）：只读审计清单 + 行内详情弹窗。请求体
 * 在 Go 写入侧已打码，这里锁的是页面口径：首拉与筛选的请求参数、成功/失
 * 败状态、详情弹窗直接读行内字段。
 */

const mocks = vi.hoisted(() => ({
  listSysOperaLog: vi.fn()
}))

vi.mock('@/api/admin/sys-opera-log', () => ({
  listSysOperaLog: mocks.listSysOperaLog
}))

const rows = [
  {
    id: 1,
    operName: 'admin',
    requestMethod: 'POST',
    operUrl: '/api/v1/sys-user',
    operIp: '127.0.0.1',
    status: '1',
    operTime: '2026-12-11T09:00:00+08:00',
    operParam: '{"username":"u1","password":"******"}',
    jsonResult: '{"code":200}',
    latencyTime: '12.5ms',
    userAgent: 'vitest'
  },
  {
    id: 2,
    operName: 'gys',
    requestMethod: 'DELETE',
    operUrl: '/api/v1/nasub/supply/9',
    operIp: '10.0.0.8',
    status: '2',
    operTime: '2026-12-11T09:05:00+08:00',
    operParam: '',
    jsonResult: '',
    latencyTime: '1.2s',
    userAgent: 'vitest'
  }
]

beforeAll(() => {
  // jsdom 没有 ResizeObserver（el-table 挂载时要观察容器）
  if (!('ResizeObserver' in globalThis)) {
    globalThis.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    }
  }
  // jsdom 也没有 matchMedia（ProTable 的窄屏换卡片判断要用）
  if (typeof globalThis.matchMedia !== 'function') {
    globalThis.matchMedia = (query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener() { /* noop */ },
      removeEventListener() { /* noop */ },
      addListener() { /* noop */ },
      removeListener() { /* noop */ },
      dispatchEvent() { return false }
    }) as unknown as MediaQueryList
  }
})

beforeEach(() => {
  vi.clearAllMocks()
  setActivePinia(createPinia())
  mocks.listSysOperaLog.mockResolvedValue({
    code: 200,
    msg: '查询成功',
    data: { list: rows, count: rows.length }
  })
})

async function mountPage() {
  const wrapper = mount(OperLogPage, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        // el-select 在 jsdom 下递归自更新（布局观察循环），状态过滤又不
        // 在本 spec 的射程内，stub 掉换稳定挂载（同 ModelConfigPanel.spec）
        'el-select': true,
        'el-option': true
      }
    }
  })
  await flushPromises()
  return wrapper
}

/**
 * 行内的「详情」按钮。行里同名按钮有两枚：操作列真按钮在前，操作列组件的
 * flyout ghost 副本在后——取第一枚，别点副本。
 */
function rowDetailButton(wrapper: ReturnType<typeof mount>, rowIndex: number) {
  return wrapper.findAll('.el-table__row')[rowIndex]
    .findAll('button')
    .find(b => b.text() === '详情')!
}

describe('SysOperaLogManage 操作日志页', () => {
  it('挂载首拉带分页参数，两行都渲染（时间到秒）', async() => {
    const wrapper = await mountPage()

    expect(mocks.listSysOperaLog).toHaveBeenCalledTimes(1)
    expect(mocks.listSysOperaLog.mock.calls[0][0]).toMatchObject({ pageIndex: 1, pageSize: 10 })

    const text = wrapper.text()
    expect(text).toContain('admin')
    expect(text).toContain('/api/v1/nasub/supply/9')
    expect(text).toContain('12.5ms')
    expect(text).toContain('2026-12-11 09:00:00')
  })

  it('成功/失败状态各成 tag，失败不是成功色', async() => {
    const wrapper = await mountPage()

    // 每行两枚 tag：MethodTag 在前、状态 tag 在后
    const rowTags = wrapper.findAll('.el-table__row').map(r => r.findAll('.el-tag'))
    expect(rowTags[0][1].text()).toBe('成功')
    expect(rowTags[1][1].text()).toBe('失败')
    expect(rowTags[1][1].classes().join(' ')).toContain('danger')
  })

  it('筛选后搜索，请求带上操作者关键字', async() => {
    const wrapper = await mountPage()

    const inputs = wrapper.findAll('form.pro-table__search input')
    await inputs[0].setValue('gys')
    await wrapper.find('form.pro-table__search').trigger('submit')
    await flushPromises()

    expect(mocks.listSysOperaLog).toHaveBeenCalledTimes(2)
    expect(mocks.listSysOperaLog.mock.calls[1][0]).toMatchObject({ operName: 'gys' })
  })

  it('详情弹窗直接读行内字段：打码后的请求体原样展示', async() => {
    const wrapper = await mountPage()

    await rowDetailButton(wrapper, 0).trigger('click')
    await flushPromises()

    expect(wrapper.find('.el-dialog__title').text()).toBe('日志详情')
    const dialogText = wrapper.find('.el-dialog').text()
    expect(dialogText).toContain('admin')
    expect(dialogText).toContain('{"username":"u1","password":"******"}')
    expect(dialogText).toContain('{"code":200}')
    expect(dialogText).toContain('vitest')
  })

  it('空请求体与空返回值在详情里显示（无）占位', async() => {
    const wrapper = await mountPage()

    await rowDetailButton(wrapper, 1).trigger('click')
    await flushPromises()

    const dialogText = wrapper.find('.el-dialog').text()
    expect(dialogText).toContain('（无）')
  })
})
