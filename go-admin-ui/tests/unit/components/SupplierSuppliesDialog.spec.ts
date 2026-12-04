import { describe, it, expect, vi, beforeAll } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { nextTick } from 'vue'
import ElementPlus, { ElMessage } from 'element-plus'
import { i18n } from '@/lang'
import SupplierSuppliesDialog from '@/components/nasub/SupplierSuppliesDialog.vue'

/**
 * 供应商管理页「渠道管理」弹窗：与渠道管理页（/nasub/admin/channels）共用
 * 同一个主表面板 SuppliesPanel（这里把 ProTable 与三个子弹窗打桩，API 打桩），
 * 本 spec 只验证弹窗自身的职责——标题带账号、把该供应商 user_id 传给主表
 * 查询（总代由后端按家族展开，前端只管把 user_id 带上）；并带两条冒烟
 * （批次启停开关、状态筛选），确保复用的面板在弹窗里跑通。
 */

const mocks = vi.hoisted(() => ({
  listSupplies: vi.fn(async() => ({
    code: 200,
    data: {
      list: [
        {
          id: 11, label: 'batch-1', names: ['推送 A', '推送 B'], type: 1,
          models: 'gpt-4o,gpt-4o-mini', mode: 'multi_to_single', status: 1,
          key_count: 2, channels: 2, used: 1.75, settlement: 1.0, pending: 0.75,
          created_time: 1700000000
        }
      ],
      count: 1
    }
  })),
  listChannels: vi.fn(async() => ({ code: 200, data: { list: [], count: 0 }})),
  setSupplyStatus: vi.fn(async() => ({ code: 200, data: { channels: 2 }}))
}))

vi.mock('@/api/nasub', () => mocks)

// SuppliesPanel 读 route.query.keyword（上号结果卡带标识跳转的管理页场景）；
// 弹窗挂载没有路由上下文，给个空 query
vi.mock('vue-router', () => ({ useRoute: () => ({ query: {}}) }))

// 只把 ElMessage 换成桩便于断言；其余 element-plus 原样
vi.mock('element-plus', async importOriginal => ({
  ...(await importOriginal<typeof import('element-plus')>()),
  ElMessage: { error: vi.fn(), success: vi.fn(), warning: vi.fn() }
}))

const t = (key: string, named?: Record<string, string | number>) =>
  (named ? i18n.global.t(key, named) : i18n.global.t(key))

// level 1 供应商：弹窗按它的 user_id 收窄主表
const supplier = {
  userId: 42, username: 'sup_a', nickName: '供应商A', status: '', createBy: 0,
  level: 1, madeAt: 1700000000, channels: 2, settlement: 1, used: 1.75, pending: 0.75
}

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

async function mountDialog() {
  const wrapper = mount(SupplierSuppliesDialog, {
    props: { visible: false, supplier },
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        // 主表面板里的 ProTable 打桩：search/toolbar 照常渲染（筛选交互要测），
        // default 槽包进真 el-table :data="table.rows"——列定义靠它注入表格
        // 上下文（裸槽里的 el-table-column 拿不到 tableId 会炸），行渲染也要它
        ProTable: {
          props: ['table'],
          template: `<div class="protable-stub"><slot name="search" /><slot name="toolbar" /><el-table :data="table.rows"><slot /></el-table></div>`
        },
        // 面板的三个子弹窗不在本测范围，桩掉
        SupplyDetailDialog: true,
        SupplyEditDialog: true,
        ChannelTestDialog: true,
        // 真 el-select 在 jsdom 里递归更新到爆栈（导航/尺寸观察链，见
        // TemplatesPanel.spec 同款替身）；数值串转数字，下拉值语义不变
        'el-select': {
          props: ['modelValue', 'placeholder', 'clearable', 'filterable', 'multiple', 'disabled', 'loading'],
          emits: ['update:modelValue', 'change'],
          template: `<div class="select-stub">
            <input class="select-stub-input" :value="modelValue" :placeholder="placeholder"
              @input="onInput" />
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
  // 真实开窗路径：父组件翻 visible → destroy-on-close 首开挂载面板 →
  // useTable immediate 按 user_id 拉主表
  await wrapper.setProps({ visible: true })
  await flushPromises()
  await nextTick()
  return wrapper
}

describe('SupplierSuppliesDialog 渠道管理弹窗（复用 SuppliesPanel）', () => {
  it('打开即按该供应商 user_id 拉批次：标题带账号、主表行渲染', async() => {
    const wrapper = await mountDialog()
    expect(mocks.listSupplies).toHaveBeenCalledWith(
      { user_id: 42, label: undefined, type: undefined, status: undefined, pageIndex: 1, pageSize: 10 })
    expect(wrapper.find('.el-dialog__title').text()).toBe(`${t('nasub.users.channelManage')} · sup_a`)
    const rows = wrapper.findAll('.el-table__row')
    expect(rows).toHaveLength(1)
    // 渠道名称列：第一条实际名称 + 「等 1 条」；次行 = 标识 · #id · 模式
    expect(rows[0].text()).toContain('推送 A')
    expect(rows[0].text()).toContain(t('nasub.supplies.andMore', { n: 1 }))
    expect(rows[0].text()).toContain('batch-1 · #11')
    expect(rows[0].text()).toContain(t('nasub.upload.tabBatch'))
    // 金额三列与批次状态开关（启用合上）
    expect(rows[0].text()).toContain('$1.75000')
    expect(rows[0].text()).toContain('$1.00000')
    expect(rows[0].text()).toContain('$0.75000')
    expect(rows[0].find('.el-switch.is-checked').exists()).toBe(true)
    wrapper.unmount()
  })

  it('批次启停开关经 setSupplyStatus 下发（主表意图先行），成功后回读刷新', async() => {
    const wrapper = await mountDialog()
    mocks.listSupplies.mockClear()
    mocks.setSupplyStatus.mockClear()
    // 启用中的 11 号批次开关关闭 → 主表 status=2
    await wrapper.find('.el-table__row .el-switch').trigger('click')
    await flushPromises()
    expect(mocks.setSupplyStatus).toHaveBeenCalledWith(11, 2)
    expect(ElMessage.success).toHaveBeenCalled()
    // 动作后回读主表（子表由 worker 收敛，主表汇总随回读刷新）
    expect(mocks.listSupplies).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('状态筛选：换值回第一页按状态重查，回「全部」不带 status 值', async() => {
    const wrapper = await mountDialog()
    mocks.listSupplies.mockClear()
    // 搜索卡片两个替身下拉（类型/状态）：末个是状态，填 2（停用）→ 带值回第一页
    const selects = wrapper.findAll('.select-stub-input')
    await selects[selects.length - 1].setValue('2')
    await flushPromises()
    expect(mocks.listSupplies).toHaveBeenCalledWith(
      expect.objectContaining({ user_id: 42, status: 2, pageIndex: 1 }))
    // 回 0（全部）→ status 不带值（undefined 不进 query 参数，0 = 不限）
    await selects[selects.length - 1].setValue('0')
    await flushPromises()
    const lastArg = (mocks.listSupplies.mock.calls as unknown as [Record<string, unknown>[]]).at(-1)![0]
    expect(lastArg.status).toBeUndefined()
    wrapper.unmount()
  })
})
