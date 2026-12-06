import { describe, it, expect, vi, beforeAll } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { i18n } from '@/lang'
import SupplyDetailDialog from '@/components/nasub/SupplyDetailDialog.vue'

/**
 * 失联渠道页的批次明细（readonly 面）：来源列与裁决动作。清单来自两个
 * 数据源——渠道列表（listChannels）+ 失联对账（listLostSync）按渠道 id
 * 合并；断言来源标签/操作人渲染，external / auto_disabled 行有「以站点为
 * 准」，全部失联行都有「以本系统为准」，点击走对应 API 并回读。
 */

const mocks = vi.hoisted(() => ({
  listChannels: vi.fn(async() => ({
    code: 200,
    data: { list: [
      { id: 601, name: 'ch601', status: 2, pool_id: 1 },
      { id: 602, name: 'ch602', status: 1, pool_id: 1 },
      { id: 603, name: 'ch603', status: 1, pool_id: 1 }
    ], count: 3 }
  })),
  listLostSync: vi.fn(async() => ({
    code: 200,
    data: { list: [
      { id: 601, name: 'ch601', supply_id: 42, lost_source: 'push_pending', push_state: 'partial', remote_status: 2, want_status: 1 },
      { id: 602, name: 'ch602', supply_id: 42, lost_source: 'external', external_by: 'ops-alice', external_what: 'channel.status_update', external_at: 1700000000, push_state: 'done', remote_status: 2, want_status: 1 },
      { id: 603, name: 'ch603', supply_id: 42, lost_source: 'auto_disabled', push_state: 'done', remote_status: 2, want_status: 1 }
    ], count: 3 }
  })),
  adoptRemoteChannel: vi.fn(async() => ({ code: 200, data: null })),
  reassertChannelStatus: vi.fn(async() => ({ code: 200, data: null })),
  setChannelStatus: vi.fn(async() => ({ code: 200, data: null }))
}))

vi.mock('@/api/nasub', () => mocks)

vi.mock('element-plus', async importOriginal => ({
  ...(await importOriginal<typeof import('element-plus')>()),
  ElMessage: { error: vi.fn(), success: vi.fn(), warning: vi.fn() }
}))

const supply = {
  id: 42, label: 'audit-batch', type: 1, models: 'gpt-4o',
  key_count: 3, channels: 3, used: 0, settlement: 0, pending: 0,
  names: ['ch601', 'ch602', 'ch603'], mode: 'single',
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

async function mountDialog() {
  const wrapper = mount(SupplyDetailDialog, {
    props: { visible: false, supply, readonly: true },
    global: {
      plugins: [ElementPlus, i18n],
      stubs: {
        teleport: true,
        ChannelStatusCell: {
          props: ['row', 'withSwitch', 'switchDisabled', 'disableFailed'],
          template: '<div class="status-stub">{{ row.status }}</div>'
        },
        ChannelTestDialog: true
      }
    }
  })
  await wrapper.setProps({ visible: true })
  await flushPromises()
  return wrapper
}

describe('SupplyDetailDialog 失联来源列（readonly）', () => {
  it('来源标签按对账清单渲染：推送未送达/站点改动/站点自动禁用', async() => {
    const w = await mountDialog()
    const html = w.html()
    expect(html).toContain('推送未送达')
    expect(html).toContain('站点改动')
    expect(html).toContain('站点自动禁用')
    expect(html).toContain('ops-alice')
  })

  it('裁决动作：external 与 auto_disabled 行有「以站点为准」，全部失联行有「以本系统为准」', async() => {
    const w = await mountDialog()
    const adopt = w.findAll('button').filter(b => b.text().includes('以站点为准'))
    const reassert = w.findAll('button').filter(b => b.text().includes('以本系统为准'))
    // external（站点带外改动）与 auto_disabled（站点自动禁用，归一化为停用
    // 采纳）行可采纳；push_pending 只能重申意图。
    expect(adopt.length).toBe(2)
    expect(reassert.length).toBe(3)

    await adopt[0].trigger('click')
    await flushPromises()
    expect(mocks.adoptRemoteChannel).toHaveBeenCalledWith(602)

    await adopt[1].trigger('click')
    await flushPromises()
    expect(mocks.adoptRemoteChannel).toHaveBeenCalledWith(603)

    await reassert[0].trigger('click')
    await flushPromises()
    expect(mocks.reassertChannelStatus).toHaveBeenCalled()
  })

  it('非失联行来源列退化为占位符', async() => {
    mocks.listLostSync.mockResolvedValueOnce({ code: 200, data: { list: [], count: 0 }})
    const w = await mountDialog()
    expect(w.html()).toContain('—')
  })
})
