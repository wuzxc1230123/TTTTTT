import { describe, it, expect, vi, beforeAll } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createPinia } from 'pinia'
import ElementPlus from 'element-plus'
import { i18n } from '@/lang'
import AnomaliesPanel from '@/components/nasub/AnomaliesPanel.vue'
import type { ChannelAnomalyRow } from '@/api/nasub'

/**
 * 同步异常台账面板（供货管理 · 只读页）：
 *   - kind 列按台账类型出文案与配色（消耗变少 danger / 模型超出 warning /
 *     站点已删除 danger）；
 *   - 类别列：后端按 kind 派生的粗分组随行下发，未知退 —；
 *   - 批次名称与渠道名称分列（批次行挂不上时批次名退 —）；
 *   - 次数列：复现 >1 次标红；
 *   - 筛选定版四个（时间范围/异常类型/批次名称/渠道名称），接口按它请求。
 * 挂载环境仿 SuppliesPanel.spec：API 打桩、ProTable 打桩但包真 el-table，
 * el-select/el-option/el-option-group/el-date-picker 用替身（真件爆栈）。
 */

const mocks = vi.hoisted(() => ({
  listChannelAnomalies: vi.fn(async() => ({ code: 200, data: { list: [] as unknown[], count: 0 }}))
}))

vi.mock('@/api/nasub', () => mocks)

const quotaRow: ChannelAnomalyRow = {
  id: 1, channel_id: 10001, pool_id: 9, pool_name: '本地测试站', kind: 'quota_drop',
  category: 'billing',
  supply_label: '客户A-20251201000000-aa11', channel_name: '客户A-20260101-000000-abcd', channel_label: '客户A',
  group_name: '默认分组',
  owner_user_id: 7, owner_name: 'gys',
  occurrences: 3, first_seen_at: 1700000000, last_seen_at: 1700003600
}

const modelsRow: ChannelAnomalyRow = {
  ...quotaRow, id: 2, kind: 'models_mismatch', category: 'config', occurrences: 1
}

const deletedRow: ChannelAnomalyRow = {
  ...quotaRow, id: 3, kind: 'remote_deleted', category: 'lifecycle', occurrences: 1
}

const staleRow: ChannelAnomalyRow = {
  ...quotaRow, id: 4, kind: 'key_stale', category: 'lifecycle', occurrences: 12
}

const t = (key: string, named?: Record<string, string | number>) => i18n.global.t(key, named ?? {})

beforeAll(() => {
  if (!('ResizeObserver' in globalThis)) {
    globalThis.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    }
  }
})

async function mountPanel(rows: ChannelAnomalyRow[]) {
  mocks.listChannelAnomalies.mockImplementation(async() => ({ code: 200, data: { list: rows, count: rows.length }}))
  const wrapper = mount(AnomaliesPanel, {
    global: {
      plugins: [ElementPlus, createPinia()],
      stubs: {
        teleport: true,
        ProTable: {
          props: ['table'],
          template: `<div class="protable-stub"><slot name="search" /><slot name="toolbar" /><el-table :data="table.rows"><slot /></el-table></div>`
        },
        'el-select': {
          props: ['modelValue', 'placeholder', 'clearable', 'filterable'],
          emits: ['update:modelValue', 'change'],
          template: `<div class="select-stub"><slot /></div>`
        },
        'el-option-group': { props: ['label'], template: '<div class="option-group-stub"><span class="group-label">{{ label }}</span><slot /></div>' },
        'el-option': { props: ['label', 'value'], template: '<div class="option-stub">{{ label }}</div>' },
        'el-date-picker': {
          props: ['modelValue', 'type', 'valueFormat', 'startPlaceholder', 'endPlaceholder'],
          emits: ['update:modelValue', 'change'],
          template: '<div class="date-picker-stub" />'
        }
      }
    }
  })
  await flushPromises()
  await nextTick()
  return wrapper
}

describe('AnomaliesPanel 同步异常台账', () => {
  it('kind 列按类型出文案与配色；类别列按后端派生分组；次数列复现标红', async() => {
    const wrapper = await mountPanel([quotaRow, modelsRow, deletedRow, staleRow])
    const rows = wrapper.findAll('.el-table__row')
    expect(rows).toHaveLength(4)
    expect(rows[0].text()).toContain(t('nasub.anomalies.kindQuota'))
    expect(rows[0].text()).toContain(t('nasub.anomalies.catBilling'))
    expect(rows[0].find('.el-tag--danger').exists()).toBe(true)
    expect(rows[0].text()).toContain('× 3')
    expect(rows[1].text()).toContain(t('nasub.anomalies.kindModels'))
    expect(rows[1].text()).toContain(t('nasub.anomalies.catConfig'))
    expect(rows[1].find('.el-tag--warning').exists()).toBe(true)
    // 远端已删：danger 标签 + 生命周期类别
    expect(rows[2].text()).toContain(t('nasub.anomalies.kindDeleted'))
    expect(rows[2].text()).toContain(t('nasub.anomalies.catLifecycle'))
    // 换钥未送达：同样归生命周期，danger 标签；次数 = 它挂了多少轮
    expect(rows[3].text()).toContain(t('nasub.anomalies.kindKeyStale'))
    expect(rows[3].text()).toContain(t('nasub.anomalies.catLifecycle'))
    expect(rows[3].find('.el-tag--danger').exists()).toBe(true)
    expect(rows[3].text()).toContain('× 12')
    // 异常类型下拉按类别分组出全部四档（清单与列文案同源：登记一次就都在）
    const options = wrapper.findAll('.option-stub').map(o => o.text())
    expect(options).toEqual([
      t('nasub.anomalies.kindQuota'), t('nasub.anomalies.kindModels'),
      t('nasub.anomalies.kindDeleted'), t('nasub.anomalies.kindKeyStale')
    ])
    const groups = wrapper.findAll('.group-label').map(g => g.text())
    expect(groups).toEqual([
      t('nasub.anomalies.catBilling'), t('nasub.anomalies.catConfig'), t('nasub.anomalies.catLifecycle')
    ])
    wrapper.unmount()
  })

  it('未知类别退 —：行不空白也不误标', async() => {
    const legacy: ChannelAnomalyRow = { ...quotaRow, id: 9, category: undefined }
    const wrapper = await mountPanel([legacy])
    const rows = wrapper.findAll('.el-table__row')
    expect(rows[0].text()).toContain('—')
    wrapper.unmount()
  })

  it('批次名称与渠道名称分列：批次名退 —，渠道名副行带标识', async() => {
    const noBatch: ChannelAnomalyRow = { ...quotaRow, id: 10, supply_label: '' }
    const wrapper = await mountPanel([quotaRow, noBatch])
    const rows = wrapper.findAll('.el-table__row')
    // 两行都在：有批次的行带批次名，挂不上批次的行退 —（不给空白吞掉）。
    expect(rows[0].text()).toContain(quotaRow.supply_label)
    expect(rows[1].text()).toContain('—')
    // 渠道名与标识在批次名之外仍各自透出。
    expect(rows[0].text()).toContain(quotaRow.channel_name)
    expect(rows[0].text()).toContain(quotaRow.channel_label)
    wrapper.unmount()
  })

  it('列表接口按四个筛选请求（kind/时间范围/批次名称/渠道名称）', async() => {
    const wrapper = await mountPanel([])
    // useTable 的 query 带着全量键（未设 = undefined），api 里再收窄成参数
    expect(mocks.listChannelAnomalies).toHaveBeenCalledWith({
      kind: undefined, start_time: undefined, end_time: undefined,
      supply_label: undefined, channel_name: undefined, pageIndex: 1, pageSize: 10
    })
    wrapper.unmount()
  })
})
