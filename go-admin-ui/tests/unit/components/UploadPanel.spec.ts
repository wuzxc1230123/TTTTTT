import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { nextTick } from 'vue'
import ElementPlus from 'element-plus'
import { i18n } from '@/lang'
import UploadPanel from '@/components/nasub/UploadPanel.vue'

/**
 * 上号面板的提交幂等键（request_id）：一次提交一个键。
 *  - 拿到成功响应（含服务端判定的回放）即换新键——表单保留着、下一批密钥
 *    接着贴，沿用旧键会被服务端当成上一次的重试整批回放，第二批密钥一个都
 *    推不出去；
 *  - 没拿到成功响应（网络失败）不动键——重试靠它让服务端去重；
 *  - 服务端回放（replayed=true）时弹窗如实说明「返回的是已有批次」，不报成
 *    「提交了 0 个渠道」。
 * 子组件与在 jsdom 里跑不起来的控件打桩，API 打桩；表单状态经 vm 直接
 * 摆好——本 spec 只验证提交这一步怎么用幂等键。
 */

const mocks = vi.hoisted(() => ({
  addChannel: vi.fn(),
  listChannelTypes: vi.fn()
}))

vi.mock('@/api/nasub', () => mocks)

vi.mock('vue-router', () => ({ useRoute: () => ({ query: {}}) }))

vi.mock('element-plus', async importOriginal => ({
  ...(await importOriginal<typeof import('element-plus')>()),
  ElMessage: { error: vi.fn(), success: vi.fn(), warning: vi.fn() },
  ElMessageBox: { alert: vi.fn() }
}))

const okResponse = (label: string, ids: number[], replayed = false) => ({
  code: 200,
  data: {
    label,
    ids,
    replayed,
    matches: ids.map((id, i) => ({
      template_id: i + 1, pool_id: 9, template_name: `tpl-${i + 1}`,
      models: 'claude-x', ok: true, newapi_id: 100 + i, channel_id: id
    }))
  }
})

const sent = (n: number) => mocks.addChannel.mock.calls[n]?.[0] as Record<string, unknown>

/** 本 spec 用到的面板内部状态（<script setup> 的绑定经 vm 可读写）。 */
interface Panel {
  pickedType: number
  pickedGroup: number
  pickedModels: string[]
  label: string
  keyRaw: string
  ready: boolean
  requestId: string
  submitting: boolean
  result: { visible: boolean; replayed: boolean; replayedCount: number; lines: number; keptLines: number }
  loop: { active: boolean; done: number; total: number }
  submit: () => Promise<void>
  runSubmit: () => Promise<void>
  runSubmitLines: (lines: string[]) => Promise<void>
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

beforeEach(() => {
  mocks.addChannel.mockReset()
  mocks.listChannelTypes.mockReset().mockResolvedValue({ code: 200, data: [] })
})

async function mountPanel() {
  const wrapper = mount(UploadPanel, {
    global: {
      plugins: [ElementPlus, i18n],
      stubs: {
        teleport: true,
        // 面板自己的职责之外的子组件：只占位，不参与
        CategoryPicker: { props: ['typeId', 'types'], emits: ['update:typeId'], template: '<div class="category-stub" />' },
        ChannelKeyInput: {
          props: ['content', 'mode', 'keyPlaceholder'],
          emits: ['update:content'],
          template: '<div class="key-stub" :data-ph="keyPlaceholder" />'
        },
        CodeJsonEditor: true,
        ProviderFields: true,
        // 真 el-select / el-tabs 在 jsdom 里跑不起来（弹层与尺寸观察链）
        'el-select': {
          props: ['modelValue', 'multiple', 'filterable', 'placeholder', 'disabled'],
          emits: ['update:modelValue'],
          template: '<div class="select-stub" />'
        },
        'el-option': true,
        'el-tabs': { props: ['modelValue'], emits: ['update:modelValue'], template: '<div class="tabs-stub"><slot /></div>' },
        'el-tab-pane': { props: ['name', 'disabled', 'label'], template: '<div><slot name="label" /><slot /></div>' },
        'el-collapse': { props: ['modelValue'], emits: ['update:modelValue'], template: '<div><slot /></div>' },
        'el-collapse-item': { props: ['name', 'title'], template: '<div><slot name="title" /><slot /></div>' },
        'el-icon': { template: '<i><slot /></i>' }
      }
    }
  })
  await flushPromises()
  return wrapper
}

/** 摆好一份可提交的表单：Anthropic（14，无类型附加字段）+ 分组 + 模型 + 标识 + 密钥。 */
async function fillForm(vm: Panel) {
  vm.pickedType = 14
  await nextTick() // 换分类会重置分组/模型/密钥，之后再摆
  vm.pickedGroup = 3
  await nextTick()
  vm.pickedModels = ['claude-x']
  vm.label = 'batch'
  vm.keyRaw = 'sk-ant-first'
  await nextTick()
  expect(vm.ready).toBe(true)
}

describe('UploadPanel 提交幂等键', () => {
  it('成功后换新键：下一批不顶着上一次的键提交', async() => {
    const w = await mountPanel()
    const vm = w.vm as unknown as Panel
    await fillForm(vm)
    const firstKey = vm.requestId

    mocks.addChannel.mockResolvedValueOnce(okResponse('batch-1', [11]))
    await vm.runSubmit()

    expect(sent(0).request_id).toBe(firstKey)
    expect(vm.result.visible).toBe(true)
    expect(vm.result.replayed).toBe(false)
    expect(vm.requestId).not.toBe(firstKey)

    // 表单保留、密钥就地清空；贴上下一批密钥再提交，带的是新键
    expect(vm.keyRaw).toBe('')
    const secondKey = vm.requestId
    vm.keyRaw = 'sk-ant-second'
    mocks.addChannel.mockResolvedValueOnce(okResponse('batch-2', [12]))
    await vm.runSubmit()

    expect(sent(1).request_id).toBe(secondKey)
    expect(secondKey).not.toBe(firstKey)
  })

  it('网络失败不动键：重试带同一个键，服务端回放时弹窗如实说明', async() => {
    const w = await mountPanel()
    const vm = w.vm as unknown as Panel
    await fillForm(vm)
    const key = vm.requestId

    mocks.addChannel.mockRejectedValueOnce(new Error('timeout'))
    await expect(vm.runSubmit()).rejects.toThrow('timeout')

    expect(vm.requestId).toBe(key)
    expect(vm.result.visible).toBe(false) // 没拿到回执，不弹结果
    expect(vm.submitting).toBe(false)

    // 同一份请求重发：键不变；服务端判定是重复提交，回放原批次
    mocks.addChannel.mockResolvedValueOnce(okResponse('batch-1', [11, 12], true))
    await vm.runSubmit()
    await nextTick()

    expect(sent(1).request_id).toBe(key)
    expect(vm.result.replayed).toBe(true)
    expect(vm.result.replayedCount).toBe(2)
    // 回放也是拿到了成功响应：这之后是新的提交，换键
    expect(vm.requestId).not.toBe(key)

    const html = w.html()
    expect(html).toContain(i18n.global.t('nasub.upload.replayTitle'))
    expect(html).toContain('batch-1')
    expect(html).toContain(i18n.global.t('nasub.upload.replayHint'))
  })

  it('常规成功不弹回放文案', async() => {
    const w = await mountPanel()
    const vm = w.vm as unknown as Panel
    await fillForm(vm)

    mocks.addChannel.mockResolvedValueOnce(okResponse('batch-1', [11]))
    await vm.runSubmit()
    await nextTick()

    const html = w.html()
    expect(html).toContain(i18n.global.t('nasub.upload.resultTitle', { count: 1 }))
    expect(html).not.toContain(i18n.global.t('nasub.upload.replayTitle'))
  })
})

/** Azure 的三段式密钥占位（资源段|密钥|API版本）：类型注册表按 Tab 下发——
 *  单个上传用单行示例，批量（聚合）用一行一把的多行示例；其余类型不带
 *  占位，回落 ChannelKeyInput 的通用文案。 */
describe('UploadPanel 密钥占位随类型（Azure 三段式）', () => {
  it('Azure：单个 Tab 单行示例，批量 Tab 多行示例；其他类型回落通用占位', async() => {
    const w = await mountPanel()
    const vm = w.vm as unknown as Panel & { activeTab: string }
    vm.pickedType = 3 // Azure
    await nextTick()
    const ph = () => w.get('.key-stub').attributes('data-ph')
    // 默认落在单个上传 Tab
    expect(ph()).toBe('citoai-xxx|ApiKey|2025-04-01-preview')
    // 实时校验（keyValidator='azure'）：不合规密钥就地报错并给出统计行
    vm.keyRaw = 'abc'
    await nextTick()
    expect(w.get('.key-format-error').text()).toContain('第 1 行')
    expect(w.get('.key-stats').text()).toContain('格式错误 1 条')
    // 合格密钥：错误消失，统计进「可上传」
    vm.keyRaw = 'citoai-xxx|abcd|2025-04-01-preview'
    await nextTick()
    expect(w.find('.key-format-error').exists()).toBe(false)
    expect(w.get('.key-stats').text()).toContain('可上传 1 条')
    vm.activeTab = 'batch'
    await nextTick()
    expect(ph()).toBe('resource-a|key1|2025-04-01-preview\nresource-b|key2|2025-04-01-preview')
    // 非 Azure 类型：注册表没有占位字段，空串交给 ChannelKeyInput 的默认
    vm.pickedType = 41 // Vertex AI（有类型字段但无占位）
    await nextTick()
    expect(ph()).toBe('')
    w.unmount()
  })

  it('OpenAI：占位 sk-...，统计只数行无格式项', async() => {
    const w = await mountPanel()
    const vm = w.vm as unknown as Panel
    vm.pickedType = 1 // OpenAI
    await nextTick()
    expect(w.get('.key-stub').attributes('data-ph')).toBe('sk-...')
    // 任意非空行都计「可上传」，没有格式错误项与报错行
    vm.keyRaw = 'sk-aaa\nnot-a-key'
    await nextTick()
    const stats = w.get('.key-stats').text()
    expect(stats).toContain('可上传 2 条')
    expect(stats).not.toContain('格式错误')
    expect(w.find('.key-format-error').exists()).toBe(false)
    w.unmount()
  })

  it('Gemini：占位 AIza...，统计只数行无格式项（对齐 tokenrio AI Studio · Gemini）', async() => {
    const w = await mountPanel()
    const vm = w.vm as unknown as Panel
    vm.pickedType = 24 // Gemini
    await nextTick()
    expect(w.get('.key-stub').attributes('data-ph')).toBe('AIza...')
    vm.keyRaw = 'AIza-aaa\nwhatever'
    await nextTick()
    const stats = w.get('.key-stats').text()
    expect(stats).toContain('可上传 2 条')
    expect(stats).not.toContain('格式错误')
    expect(w.find('.key-format-error').exists()).toBe(false)
    w.unmount()
  })

  it('Anthropic：占位 sk-ant-...，统计只数行无格式项（对齐 tokenrio 官方 API）', async() => {
    const w = await mountPanel()
    const vm = w.vm as unknown as Panel
    vm.pickedType = 14 // Anthropic
    await nextTick()
    expect(w.get('.key-stub').attributes('data-ph')).toBe('sk-ant-...')
    vm.keyRaw = 'sk-ant-aaa\nwhatever'
    await nextTick()
    const stats = w.get('.key-stats').text()
    expect(stats).toContain('可上传 2 条')
    expect(stats).not.toContain('格式错误')
    expect(w.find('.key-format-error').exists()).toBe(false)
    w.unmount()
  })

  it('OpenRouter：占位 sk-or-v1-...，统计只数行无格式项（对齐 tokenrio 默认分组）', async() => {
    const w = await mountPanel()
    const vm = w.vm as unknown as Panel
    vm.pickedType = 20 // OpenRouter
    await nextTick()
    expect(w.get('.key-stub').attributes('data-ph')).toBe('sk-or-v1-...')
    vm.keyRaw = 'sk-or-v1-aaa\nwhatever'
    await nextTick()
    const stats = w.get('.key-stats').text()
    expect(stats).toContain('可上传 2 条')
    expect(stats).not.toContain('格式错误')
    expect(w.find('.key-format-error').exists()).toBe(false)
    w.unmount()
  })

  it('AWS：形态胶囊切换提示与校验（Bedrock 只数行 / Claude 代理验 密钥,BaseURL+白名单）', async() => {
    const w = await mountPanel()
    const vm = w.vm as unknown as Panel & { keyMode: string }
    vm.pickedType = 33 // AWS
    await nextTick()
    // 默认 Bedrock 形态、单个上传 Tab：单行占位、只数行
    expect(w.get('.key-stub').attributes('data-ph')).toBe('AKIAxxx1|secret1')
    vm.keyRaw = 'abc\nAKIA123|secret'
    await nextTick()
    expect(w.get('.key-stats').text()).toContain('可上传 2 条')
    expect(w.get('.key-stats').text()).not.toContain('格式错误')
    // 切到 Claude 代理形态：占位与校验口径随胶囊切换（仍在单个 Tab）
    vm.keyMode = 'claudeProxy'
    await nextTick()
    expect(w.get('.key-stub').attributes('data-ph')).toBe('sk-ant-xxx1,https://a.api.aws')
    // claude_proxy 口径下逐行验形状：abc 缺 BaseURL 报错，合法行计可上传
    vm.keyRaw = 'abc\nsk-ant-a,https://bedrock-mantle.us-east-1.api.aws'
    await nextTick()
    expect(w.get('.key-format-error').text()).toContain('第 1 行')
    expect(w.get('.key-stats').text()).toContain('格式错误 1 条')
    expect(w.get('.key-stats').text()).toContain('可上传 1 条')
    // 白名单外的 Base URL 点名「不在白名单」
    vm.keyRaw = 'sk-ant-a,https://evil.example'
    await nextTick()
    expect(w.get('.key-format-error').text()).toContain('不在白名单')
    // 合法行：错误消失
    vm.keyRaw = 'sk-ant-a,https://bedrock-mantle.us-east-1.api.aws'
    await nextTick()
    expect(w.find('.key-format-error').exists()).toBe(false)
    w.unmount()
  })
})

/** 单个上传 Tab 的逐行提交：多行密钥一行一行解析，每行各走一次单个上号
 *  （mode=single）——每行各成一个批次（主表行）、每行的命中模板各落一把该
 *  行密钥的子渠道。顺序执行，成功行就地清出输入框；失败的行与其后未试的
 *  行留在框里，修好后可直接重提，失败行沿用旧幂等键（服务端按它去重）。
 *  Vertex JSON（整段凭据）与强制单个的类型不逐行：整段原样一次提交。 */
describe('UploadPanel 单个上传逐行提交', () => {
  it('多行密钥逐行单独提交：每行一次单个上号、独立幂等键，成功后输入框清空并弹逐行回执', async() => {
    const w = await mountPanel()
    const vm = w.vm as unknown as Panel
    await fillForm(vm)
    vm.keyRaw = 'sk-ant-a\nsk-ant-b\nsk-ant-c'
    await nextTick()

    mocks.addChannel.mockResolvedValue(okResponse('batch', [11]))
    await vm.runSubmitLines(['sk-ant-a', 'sk-ant-b', 'sk-ant-c'])

    expect(mocks.addChannel).toHaveBeenCalledTimes(3)
    expect(sent(0).key).toBe('sk-ant-a')
    expect(sent(1).key).toBe('sk-ant-b')
    expect(sent(2).key).toBe('sk-ant-c')
    for (const n of [0, 1, 2]) expect(sent(n).mode).toBe('single')
    const ids = [0, 1, 2].map(n => sent(n).request_id as string)
    expect(new Set(ids).size).toBe(3) // 一行一键
    expect(vm.loop.total).toBe(3)
    expect(vm.loop.active).toBe(false)
    // 全部成功：输入框清空，回执按逐行口径说话
    expect(vm.keyRaw).toBe('')
    expect(vm.result.visible).toBe(true)
    expect(vm.result.lines).toBe(3)
    expect(vm.result.keptLines).toBe(0)
    const html = w.html()
    expect(html).toContain(i18n.global.t('nasub.upload.resultLoopBatch', { label: 'batch', lines: 3 }))
    expect(html).toContain(i18n.global.t('nasub.upload.resultKeyCleared'))
  })

  it('submit 入口按行数分流：多行去重后逐行提交，单行走原路径原样提交', async() => {
    const w = await mountPanel()
    const vm = w.vm as unknown as Panel
    await fillForm(vm)
    // 多行（含重复行）：scanKeys 去重保序后逐行提交
    vm.keyRaw = 'sk-ant-a\nsk-ant-a\nsk-ant-b'
    await nextTick()
    mocks.addChannel.mockResolvedValue(okResponse('batch', [11]))
    await vm.submit()
    await flushPromises()
    expect(mocks.addChannel).toHaveBeenCalledTimes(2)
    expect(sent(0).key).toBe('sk-ant-a')
    expect(sent(1).key).toBe('sk-ant-b')

    // 单行：走原路径，原文原样一次提交（trim 交给后端 CleanKey）
    mocks.addChannel.mockClear()
    vm.keyRaw = '  sk-ant-single  '
    await vm.submit()
    await flushPromises()
    expect(mocks.addChannel).toHaveBeenCalledTimes(1)
    expect(sent(0).key).toBe('  sk-ant-single  ')
  })

  it('中途失败：失败行与其后未试行留框，成功行弹逐行回执；重提时失败行沿用旧幂等键', async() => {
    const w = await mountPanel()
    const vm = w.vm as unknown as Panel
    await fillForm(vm)
    mocks.addChannel.mockResolvedValueOnce(okResponse('batch-1', [11]))
      .mockRejectedValueOnce(new Error('boom'))
    await vm.runSubmitLines(['sk-a', 'sk-b', 'sk-c'])

    expect(mocks.addChannel).toHaveBeenCalledTimes(2)
    // 成功的 sk-a 清出；sk-b（失败）与 sk-c（未试）留在框里
    expect(vm.keyRaw).toBe('sk-b\nsk-c')
    expect(vm.result.visible).toBe(true)
    expect(vm.result.lines).toBe(3)
    expect(vm.result.keptLines).toBe(2)
    const html = w.html()
    expect(html).toContain(i18n.global.t('nasub.upload.resultLoopBatch', { label: 'batch', lines: 3 }))
    expect(html).toContain(i18n.global.t('nasub.upload.resultLinesKept', { n: 2 }))

    // 重提留框的行：失败行沿用旧幂等键（超时场景服务端按它去重，不会重复建）
    const failedId = sent(1).request_id
    mocks.addChannel.mockResolvedValue(okResponse('batch-2', [21]))
    await vm.runSubmitLines(['sk-b', 'sk-c'])
    expect(sent(2).request_id).toBe(failedId)
  })

  it('首个行就失败：不弹回执（错误已由 request 层弹过），整框留原行', async() => {
    const w = await mountPanel()
    const vm = w.vm as unknown as Panel
    await fillForm(vm)
    mocks.addChannel.mockRejectedValueOnce(new Error('boom'))
    await vm.runSubmitLines(['sk-a', 'sk-b'])
    expect(mocks.addChannel).toHaveBeenCalledTimes(1)
    expect(vm.keyRaw).toBe('sk-a\nsk-b')
    expect(vm.result.visible).toBe(false)
    expect(vm.submitting).toBe(false)
  })

  it('Vertex JSON 与强制单个的类型不逐行：整段原样一次提交', async() => {
    const w = await mountPanel()
    const vm = w.vm as unknown as Panel
    await fillForm(vm)
    // Vertex（41）默认服务账号 JSON 口径：多行是整段凭据的缩进，不是多把
    vm.pickedType = 41
    await nextTick() // 换分类会重置分组/模型/密钥，之后再摆
    vm.pickedGroup = 3
    await nextTick()
    vm.pickedModels = ['gemini-x']
    vm.label = 'batch'
    mocks.addChannel.mockResolvedValue(okResponse('batch', [11]))
    vm.keyRaw = '{"a":1}\n{"b":2}'
    await vm.submit()
    await flushPromises()
    expect(mocks.addChannel).toHaveBeenCalledTimes(1)
    expect(sent(0).key).toBe('{"a":1}\n{"b":2}')

    // Codex（57）强制单个：多行原文一次提交（整段 JSON 是一把）
    mocks.addChannel.mockClear()
    vm.pickedType = 57
    await nextTick()
    vm.pickedGroup = 3
    await nextTick()
    vm.pickedModels = ['codex-x']
    vm.keyRaw = '{"codex":1}\ntrailing'
    await vm.submit()
    await flushPromises()
    expect(mocks.addChannel).toHaveBeenCalledTimes(1)
    expect(sent(0).key).toBe('{"codex":1}\ntrailing')
  })
})
