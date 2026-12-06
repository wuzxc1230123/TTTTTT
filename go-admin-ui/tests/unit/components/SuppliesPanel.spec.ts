import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createPinia } from 'pinia'
import ElementPlus, { ElMessage } from 'element-plus'
import { i18n } from '@/lang'
import SuppliesPanel from '@/components/nasub/SuppliesPanel.vue'
import { supplySyncIssueLines, supplySyncIssueText } from '@/constants/channelStatus'
import type { SupplyRow } from '@/api/nasub'

/**
 * 主表面板「同步错误」列（/nasub/admin/channels 等四处挂载共用）：
 *   - 无问题批次显示 —；有问题批次出计数标签（danger/warning），悬浮逐行看
 *     原因（tooltip 内容 jsdom 里懒挂载，行文案改测纯函数 supplySyncIssueText/
 *     supplySyncIssueLines——与列渲染共用同一实现）。
 *   - 挂载环境仿 SupplierSuppliesDialog.spec：API 打桩、ProTable 打桩但包真
 *     el-table（列定义需要表格上下文）、el-select 用替身（真件爆栈）。
 */

const mocks = vi.hoisted(() => ({
  listSupplies: vi.fn(async() => ({ code: 200, data: { list: [] as unknown[], count: 0 }})),
  listChannels: vi.fn(async() => ({ code: 200, data: { list: [], count: 0 }})),
  listSubSuppliers: vi.fn(async() => ({ code: 200, data: { list: [], count: 0 }})),
  setSupplyStatus: vi.fn(async() => ({ code: 200, data: { channels: 0 }}))
}))

vi.mock('@/api/nasub', () => mocks)

vi.mock('vue-router', () => ({
  useRoute: () => ({ query: {}}),
  useRouter: () => ({ push: vi.fn() })
}))

vi.mock('element-plus', async importOriginal => ({
  ...(await importOriginal<typeof import('element-plus')>()),
  ElMessage: { error: vi.fn(), success: vi.fn(), warning: vi.fn() }
}))

const t = (key: string, named?: Record<string, string | number>) =>
  (named ? i18n.global.t(key, named) : i18n.global.t(key))
// 纯函数的 Translate 口径（params 是 unknown 记录），与 SuppliesPanel 内部的适配器一致
const tt = (key: string, params?: Record<string, unknown>) => t(key, params as Record<string, string | number>)

const baseRow: SupplyRow = {
  id: 11, label: 'batch-1', type: 1, models: 'gpt-4o', mode: 'multi_to_single', names: [],
  status: 1, key_count: 1, channels: 3, used: 0, settlement: 0, pending: 0, created_time: 1700000000
}

const errorRow: SupplyRow = {
  ...baseRow,
  sync_errors: [
    { channel_id: 1, name: 'ch-failed', push_state: 'failed', error: 'HTTP 401: bad key' },
    { channel_id: 2, name: 'ch-pub', publication: { state: 'config_invalid', note_code: 'multi_key_publication_unsupported' }}
  ],
  sync_error_count: 2
}

const pubOnlyRow: SupplyRow = {
  ...baseRow, id: 12, label: 'batch-2',
  sync_errors: [{ channel_id: 3, name: 'ch-pub-only', publication: { state: 'config_invalid' }}],
  sync_error_count: 1
}

const pushingRow: SupplyRow = {
  ...baseRow, id: 13, label: 'batch-3',
  sync_errors: [{ channel_id: 4, name: 'ch-pushing', push_state: 'pushing' }],
  sync_error_count: 1
}

beforeAll(() => {
  if (!('ResizeObserver' in globalThis)) {
    globalThis.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    }
  }
})

async function mountPanel(rows: SupplyRow[]) {
  mocks.listSupplies.mockImplementation(async() => ({ code: 200, data: { list: rows, count: rows.length }}))
  const wrapper = mount(SuppliesPanel, {
    global: {
      plugins: [ElementPlus, createPinia()],
      stubs: {
        teleport: true,
        ProTable: {
          props: ['table'],
          template: `<div class="protable-stub"><slot name="search" /><slot name="toolbar" /><el-table :data="table.rows"><slot /></el-table></div>`
        },
        SupplyViewDialog: true,
        SupplyDetailDialog: true,
        ChannelTestDialog: true,
        'el-select': {
          props: ['modelValue', 'placeholder', 'clearable', 'filterable', 'multiple', 'disabled', 'loading'],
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

describe('SuppliesPanel 同步错误列', () => {
  it('有问题批次：计数标签 + danger/warning 配色；无问题批次显示 —', async() => {
    const wrapper = await mountPanel([errorRow, pubOnlyRow, pushingRow, { ...baseRow, id: 14, label: 'batch-clean' }])
    const rows = wrapper.findAll('.el-table__row')
    expect(rows).toHaveLength(4)
    // 有报错的批次：计数读 sync_error_count，红色
    const tags = rows[0].findAll('.issue-tag')
    expect(tags).toHaveLength(1)
    expect(tags[0].text()).toBe(t('nasub.supplies.issueCount', { n: 2 }))
    expect(tags[0].classes()).toContain('el-tag--danger')
    // 仅上架问题批次：黄色
    expect(rows[1].find('.issue-tag').classes()).toContain('el-tag--warning')
    // 在途推送批次：黄色（无报错原文/禁用/上架失败）
    expect(rows[2].find('.issue-tag').classes()).toContain('el-tag--warning')
    // 干净批次：灰色占位
    expect(rows[3].find('.issue-tag').exists()).toBe(false)
    wrapper.unmount()
  })

  it('列头与计数文案走 i18n 新键', async() => {
    const wrapper = await mountPanel([errorRow])
    expect(wrapper.find('.issue-tag').text()).toBe('2 个渠道异常')
    wrapper.unmount()
  })
})

describe('SuppliesPanel 批次启停开关', () => {
  // ElMessage 与 API 桩的调用历史按用例隔离（成功提示断言不串场）
  beforeEach(() => {
    vi.clearAllMocks()
  })

  /** 真实点击开关根节点（el-switch 的 click → 内部 handleChange → v-model
   * 乐观翻转 + change 事件），事件顺序与真实交互一致。 */
  async function flipSwitch(wrapper: ReturnType<typeof mount>) {
    await wrapper.find('.el-switch').trigger('click')
    await flushPromises()
    return wrapper.findComponent({ name: 'ElSwitch' })
  }

  it('成功停用：setSupplyStatus(→2)、带渠道数的成功提示、finally 回读列表', async() => {
    mocks.setSupplyStatus.mockResolvedValueOnce({ code: 200, data: { channels: 3 }})
    const wrapper = await mountPanel([{ ...baseRow }])
    const loadsBefore = mocks.listSupplies.mock.calls.length

    const sw = await flipSwitch(wrapper)

    expect(mocks.setSupplyStatus).toHaveBeenCalledWith(11, 2)
    expect(ElMessage.success).toHaveBeenCalledWith(t('nasub.supplies.disableOk', { n: 3 }))
    // finally 的 refresh：列表回读一次，主表意图落库后行状态与服务端一致
    expect(mocks.listSupplies.mock.calls.length).toBeGreaterThan(loadsBefore)
    expect(sw.props('disabled')).toBe(false) // 收尾解除在途锁
    wrapper.unmount()
  })

  it('失败回滚：接口报错后开关拨回原态（1），不留在错位状态', async() => {
    mocks.setSupplyStatus.mockRejectedValueOnce(new Error('boom'))
    const wrapper = await mountPanel([{ ...baseRow }])

    const sw = await flipSwitch(wrapper)

    expect(mocks.setSupplyStatus).toHaveBeenCalledWith(11, 2)
    expect(ElMessage.success).not.toHaveBeenCalled()
    // 回滚：row.status 被拨回 1，开关的 modelValue 跟着回原态
    expect(sw.props('modelValue')).toBe(1)
    // 回滚不吞掉回读：finally 的 refresh 照跑
    expect(mocks.listSupplies.mock.calls.length).toBeGreaterThan(1)
    wrapper.unmount()
  })

  it('状态列表头带跟随语义提示（悬浮解释自动校准）', async() => {
    const wrapper = await mountPanel([{ ...baseRow }])
    expect(wrapper.find('.status-head').exists()).toBe(true)
    wrapper.unmount()
  })
})

describe('同步错误文案拼装（纯函数，列悬浮内容同源）', () => {
  it('推送失败：状态文案 + 站点报错原文', () => {
    expect(supplySyncIssueText(errorRow.sync_errors![0], tt))
      .toBe(`${t('nasub.channels.pushFailed')}；HTTP 401: bad key`)
  })
  it('上架配置不完整：标签 + 具体原因（note_code 映射）', () => {
    expect(supplySyncIssueText(errorRow.sync_errors![1], tt))
      .toBe(`${t('nasub.channels.publicationInvalid')}：${t('nasub.channels.publicationNoteMultiKey')}`)
  })
  it('自动禁用：远端 status_reason 原文优先', () => {
    expect(supplySyncIssueText({ channel_id: 5, name: 'ch-auto', auto_disabled: true, reason: 'HTTP 429: 限流' }, tt))
      .toBe(`${t('nasub.channels.autoDisabledBrief')}：HTTP 429: 限流`)
    expect(supplySyncIssueText({ channel_id: 6, name: 'ch-auto2', auto_disabled: true }, tt))
      .toBe(t('nasub.channels.autoDisabled'))
  })
  it('逐行文案 = 渠道名：问题（无名渠道退 #id）', () => {
    expect(supplySyncIssueLines(errorRow, tt)).toEqual([
      `ch-failed：${t('nasub.channels.pushFailed')}；HTTP 401: bad key`,
      `ch-pub：${t('nasub.channels.publicationInvalid')}：${t('nasub.channels.publicationNoteMultiKey')}`
    ])
    expect(supplySyncIssueLines({ sync_errors: [{ channel_id: 9, name: '', push_state: 'partial' }] }, tt))
      .toEqual([`#9：${t('nasub.channels.pushPartial')}`])
  })
})
