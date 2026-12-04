import { describe, it, expect, vi, beforeAll } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { nextTick } from 'vue'
import ElementPlus from 'element-plus'
import { i18n } from '@/lang'
import SupplyEditDialog from '@/components/nasub/SupplyEditDialog.vue'
import type { SupplyRow } from '@/api/nasub'

/**
 * 批次修改弹窗（主表页「修改」）走一遍真实渲染（真 ElementPlus，只有 API
 * 打桩）：按主表行回填（分类/分组/模型/标识/代理/RPM，密钥恒为空——密钥
 * 不落库），提交载荷与上号表单同构，结果卡回执三态数量（仍匹配=改 /
 * 不再匹配=停用 / 新命中=增）。这几处是「修改」接错线最容易翻车的地方。
 */

const mocks = vi.hoisted(() => ({
  // 渠道分类 → 分组级联：类型 1 有分组 7（官方直连），模型候选 = 启用模板并集
  listChannelTypes: vi.fn(async() => ({ code: 200, data: [
    { type: 1, template_id: 11, template_name: 't1', models: 'gpt-4o,gpt-4o-mini,o3',
      pool_id: 2, group: 'default', group_id: 7, group_name: '官方直连', priority: 0, weight: 0 },
    { type: 1, template_id: 12, template_name: 't2', models: 'gpt-4o,gpt-4o-mini',
      pool_id: 3, group: 'default', group_id: 7, group_name: '官方直连', priority: 0, weight: 0 }
  ] })),
  updateSupply: vi.fn(async() => ({ code: 200, data: {
    updated: 2, disabled: 1, added: 1,
    matches: [
      { template_id: 11, template_name: 't1', pool_id: 2, models: 'gpt-4o', ok: true, action: 'update' },
      { template_id: 99, template_name: 't9', pool_id: 3, models: 'o3', ok: false, msg: '站点拒绝' }
    ],
    pending_pools: [3]
  }}))
}))

vi.mock('@/api/nasub', () => mocks)

const t = (key: string, named?: Record<string, string | number>) =>
  (named ? i18n.global.t(key, named) : i18n.global.t(key))

const supply: SupplyRow = {
  id: 5, label: '客户A', names: ['客户A-1'], type: 1, group_id: 7,
  models: 'gpt-4o,o3', mode: 'multi_to_single', multi_key_mode: 'random',
  proxy: 'socks5://127.0.0.1:1080', rpm_limit: 600, rpm_ramp_minutes: 5,
  extra: { model_mapping: '{"gpt-4o":"up"}' },
  key_count: 2, channels: 3, used: 0, settlement: 0, pending: 0,
  status: 1, created_time: 1700000000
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

async function openDialog() {
  const w = mount(SupplyEditDialog, {
    props: { visible: true, supply },
    global: {
      plugins: [ElementPlus, i18n],
      stubs: {
        teleport: true,
        // 真 el-select 在 jsdom 里递归更新到爆栈（导航/尺寸观察链），行为替身即可
        'el-select': {
          props: ['modelValue', 'placeholder', 'clearable', 'filterable', 'multiple', 'disabled', 'collapseTags', 'collapseTagsTooltip'],
          emits: ['update:modelValue', 'change'],
          template: `<div class="select-stub">
            <input class="select-stub-input" :value="modelValue" :placeholder="placeholder" />
            <slot />
          </div>`
        },
        'el-option': { props: ['label', 'value'], template: '<div class="option-stub">{{ label }}</div>' }
      }
    }
  })
  await flushPromises()
  await nextTick()
  await flushPromises()
  return w
}

describe('SupplyEditDialog', () => {
  it('按主表行回填：标识/代理/RPM 可见，密钥输入恒为空', async() => {
    const w = await openDialog()
    const inputs = w.findAll('input').map(i => i.element as HTMLInputElement)
    expect(inputs.some(i => i.value === '客户A')).toBe(true)
    const textareas = w.findAll('textarea').map(i => i.element as HTMLTextAreaElement)
    expect(textareas.some(i => i.value === 'socks5://127.0.0.1:1080')).toBe(true)
    // 密钥输入（密钥不落库，无回填）：弹窗内不存在已填的密钥框
    const keyInputs = inputs.filter(i => i.value.startsWith('sk-'))
    expect(keyInputs).toHaveLength(0)
    w.unmount()
  })

  it('提交载荷与上号表单同构（key 恒携带，可为空），结果卡回执三态数量', async() => {
    const w = await openDialog()
    const btn = w.findAll('button').find(b => b.text().includes(t('nasub.supplies.editSubmit')))
    expect(btn).toBeTruthy()
    await btn!.trigger('click')
    await flushPromises()
    expect(mocks.updateSupply).toHaveBeenCalledTimes(1)
    expect(mocks.updateSupply).toHaveBeenCalledWith(5, expect.objectContaining({
      type: 1,
      group_id: 7,
      label: '客户A',
      key: '',
      mode: 'multi_to_single',
      multi_key_mode: 'random',
      models: 'gpt-4o,o3',
      proxy: 'socks5://127.0.0.1:1080',
      rpm_limit: 600,
      rpm_ramp_minutes: 5,
      extra: expect.objectContaining({ model_mapping: '{"gpt-4o":"up"}' })
    }))
    // 结果卡：三态计数 + 失败目标逐条 + 未送达站点提示
    expect(w.text()).toContain(t('nasub.supplies.editResult', { updated: 2, disabled: 1, added: 1 }))
    expect(w.text()).toContain(t('nasub.supplies.editFailed', { n: 1 }))
    expect(w.text()).toContain('t9')
    expect(w.text()).toContain(t('nasub.supplies.editPending'))
    w.unmount()
  })

  it('点「完成」关闭并通知刷新', async() => {
    const w = await openDialog()
    const btn = w.findAll('button').find(b => b.text().includes(t('nasub.supplies.editSubmit')))
    await btn!.trigger('click')
    await flushPromises()
    const done = w.findAll('button').find(b => b.text().includes(t('nasub.supplies.editDone')))
    await done!.trigger('click')
    await flushPromises()
    expect(w.emitted('changed')).toHaveLength(1)
    expect(w.emitted('update:visible')).toBeTruthy()
    w.unmount()
  })
})
