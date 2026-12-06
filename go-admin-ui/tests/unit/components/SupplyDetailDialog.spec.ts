import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createPinia } from 'pinia'
import ElementPlus from 'element-plus'
import SupplyDetailDialog from '@/components/nasub/SupplyDetailDialog.vue'
import type { SupplyRow } from '@/api/nasub'

/**
 * 批次渠道明细弹窗：状态列的开关读的是行上的 status。启停之后这些行要
 * 重新拉一次——此前不拉，开关停在切换前的样子，直到关掉弹窗重开。
 */

const channel = (status: number, extra: Record<string, unknown> = {}) => ({
  id: 10002, type: 1, name: 'gys-sh8y', label: 'gys', status,
  pool_id: 1, pool_name: '本地测试站', template_name: 'A3',
  newapi_channel_id: 3, used_dollar: 0, ...extra
})

const mocks = vi.hoisted(() => ({
  listChannels: vi.fn(),
  setChannelStatus: vi.fn(async() => ({ code: 200, data: null }))
}))

vi.mock('@/api/nasub', () => mocks)

// 只把 ElMessage 换成桩；其余 element-plus 原样
vi.mock('element-plus', async importOriginal => ({
  ...(await importOriginal<typeof import('element-plus')>()),
  ElMessage: { error: vi.fn(), success: vi.fn(), warning: vi.fn() }
}))

beforeAll(() => {
  // jsdom 没有 ResizeObserver（el-dialog / el-table 挂载要用）
  if (!('ResizeObserver' in globalThis)) {
    globalThis.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    }
  }
})

beforeEach(() => {
  mocks.listChannels.mockReset()
  mocks.setChannelStatus.mockClear()
})

async function mountDialog(supplyExtra: Record<string, unknown> = {}, channelExtra: Record<string, unknown> = {}) {
  mocks.listChannels.mockResolvedValue({ code: 200, data: { list: [channel(1, channelExtra)], count: 1 }})
  const supply = { id: 1, label: 'gys', key_count: 1, channels: 3, used: 0, settlement: 0, pending: 0, ...supplyExtra }
  const wrapper = mount(SupplyDetailDialog, {
    props: { visible: false, supply: supply as unknown as SupplyRow },
    global: {
      plugins: [ElementPlus, createPinia()],
      stubs: { teleport: true, ChannelTestDialog: true }
    }
  })
  // 真实开窗路径：父组件翻 visible → 弹窗按批次拉第一页
  await wrapper.setProps({ visible: true })
  await flushPromises()
  await nextTick()
  return wrapper
}

describe('SupplyDetailDialog 批次渠道明细弹窗', () => {
  it('打开即按批次拉渠道行', async() => {
    const wrapper = await mountDialog()
    expect(mocks.listChannels).toHaveBeenCalledTimes(1)
    expect(mocks.listChannels).toHaveBeenCalledWith({ supply_id: 1, pageIndex: 1, pageSize: 10 })
    expect(wrapper.find('.el-table__row').text()).toContain('gys-sh8y')
    wrapper.unmount()
  })

  it('汇总条按 status_counts 展示状态统计（全批次口径，只列非零档）', async() => {
    const wrapper = await mountDialog({ status_counts: { '1': 2, '3': 1 }})
    const sum = wrapper.find('.sum-line').text()
    expect(sum).toContain('状态统计')
    expect(sum).toContain('已启用 2')
    expect(sum).toContain('自动禁用 1')
    expect(sum).not.toContain('已禁用')
    wrapper.unmount()
  })

  it('无 status_counts（后端汇总失败）时汇总条不显示状态统计', async() => {
    const wrapper = await mountDialog()
    expect(wrapper.find('.sum-line').text()).not.toContain('状态统计')
    wrapper.unmount()
  })

  it('上传模型列：冻结清单全量铺开；同步现值分叉时次行显示「当前」现值', async() => {
    const wrapper = await mountDialog({}, { uploaded_models: 'm-a,m-b,m-c', synced_models: 'm-a' })
    expect(wrapper.find('.el-table__header').text()).toContain('上传模型')
    const cell = wrapper.find('.el-table__row').text()
    expect(cell).toContain('m-a,m-b,m-c')
    expect(cell).not.toContain('个')
    expect(cell).toContain('当前')
    expect(cell).toContain('m-a')
    wrapper.unmount()
  })

  it('上传模型列：现值未分叉（未编辑/未同步）时不显示「当前」次行', async() => {
    const wrapper = await mountDialog({}, { uploaded_models: 'm-a,m-b', synced_models: 'm-a,m-b' })
    const cell = wrapper.find('.el-table__row').text()
    expect(cell).toContain('m-a,m-b')
    expect(cell).not.toContain('当前')
    wrapper.unmount()
  })

  it('上传模型列：无冻结值（存量行且 spec 也为空）退化为 —', async() => {
    const wrapper = await mountDialog()
    expect(wrapper.find('.el-table__row').text()).toContain('—')
    wrapper.unmount()
  })

  it('停用后重读行：开关回显服务端的状态，并通知外层刷新', async() => {
    const wrapper = await mountDialog()
    expect(wrapper.find('.el-table__row .el-switch').classes()).toContain('is-checked')

    // 服务端落库后的状态：已停用
    mocks.listChannels.mockResolvedValue({ code: 200, data: { list: [channel(2)], count: 1 }})
    await wrapper.find('.el-table__row .el-switch').trigger('click')
    await flushPromises()

    expect(mocks.setChannelStatus).toHaveBeenCalledWith(10002, 2)
    expect(mocks.listChannels).toHaveBeenCalledTimes(2)
    expect(wrapper.find('.el-table__row .el-switch').classes()).not.toContain('is-checked')
    expect(wrapper.emitted('changed')).toHaveLength(1)
    wrapper.unmount()
  })
})
