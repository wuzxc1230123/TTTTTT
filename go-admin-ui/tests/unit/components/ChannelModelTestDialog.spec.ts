import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import ElementPlus from 'element-plus'
import ChannelModelTestDialog from '@/components/nasub/ChannelModelTestDialog.vue'

/**
 * 模型测试弹窗（可复用组件）：清单与编排归组件、执行归调用方（run prop）。
 * 守四条主线——进来是一张未测试的干净清单、行内按钮测单个（时延/原因上
 * 结果列）、「测试全部」逐模型顺序跑（真实调用不打并发）、多目标结果逐
 * 目标冠名（单目标只显结果本体）。
 */

const okAt = (secs: number) => ({ ok: true, msg: '测试通过', seconds: secs })

// 组件的 run 契约（ModelTestOutcome 的结构同款）
type Outcome = { label?: string; ok: boolean; msg: string; seconds: number }

// 按钮按可访问名找（行内按钮是纯图标，无文本可断言）
const buttonByLabel = (
  scope: { findAll: (selector: string) => Array<{ attributes(attr: string): unknown; trigger(event: string): Promise<void> }> },
  label: string
) =>
  scope.findAll('button').find(b => b.attributes('aria-label') === label)!

async function mountDialog(props: {
  models?: string[]
  run?: (model: string) => Promise<Outcome[]>
  title?: string
}) {
  const Harness = defineComponent({
    setup() {
      return () =>
        h('div', [
          h(ChannelModelTestDialog, {
            visible: true,
            title: props.title ?? '测试连接 · 批次一',
            models: props.models ?? ['gpt-5.2'],
            run: props.run ?? (async() => [okAt(1.2)])
          })
        ])
    }
  })
  const wrapper = mount(Harness, {
    global: {
      plugins: [ElementPlus],
      stubs: { teleport: true, 'el-select': { template: '<span />' }}
    }
  })
  await flushPromises()
  return { wrapper }
}

const dialogOf = (wrapper: ReturnType<typeof mount>) => wrapper.find('.el-dialog')

beforeAll(() => {
  // jsdom 没有 ResizeObserver（el-table/el-dialog 挂载时要观察容器）
  if (!('ResizeObserver' in globalThis)) {
    globalThis.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    }
  }
  if (typeof globalThis.matchMedia !== 'function') {
    globalThis.matchMedia = (query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener() { /* noop */ },
      removeEventListener() { /* noop */ },
      addListener() { /* noop */ },
      removeListener() { /* noop */ },
      dispatchEvent: () => false
    }) as MediaQueryList
  }
})

beforeEach(() => {
  vi.clearAllMocks()
  document.body.innerHTML = ''
})

describe('ChannelModelTestDialog', () => {
  it('进来是干净清单：一行一模型，未测试 / 结果 -，按钮报模型数', async() => {
    const { wrapper } = await mountDialog({ models: ['gpt-5.2'] })

    const dlg = dialogOf(wrapper)
    expect(dlg.find('.el-dialog__header').text()).toContain('测试连接 · 批次一')
    expect(buttonByText(dlg, '测试全部 1 个模型').text()).toContain('测试全部 1 个模型')
    const rows = dlg.findAll('.el-table__row')
    expect(rows).toHaveLength(1)
    expect(rows[0].text()).toContain('gpt-5.2')
    expect(rows[0].text()).toContain('未测试')
    expect(rows[0].text()).toContain('-')
  })

  it('行内测试：run 收到模型名，成功落时延', async() => {
    const run = vi.fn(async() => [okAt(1.2)])
    const { wrapper } = await mountDialog({ models: ['gpt-5.2', 'claude-opus-4-5'], run })

    const row = dialogOf(wrapper).findAll('.el-table__row')[0]
    await buttonByLabel(row, '测试').trigger('click')
    await flushPromises()

    expect(run).toHaveBeenCalledTimes(1)
    expect(run).toHaveBeenCalledWith('gpt-5.2')
    expect(row.text()).toContain('成功')
    expect(row.text()).toContain('1.2s')
    // 未测的那行保持未测试
    expect(dialogOf(wrapper).findAll('.el-table__row')[1].text()).toContain('未测试')
  })

  it('失败是结果不是错误：原因上结果列', async() => {
    const { wrapper } = await mountDialog({
      run: async() => [{ ok: false, msg: '无可用渠道', seconds: 0 }]
    })

    const row = dialogOf(wrapper).findAll('.el-table__row')[0]
    await buttonByLabel(row, '测试').trigger('click')
    await flushPromises()

    expect(row.text()).toContain('失败')
    expect(row.text()).toContain('无可用渠道')
  })

  it('多目标结果逐目标冠名分号连；全败才算失败', async() => {
    const { wrapper } = await mountDialog({
      run: async() => [
        { label: '站点A', ok: true, msg: '', seconds: 1.2 },
        { label: '站点B', ok: false, msg: '余额不足', seconds: 0 }
      ]
    })

    const row = dialogOf(wrapper).findAll('.el-table__row')[0]
    await buttonByLabel(row, '测试').trigger('click')
    await flushPromises()

    expect(row.text()).toContain('站点A 1.2s')
    expect(row.text()).toContain('站点B 失败：余额不足')
    expect(row.text()).toContain('失败')
  })

  it('测试全部：逐模型顺序跑（不打并发），全绿收场', async() => {
    const models = ['m3', 'm1', 'm2']
    const seen: string[] = []
    let inflight = 0
    let maxInflight = 0
    const run = vi.fn(async(model: string) => {
      seen.push(model)
      inflight += 1
      maxInflight = Math.max(maxInflight, inflight)
      await new Promise(r => setTimeout(r, 1))
      inflight -= 1
      return [okAt(0.5)]
    })
    const { wrapper } = await mountDialog({ models, run })

    await buttonByText(dialogOf(wrapper), '测试全部 3 个模型').trigger('click')
    await flushPromises()
    await new Promise(r => setTimeout(r, 10))
    await flushPromises()

    expect(seen).toEqual(['m3', 'm1', 'm2']) // 清单序，不排序不打乱
    expect(maxInflight).toBe(1) // 严格顺序
    const rows = dialogOf(wrapper).findAll('.el-table__row')
    expect(rows.map(r => r.text().includes('成功'))).toEqual([true, true, true])
  })

  it('分页：每页 30，第二页收余数', async() => {
    const models = Array.from({ length: 45 }, (_, i) => `model-${String(i + 1).padStart(2, '0')}`)
    const { wrapper } = await mountDialog({ models })

    const dlg = dialogOf(wrapper)
    expect(dlg.findAll('.el-table__row')).toHaveLength(30)
    const pageTwo = dlg.findAll('.el-pager li').find(li => li.text() === '2')
    expect(pageTwo).toBeTruthy() // 45 条 → 两页
    await pageTwo!.trigger('click')
    await flushPromises()
    expect(dlg.findAll('.el-table__row')).toHaveLength(15)
  })
})

// 按文本找按钮（空白归一化——el-button 的文本节点带换行缩进）
function buttonByText(
  scope: { findAll: (selector: string) => Array<{ text(): string; trigger(event: string): Promise<void> }> },
  text: string
) {
  return scope.findAll('button').find(b => b.text().replace(/\s/g, '').includes(text.replace(/\s/g, '')))!
}
