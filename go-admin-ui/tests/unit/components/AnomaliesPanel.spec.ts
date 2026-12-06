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
 *   - kind 列按台账类型出文案与配色（消耗变少 danger / 模型超出 warning）；
 *   - 证据列解析 detail JSON：消耗 old→new / 配置外模型清单；不可读的原样
 *     透出（不给静默吞掉）；
 *   - 次数列：复现 >1 次标红。
 * 挂载环境仿 SuppliesPanel.spec：API 打桩、ProTable 打桩但包真 el-table，
 * el-select/el-option 用替身（真件爆栈）。
 */

const mocks = vi.hoisted(() => ({
  listChannelAnomalies: vi.fn(async() => ({ code: 200, data: { list: [] as unknown[], count: 0 }})),
  listPoolNames: vi.fn(async() => ({ code: 200, data: [{ id: 9, name: '本地测试站', accept_new: true }] }))
}))

vi.mock('@/api/nasub', () => mocks)

const quotaRow: ChannelAnomalyRow = {
  id: 1, channel_id: 10001, pool_id: 9, pool_name: '本地测试站', kind: 'quota_drop',
  channel_name: '客户A-20260101-000000-abcd', channel_label: '客户A', group_name: '默认分组',
  owner_user_id: 7, owner_name: 'gys', detail: '{"old":100,"new":50}',
  occurrences: 3, first_seen_at: 1700000000, last_seen_at: 1700003600
}

const modelsRow: ChannelAnomalyRow = {
  ...quotaRow, id: 2, kind: 'models_mismatch',
  detail: '{"configured":"m-a,m-b","actual":"m-a,m-b,m-x,m-y","extra":["m-x","m-y"]}',
  occurrences: 1
}

const junkRow: ChannelAnomalyRow = {
  ...quotaRow, id: 3, kind: 'quota_drop', detail: 'not-json', occurrences: 1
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
        'el-option': { props: ['label', 'value'], template: '<div class="option-stub">{{ label }}</div>' }
      }
    }
  })
  await flushPromises()
  await nextTick()
  return wrapper
}

describe('AnomaliesPanel 同步异常台账', () => {
  it('kind 列按类型出文案与配色；次数列复现标红', async() => {
    const wrapper = await mountPanel([quotaRow, modelsRow])
    const rows = wrapper.findAll('.el-table__row')
    expect(rows).toHaveLength(2)
    expect(rows[0].text()).toContain(t('nasub.anomalies.kindQuota'))
    expect(rows[0].find('.el-tag--danger').exists()).toBe(true)
    expect(rows[0].text()).toContain('× 3')
    expect(rows[1].text()).toContain(t('nasub.anomalies.kindModels'))
    expect(rows[1].find('.el-tag--warning').exists()).toBe(true)
    wrapper.unmount()
  })

  it('证据列：消耗 old→new；模型列出配置外清单（tooltip 内容）', async() => {
    const wrapper = await mountPanel([quotaRow, modelsRow])
    const rows = wrapper.findAll('.el-table__row')
    expect(rows[0].text()).toContain(
      t('nasub.anomalies.evidenceQuota', { old: 100, now: 50 }))
    expect(rows[1].text()).toContain(
      t('nasub.anomalies.evidenceModels', { count: 2, models: 'm-x, m-y' }))
    wrapper.unmount()
  })

  it('证据 JSON 不可读时原样透出，不静默吞掉', async() => {
    const wrapper = await mountPanel([junkRow])
    expect(wrapper.find('.el-table__row').text()).toContain('not-json')
    wrapper.unmount()
  })

  it('列表接口按筛选条件请求（kind/pool_id/label）', async() => {
    const wrapper = await mountPanel([])
    // useTable 的 query 带着全量键（未设 = undefined），api 里再收窄成参数
    expect(mocks.listChannelAnomalies).toHaveBeenCalledWith({
      kind: undefined, pool_id: undefined, label: undefined, pageIndex: 1, pageSize: 10
    })
    wrapper.unmount()
  })
})
