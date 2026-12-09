import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { defineComponent, h, ref, type Ref } from 'vue'
import ElementPlus from 'element-plus'
import DiscountGroupDetailDialog from '@/components/nasub/DiscountGroupDetailDialog.vue'

/**
 * 折扣分组明细弹窗：守五条主线——打开并行拉明细与分类目录、固定 8 类行
 * 按目录序摊平（显示名取目录 name）、恒展开表模型行直接跟在类型行下且无
 * 折扣模型占位「无折扣」、「清除」把折扣打回空、保存只收非空项并整批上
 * 送（后保存者为准）且成功后关窗回报 saved。
 */

const mocks = vi.hoisted(() => ({
  getDiscountGroupDetails: vi.fn(),
  saveDiscountGroupDetails: vi.fn(),
  listChannelTypes: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  getDiscountGroupDetails: mocks.getDiscountGroupDetails,
  saveDiscountGroupDetails: mocks.saveDiscountGroupDetails,
  listChannelTypes: mocks.listChannelTypes
}))

const group = { id: 7, name: '低价组', enabled: true, priority: 0, weight: 0, updatedAt: 1765300000, updatedName: '张三' } as const

const itemOf = (channelType: string, model: string, rate: number | null) => ({ channelType, model, rate })

const detailsOf = (items: unknown[]) => ({ code: 200, data: { id: 7, name: '低价组', enabled: true, items }})

// 目录口径：value 稳定标识 + name 显示名（落库）；data 直接是数组；enabled = 行打底的资格
const catalogOf = (types: Array<{ value: string; name: string; enabled?: boolean }>) => ({
  code: 200,
  data: types.map((t, i) => ({ id: i + 1, value: t.value, name: t.name, sort: i + 1, newApiType: 0, enabled: t.enabled ?? true }))
})

const EIGHT_TYPES = [
  { value: 'anthropic', name: 'Anthropic' },
  { value: 'openai', name: 'OpenAI' },
  { value: 'ai_studio', name: 'Google AI Studio' },
  { value: 'awsb', name: 'AWS Bedrock' },
  { value: 'azure', name: 'Azure OpenAI' },
  { value: 'azure_claude', name: 'Azure Claude' },
  { value: 'vertexai', name: 'Vertex AI Gemini' },
  { value: 'vertexai_claude', name: 'Vertex AI Claude' }
]

interface DetailRow {
  channelType: string
  lines: Array<{ model: string; rate: number | null }>
}
interface DialogExposed {
  // defineExpose 出来的 ref 在测试里拿到的是壳：断言前一律 .value 展开
  // （直接把 RefImpl 喂给 expect 会让 vitest 的序列化炸出未处理异常）
  rows: Ref<DetailRow[]>
}

/**
 * 经 Harness 挂载：findComponent 永不匹配挂载根本身，直接 mount 弹窗时
 * 拿不到它的 expose（会落进根部的 el-dialog）。Harness 作根、弹窗作子，
 * ref 把 expose 递出来供断言行数据用；saved 计数由 Harness 收着。
 */
async function mountDialog(): Promise<{
  wrapper: ReturnType<typeof mount>
  exposed: DialogExposed
  savedCount: Ref<number>
}> {
  let captured: DialogExposed | null = null
  const savedCount = ref(0)
  const Harness = defineComponent({
    setup() {
      return () =>
        h('div', [
          h(DiscountGroupDetailDialog, {
            ref: (v: unknown) => {
              const exposed = (v as { $?: { exposed?: DialogExposed }} | null)?.$?.exposed
              if (exposed) captured = exposed
            },
            group,
            visible: true,
            onSaved: () => { savedCount.value += 1 }
          })
        ])
    }
  })
  const wrapper = mount(Harness, {
    global: {
      plugins: [ElementPlus],
      stubs: { teleport: true }
    }
  })
  await flushPromises()
  if (!captured) throw new Error('dialog exposed not captured')
  return { wrapper, exposed: captured, savedCount }
}

// 结构化形参：弹窗外层与 .rate-line 局部都能传（jsdom 作用域都能 findAll）
const buttonByText = (
  scope: { findAll: (selector: string) => Array<{ text(): string; trigger(event: string): Promise<void> }> },
  text: string
) =>
  scope.findAll('button').find(b => b.text().replace(/\s/g, '').includes(text))!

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
  // 并集口径的样例：anthropic 两个目录模型一个有折扣一个没有，openai 的
  // gpt-5.2 有折扣；其余 6 类没有行（空类型提示行）
  mocks.getDiscountGroupDetails.mockResolvedValue(detailsOf([
    itemOf('anthropic', 'claude-opus-4-5', 0.8),
    itemOf('anthropic', 'claude-sonnet-4', null),
    itemOf('openai', 'gpt-5.2', 1)
  ]))
  mocks.saveDiscountGroupDetails.mockResolvedValue({ code: 200, data: null })
  mocks.listChannelTypes.mockResolvedValue(catalogOf(EIGHT_TYPES))
})

describe('DiscountGroupDetailDialog', () => {
  it('打开并行拉明细与分类目录，启用分类按目录序成行', async() => {
    const { wrapper, exposed } = await mountDialog()
    expect(mocks.getDiscountGroupDetails).toHaveBeenCalledWith(7)
    expect(mocks.listChannelTypes).toHaveBeenCalled()
    const rows = exposed.rows.value
    expect(rows).toHaveLength(8)
    expect(rows.map(r => r.channelType)).toEqual(EIGHT_TYPES.map(t => t.value))
    const tableText = wrapper.find('.details-table').text()
    // 显示名取目录 name，不走 i18n
    expect(tableText).toContain('Anthropic')
    expect(tableText).toContain('Vertex AI Claude')
    // anthropic 行的已设折扣计数 1/2；空类型的计数 0/0
    expect(tableText).toContain('1 / 2')
    expect(tableText).toContain('0 / 0')
  })

  it('目录停用分类的折扣项补行追在后面，不被吞掉', async() => {
    mocks.getDiscountGroupDetails.mockResolvedValue(detailsOf([
      itemOf('vertexai', 'gemini-3-pro', 0.9),
      itemOf('legacy_type', 'old-model', 0.7)
    ]))
    mocks.listChannelTypes.mockResolvedValue(catalogOf([
      { value: 'vertexai', name: 'Vertex AI Gemini', enabled: false },
      ...EIGHT_TYPES.filter(t => t.value !== 'vertexai')
    ]))
    const { exposed } = await mountDialog()

    const rows = exposed.rows.value
    // 7 行启用分类 + 停用的 vertexai 补行 + 目录外的 legacy_type 补行
    expect(rows.map(r => r.channelType)).toEqual([
      'anthropic', 'openai', 'ai_studio', 'awsb', 'azure', 'azure_claude', 'vertexai_claude',
      'vertexai', 'legacy_type'
    ])
    expect(rows[7].lines).toEqual([{ model: 'gemini-3-pro', rate: 0.9 }])
    expect(rows[8].lines).toEqual([{ model: 'old-model', rate: 0.7 }])
  })

  it('恒展开表：模型行直接跟在类型行下，无折扣模型占位「无折扣」', async() => {
    const { wrapper } = await mountDialog()

    // 无展开/收起把手（expand 列退场）
    expect(wrapper.find('.el-table__expand-column').exists()).toBe(false)

    const tableText = wrapper.find('.details-table').text()
    expect(tableText).toContain('claude-opus-4-5')
    expect(tableText).toContain('claude-sonnet-4')
    const inputs = wrapper.findAll('.el-input-number input')
    expect((inputs[0].element as HTMLInputElement).value).toContain('0.8')
    // 无折扣项：输入框空，placeholder 是「无折扣」
    const empty = inputs[1].element as HTMLInputElement
    expect(empty.value).toBe('')
    expect(empty.placeholder).toContain('无折扣')
  })

  it('清除把折扣打回空：行保留、输入框清空', async() => {
    const { wrapper, exposed } = await mountDialog()

    const lineRow = wrapper.findAll('.details-table .el-table__row.row-line')[0]
    await buttonByText(lineRow, '清除').trigger('click')
    await flushPromises()

    // 行保留（数据没被摘掉），只是折扣打回空
    const line = exposed.rows.value[0].lines[0]
    expect(line.model).toBe('claude-opus-4-5')
    expect(line.rate).toBeNull()
    const input = lineRow.find('.el-input-number input')
    expect((input.element as HTMLInputElement).value).toBe('')
  })

  it('保存只收非空项并整批上送（后保存者为准），成功后关窗回报 saved', async() => {
    const { wrapper, savedCount } = await mountDialog()

    // 输入框序：anthropic 两行在前，第三枚是 openai 的 gpt-5.2（1 → 0.5）
    const inputs = wrapper.findAll('.el-input-number input')
    await inputs[2].setValue('0.5')

    await buttonByText(wrapper, '保存').trigger('click')
    await flushPromises()

    expect(mocks.saveDiscountGroupDetails).toHaveBeenCalledTimes(1)
    const [groupId, items] = mocks.saveDiscountGroupDetails.mock.calls[0] as [number, Array<{ channelType: string; model: string; rate: number }>]
    expect(groupId).toBe(7)
    // 无折扣的 claude-sonnet-4 不上送；改过的值以最新为准
    expect(items).toEqual([
      { channelType: 'anthropic', model: 'claude-opus-4-5', rate: 0.8 },
      { channelType: 'openai', model: 'gpt-5.2', rate: 0.5 }
    ])
    // 保存成功提示 + saved 事件（宿主拿去刷清单）
    expect(document.querySelector('.el-message')?.textContent).toContain('折扣明细已保存')
    expect(savedCount.value).toBe(1)
  })

  it('空类型给空提示行，不出输入框', async() => {
    const { wrapper } = await mountDialog()

    expect(wrapper.find('.details-table').text()).toContain('该类型暂无模型')
    // 全表只有 3 枚输入框：anthropic 两行 + openai 一行（6 个空类型没有）
    expect(wrapper.findAll('.el-input-number').length).toBe(3)
  })
})
