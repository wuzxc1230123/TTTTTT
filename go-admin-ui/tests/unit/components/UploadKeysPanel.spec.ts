import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { defineComponent } from 'vue'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import UploadKeysPanel from '@/components/nasub/UploadKeysPanel.vue'

/**
 * 上传密钥面板（v4 一屏版：双栏平铺 + 高级选项直显 + 提交行钉底，纯上传
 * 面——列表与生命周期在密钥管理页）：守的主线——分类下拉 = 目录行本身
 * （候选来自工作台 /upload-options，服务端已过滤「启用站点 × 启用规则 ×
 * 有可推模型 × 有类型码」；未知 value 兜底）；提交 channelType = 所选
 * value（上游分组不在此展示——运营概念后台自动处理，载荷不带 group）；上
 * 传模板随目录 value 切换（专属占位 + 多行完整格式说明 + Vertex JSON 上
 * 传区 + awsb_proxy 行内 BaseURL 白名单）；Azure 三段式逐行段校验；单个/
 * 批量分段控件收在密钥栏头部（批量口径占位与逐行拆分）；高级选项直显不
 * 折叠且至少选一个模型才可提交；速率保护 = RPM/TPM 两个并排下拉（默认
 * 不限 = 0，选档随载荷）；AWS Bedrock 密钥形式二选一不混传；批量计数去
 * 重与行数上限；提交载荷与幂等键（成功换新/失败保留）；单个多行非 JSON
 * 禁提交；Vertex 部署地区：默认区域下拉默认 global、专用行组装 JSON；
 * 回执弹窗的回放口径。
 */

const mocks = vi.hoisted(() => ({
  listSupplyKeyOptions: vi.fn(),
  uploadKeys: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listSupplyKeyOptions: mocks.listSupplyKeyOptions,
  uploadKeys: mocks.uploadKeys
}))

const optionRow = (over: Partial<{ value: string; name: string; typeCode: number; groups: string[]; models: string[] }> = {}) => ({
  value: 'anthropic', name: 'Anthropic', typeCode: 14,
  groups: ['vip', 'std'], models: ['claude-opus-4-5', 'claude-sonnet-4'], ...over
})

const receipt = (over: Record<string, unknown> = {}) => ({
  code: 200,
  data: {
    label: 'auto-20261209-120000-ab12', replayed: false, keyCount: 2, tasks: 4,
    matches: [{ siteId: 1, siteName: '站点一', group: 'vip', split: 2, models: 3, keys: 2 }],
    skipped: [], ...over
  }
})

// 默认种子：6 个目录 value 各成一张扁平卡（无品牌归组、无胶囊），顺序 =
// upload-options 行序。
const seedOptions = [
  optionRow(),
  optionRow({ value: 'openai', name: 'OpenAI', typeCode: 1, groups: undefined, models: undefined }),
  optionRow({ value: 'awsb', name: 'AWS Bedrock', typeCode: 33, groups: undefined, models: ['claude-3-7-sonnet'] }),
  optionRow({ value: 'awsb_proxy', name: 'Claude 代理 (api.aws) · 新版', typeCode: 33, groups: undefined, models: ['claude-sonnet-4'] }),
  optionRow({ value: 'azure', name: 'Azure OpenAI', typeCode: 3, groups: undefined, models: ['gpt-4o'] }),
  optionRow({ value: 'azure_claude', name: 'Azure Claude', typeCode: 3, groups: undefined, models: undefined })
]

// 部署地区下拉的真 ElSelect 在 jsdom 里会递归重渲染（filterable 宽度计
// 算回环），与 select-v2 同法 stub 成哑组件——测试里按组件定义找它发值
const ElSelectStub = defineComponent({
  name: 'ElSelect',
  props: { modelValue: { type: String, default: '' }},
  emits: ['update:modelValue'],
  template: '<div class="el-select" />'
})

async function mountPanel(selectModels = true) {
  const wrapper = mount(UploadKeysPanel, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        ElSelect: ElSelectStub,
        ElSelectV2: {
          props: ['modelValue', 'options'],
          emits: ['update:modelValue'],
          template: '<div />'
        }
      }
    }
  })
  await flushPromises()
  if (selectModels) await selectAllModels(wrapper)
  return wrapper
}

const buttonByText = (wrapper: ReturnType<typeof mount>, text: string) =>
  wrapper.findAll('button').find(b => b.text().replace(/\s/g, '').includes(text))!

// el-radio-button 的选中要落在内部 input 上（label 根上的 click 在 jsdom
// 里不激活；jsdom 的 radio click 也不派发 change——手动置 checked 再触发）
async function pickRadio(wrapper: ReturnType<typeof mount>, scope: string, index: number) {
  const input = wrapper.findAll(`${scope} .el-radio-button input`)[index]
  ;(input.element as HTMLInputElement).checked = true
  await input.trigger('change')
}

// 单个/批量口径：密钥栏头部的分段控件切到批量档
async function pickMode(wrapper: ReturnType<typeof mount>) {
  await pickRadio(wrapper, '.pane-heading-row', 1)
}

// 部署地区下拉（.region-edit 里的 ElSelect；速率 RPM/TPM 两下拉也是
// ElSelectStub，按 DOM 归属过滤开）
const regionSelectsOf = (wrapper: ReturnType<typeof mount>) =>
  wrapper.findAllComponents(ElSelectStub)
    .filter(w => (w.element as HTMLElement).closest('.region-edit'))

// 密钥 textarea：.pane-key 里唯一的 textarea（备注字段已删）
const keyTextarea = (wrapper: ReturnType<typeof mount>) => wrapper.find('.pane-key textarea')

async function selectAllModels(wrapper: ReturnType<typeof mount>) {
  const select = wrapper.findComponent({ ref: 'modelSelect' })
  if (select.exists()) {
    const models = (select.props('options') as { value: string }[]).map(option => option.value)
    select.vm.$emit('update:modelValue', models)
    await flushPromises()
  }
}

beforeAll(() => {
  if (!('ResizeObserver' in globalThis)) {
    globalThis.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    }
  }
  if (typeof globalThis.matchMedia !== 'function') {
    globalThis.matchMedia = (query: string) => ({
      matches: false, media: query, onchange: null,
      addEventListener() { /* noop */ }, removeEventListener() { /* noop */ },
      addListener() { /* noop */ }, removeListener() { /* noop */ }, dispatchEvent: () => false
    }) as MediaQueryList
  }
})

beforeEach(() => {
  vi.clearAllMocks()
  document.body.innerHTML = ''
  mocks.listSupplyKeyOptions.mockResolvedValue({ code: 200, data: seedOptions })
  mocks.uploadKeys.mockResolvedValue(receipt())
})

describe('UploadKeysPanel', () => {
  it('渠道下拉使用目录选项并默认选中第一项', async() => {
    const wrapper = await mountPanel()
    const select = wrapper.findComponent({ ref: 'categorySelect' })
    expect(select.props('options')).toEqual(seedOptions.map(item => ({ label: item.name, value: item.value })))
    expect(select.props('modelValue')).toBe('anthropic')
  })

  it('上传模板：占位与格式说明随所选卡的目录 value 切换；批量换逐行占位', async() => {
    const wrapper = await mountPanel()
    // 默认 anthropic：sk-ant 专属占位 + 格式说明框
    expect(keyTextarea(wrapper).attributes('placeholder')).toContain('sk-ant')
    expect(wrapper.find('.template-alert').text()).toContain('sk-ant-')

    // 切到 OpenAI 卡：占位与说明换成 OpenAI 口径
    wrapper.findComponent({ ref: 'categorySelect' }).vm.$emit('update:modelValue', seedOptions[1].value)
    await flushPromises()
    await flushPromises()
    expect(keyTextarea(wrapper).attributes('placeholder')).toContain('sk-')
    expect(wrapper.find('.template-alert').text()).toContain('官方地址')

    // 切到 AWS Bedrock 卡：AK/SK 占位
    wrapper.findComponent({ ref: 'categorySelect' }).vm.$emit('update:modelValue', seedOptions[2].value)
    await flushPromises()
    await flushPromises()
    expect(keyTextarea(wrapper).attributes('placeholder')).toContain('AKIA')

    // 切到 Claude 代理 (api.aws) · 新版卡：行内 BaseURL 占位（不复用 awsb 模板）
    wrapper.findComponent({ ref: 'categorySelect' }).vm.$emit('update:modelValue', seedOptions[3].value)
    await flushPromises()
    await flushPromises()
    expect(keyTextarea(wrapper).attributes('placeholder')).toContain('bedrock-mantle')
    expect(wrapper.find('.template-alert').text()).toContain('bedrock-runtime')

    // 批量 Tab：占位换逐行多把的样子
    await pickMode(wrapper)
    expect(keyTextarea(wrapper).attributes('placeholder')).toContain('\n')
  })

  it('提交 channelType = 所选卡的目录 value（一级扁平）', async() => {
    const wrapper = await mountPanel()
    await pickMode(wrapper)

    // AWS Bedrock 卡
    wrapper.findComponent({ ref: 'categorySelect' }).vm.$emit('update:modelValue', seedOptions[2].value)
    await flushPromises()
    await selectAllModels(wrapper)
    await keyTextarea(wrapper).setValue('AKIA1|secret1\n')
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[0][0].channelType).toBe('awsb')

    // 换 Claude 代理卡再提：channelType 跟着卡走
    wrapper.findComponent({ ref: 'categorySelect' }).vm.$emit('update:modelValue', seedOptions[3].value)
    await flushPromises()
    await selectAllModels(wrapper)
    await keyTextarea(wrapper).setValue('sk-ant-a https://bedrock-mantle.us-east-1.api.aws\n')
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[1][0].channelType).toBe('awsb_proxy')
  })

  it('awsb：选择 Base URL 格式后校验地址，并使用统一分类提交', async() => {
    const wrapper = await mountPanel()
    wrapper.findComponent({ ref: 'categorySelect' }).vm.$emit('update:modelValue', 'awsb')
    await flushPromises()
    await selectAllModels(wrapper)
    await pickRadio(wrapper, '.key-format-row', 2)
    await flushPromises()
    await keyTextarea(wrapper).setValue('sk-ant-a https://evil.example.com')
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(true)
    await keyTextarea(wrapper).setValue('sk-ant-a https://bedrock-mantle.us-east-1.api.aws')
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[0][0]).toMatchObject({
      channelType: 'awsb', key: 'sk-ant-a https://bedrock-mantle.us-east-1.api.aws'
    })
  })

  it('awsb_proxy：行内 BaseURL 逐行校验，坏行禁提交并点名行号；官方地址放行', async() => {
    const wrapper = await mountPanel()
    wrapper.findComponent({ ref: 'categorySelect' }).vm.$emit('update:modelValue', seedOptions[3].value)
    await flushPromises()
    await selectAllModels(wrapper)
    await pickMode(wrapper)

    const textarea = keyTextarea(wrapper)
    await textarea.setValue('sk-ant-a\nsk-ant-b https://evil.example.com')
    await flushPromises()
    expect(wrapper.find('.key-hint').text()).toContain('第 1 行')
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(true)

    await textarea.setValue('sk-ant-a https://bedrock-mantle.us-east-1.api.aws\nsk-ant-b,https://bedrock-runtime.eu-west-3.amazonaws.com')
    await flushPromises()
    expect(wrapper.find('.key-hint').text()).toContain('已识别 2 把密钥')
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(false)
  })

  it('Azure 三段式：批量逐行段校验，坏行禁提交并点名行号', async() => {
    const wrapper = await mountPanel()
    wrapper.findComponent({ ref: 'categorySelect' }).vm.$emit('update:modelValue', seedOptions[4].value)
    await flushPromises() // azure
    await selectAllModels(wrapper)
    await pickMode(wrapper)

    const textarea = keyTextarea(wrapper)
    await textarea.setValue('res-a|key1\nres-b|key2|v1')
    await flushPromises()
    expect(wrapper.find('.key-hint').text()).toContain('第 1 行')
    expect(wrapper.find('.key-hint').text()).toContain('3 段')
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(true)

    await textarea.setValue('res-a|key1|v1\nres-b|key2|v1')
    await flushPromises()
    expect(wrapper.find('.key-hint').text()).toContain('已识别 2 把密钥')
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(false)
  })

  it('Vertex 双格式：密钥格式/录入方式切换行 + 拖传热区 + 部署地区下拉（仅 Vertex 出）', async() => {
    mocks.listSupplyKeyOptions.mockResolvedValue({ code: 200, data: [
      optionRow({ value: 'vertexai', name: 'Vertex AI Gemini', typeCode: 41, models: ['gemini-2.0-flash'] })
    ] })
    const wrapper = await mountPanel()

    // 双格式切换行：默认 服务账号 JSON + 上传文件 → 热区出现、文本框收起
    expect(wrapper.find('.key-format-row').exists()).toBe(true)
    expect(wrapper.find('.dropzone').exists()).toBe(true)
    expect(wrapper.findAll('.key-format-row .el-radio-button')).toHaveLength(4)
    expect(wrapper.find('.dropzone').text()).toContain('拖到这里')
    expect(wrapper.find('.dropzone').text()).toContain('64KB')

    // 部署地区编辑器：默认区域下拉带 global 默认值（含常用区域候选）
    expect(wrapper.find('.region-edit').exists()).toBe(true)
    const regionSelects = regionSelectsOf(wrapper)
    expect(regionSelects.length).toBe(1)
    expect(regionSelects[0].props('modelValue')).toBe('global')

    // 切到粘贴文本（默认单个档）：textarea 出现，占位为服务账号 JSON 口径
    await pickRadio(wrapper, '.key-format-row', 3)
    await flushPromises()
    const textarea = keyTextarea(wrapper)
    expect((textarea.element as HTMLTextAreaElement).placeholder).toContain('service_account')

    // 切 API Key 格式：说明换成纯 AIza 口径、占位换 AIza
    await pickRadio(wrapper, '.key-format-row', 1)
    await flushPromises()
    expect(wrapper.find('.template-alert').text()).toContain('AIza')
    expect((keyTextarea(wrapper).element as HTMLTextAreaElement).placeholder).toContain('AIza')

    // 非 Vertex 分类：不出格式切换行与部署地区编辑器
    mocks.listSupplyKeyOptions.mockResolvedValue({ code: 200, data: [optionRow()] })
    const plain = await mountPanel()
    expect(plain.find('.key-format-row').exists()).toBe(false)
    expect(plain.find('.region-edit').exists()).toBe(false)
  })

  it('Vertex 部署地区：默认区域下拉默认 global 直接上送；加专用行送 JSON（default 在前）', async() => {
    mocks.listSupplyKeyOptions.mockResolvedValue({ code: 200, data: [
      optionRow({ value: 'vertexai', name: 'Vertex AI Gemini', typeCode: 41, models: ['gemini-2.0-flash'] })
    ] })
    const wrapper = await mountPanel()
    await pickMode(wrapper)
    // 粘贴文本模式灌一把 API Key
    await pickRadio(wrapper, '.key-format-row', 3)
    await keyTextarea(wrapper).setValue('AIza-a\n')

    // 无专用行：region = 纯 'global'（下拉的默认值）
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[0][0].region).toBe('global')
    await keyTextarea(wrapper).setValue('AIza-a\n')

    // 加模型专用区域行：模型名输入 + 区域下拉，region = JSON（default 在前）
    await buttonByText(wrapper, '添加模型区域').trigger('click')
    const rowInputs = wrapper.findAll('.region-row input')
    await rowInputs[0].setValue('gemini-2.0-flash')
    regionSelectsOf(wrapper)[1].vm.$emit('update:modelValue', 'europe-west2')
    await flushPromises()
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[1][0].region).toBe('{"default":"global","gemini-2.0-flash":"europe-west2"}')

    // 默认区域下拉换值：有专用行时随 JSON 的 default 走
    regionSelectsOf(wrapper)[0].vm.$emit('update:modelValue', 'us-central1')
    await flushPromises()
    await keyTextarea(wrapper).setValue('AIza-a\n')
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[2][0].region).toBe('{"default":"us-central1","gemini-2.0-flash":"europe-west2"}')
  })

  it('自定义渠道使用目录名称和通用密钥提示', async() => {
    mocks.listSupplyKeyOptions.mockResolvedValue({ code: 200, data: [
      optionRow({ value: 'deepseek', name: 'DeepSeek', typeCode: 99 })
    ] })
    const wrapper = await mountPanel()
    expect(wrapper.findComponent({ ref: 'categorySelect' }).props('options')).toEqual([{ label: 'DeepSeek', value: 'deepseek' }])
    expect(wrapper.find('.template-alert').text()).toContain('按服务商要求')
  })

  it('分组不展示：上游分组是推送规则的运营概念（后台自动处理），载荷不带 group', async() => {
    const wrapper = await mountPanel()
    // 表单里没有分组选择（分类卡是目录口径，不是上游分组）
    expect(wrapper.text()).not.toContain('全部接收分组')

    await pickMode(wrapper)
    await keyTextarea(wrapper).setValue('AKIA1|secret1\n')
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    // 载荷不带 group（空 = 全部接收分组，后端口径）
    expect(mocks.uploadKeys.mock.calls[0][0].group).toBeUndefined()
  })

  it('高级选项直显不折叠，至少勾选一个模型才能提交', async() => {
    const wrapper = await mountPanel(false)
    // 高级选项不折叠：无 el-collapse，模型下拉直接可见
    expect(wrapper.find('.el-collapse').exists()).toBe(false)
    expect(wrapper.find('.models-select').isVisible()).toBe(true)
    await keyTextarea(wrapper).setValue('sk-a')
    const submit = buttonByText(wrapper, '提交')
    expect((submit.element as HTMLButtonElement).disabled).toBe(true)
    expect(wrapper.find('.submit-row button').element).toBe(submit.element)
    // 提交行钉在表单底部（grid 之外），不随内容滚动
    expect(wrapper.find('.keys-form > .submit-row').exists()).toBe(true)

    wrapper.findComponent({ ref: 'modelSelect' }).vm.$emit('update:modelValue', ['claude-sonnet-4'])
    await flushPromises()
    await submit.trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[0][0].models).toEqual(['claude-sonnet-4'])
  })

  it('速率保护：RPM/TPM 并排下拉，默认不限（0）；选档随载荷；号况字段已移除', async() => {
    const wrapper = await mountPanel()
    // 号况（condition）已移出表单
    expect(wrapper.text()).not.toContain('号况')
    // 两个并排下拉常驻（无开关），默认 不限 = tpm/rpm 0
    const rpmSelect = wrapper.findComponent({ ref: 'rpmSelect' })
    const tpmSelect = wrapper.findComponent({ ref: 'tpmSelect' })
    expect(rpmSelect.exists()).toBe(true)
    expect(tpmSelect.exists()).toBe(true)
    expect(rpmSelect.props('modelValue')).toBe(0)
    expect(tpmSelect.props('modelValue')).toBe(0)
    await pickMode(wrapper)
    await keyTextarea(wrapper).setValue('sk-a\n')
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[0][0].tpm).toBe(0)
    expect(mocks.uploadKeys.mock.calls[0][0].rpm).toBe(0)

    // 选档：RPM 300、TPM 600,000 随载荷
    rpmSelect.vm.$emit('update:modelValue', 300)
    tpmSelect.vm.$emit('update:modelValue', 600000)
    await flushPromises()
    await keyTextarea(wrapper).setValue('sk-b\n')
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[1][0].rpm).toBe(300)
    expect(mocks.uploadKeys.mock.calls[1][0].tpm).toBe(600000)

    // 切回不限：载荷回到 0
    rpmSelect.vm.$emit('update:modelValue', 0)
    tpmSelect.vm.$emit('update:modelValue', 0)
    await flushPromises()
    await keyTextarea(wrapper).setValue('sk-c\n')
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[2][0].tpm).toBe(0)
    expect(mocks.uploadKeys.mock.calls[2][0].rpm).toBe(0)
  })

  it('批量：计数去重提示；超 50 行禁提交并点名', async() => {
    const wrapper = await mountPanel()
    await pickMode(wrapper)

    const textarea = keyTextarea(wrapper)
    await textarea.setValue('sk-a\nsk-b\n\nsk-a\n')
    await flushPromises()
    expect(wrapper.find('.key-hint').text()).toContain('已识别 2 把密钥')
    expect(wrapper.find('.key-hint').text()).toContain('已去重 1 行')

    const many = Array.from({ length: 51 }, (_, i) => `sk-${i}`).join('\n')
    await textarea.setValue(many)
    await flushPromises()
    expect(wrapper.find('.key-hint').text()).toContain('一次最多上传 50 把密钥')
    const submit = buttonByText(wrapper, '提交')
    expect((submit.element as HTMLButtonElement).disabled).toBe(true)
  })

  it('提交：批量载荷上送，成功清空密钥、回执列命中站点与异步说明', async() => {
    const wrapper = await mountPanel()
    await pickMode(wrapper)
    await keyTextarea(wrapper).setValue('sk-a\nsk-b\n')
    await flushPromises()
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()

    expect(mocks.uploadKeys).toHaveBeenCalledTimes(1)
    const payload = mocks.uploadKeys.mock.calls[0][0]
    expect(payload.channelType).toBe('anthropic')
    expect(payload.label).toBe('')
    expect(payload.mode).toBe('batch')
    expect(payload.key).toBe('sk-a\nsk-b\n')
    expect(payload.requestId).toMatch(/^[\w-]{20,}$/)

    // 密钥就地清空，表单保留
    expect((keyTextarea(wrapper).element as HTMLTextAreaElement).value).toBe('')
    // 回执弹窗：只说「受理了什么」（标签 + 密钥数）与异步说明——站点/渠道
    // 明细不在回执里展开（结果以密钥管理为准）
    const dialog = wrapper.find('.el-dialog')
    expect(dialog.text()).toContain('已受理')
    expect(dialog.text()).toContain('auto-20261209-120000-ab12')
    expect(dialog.text()).toContain('2 把密钥')
    expect(dialog.text()).toContain('推送异步进行')
  })

  it('幂等键：失败保留重试去重，成功（含回放）换新', async() => {
    const wrapper = await mountPanel()
    await pickMode(wrapper)
    await keyTextarea(wrapper).setValue('sk-a\n')

    mocks.uploadKeys.mockRejectedValueOnce(new Error('network down'))
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    const firstId = mocks.uploadKeys.mock.calls[0][0].requestId

    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[1][0].requestId).toBe(firstId) // 失败保留

    // 成功回放后键换新
    mocks.uploadKeys.mockResolvedValueOnce(receipt({ replayed: true }))
    await keyTextarea(wrapper).setValue('sk-a\n')
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[2][0].requestId).not.toBe(firstId)
    // 回放口径如实说明，不报成普通受理
    expect(wrapper.find('.el-dialog').text()).toContain('重复提交')
  })

  it('单个：多行非 JSON 禁提交；合法 JSON 多行凭据放行', async() => {
    const wrapper = await mountPanel()
    const textarea = keyTextarea(wrapper)
    await textarea.setValue('sk-a\nsk-b')
    await flushPromises()
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(true)

    await textarea.setValue('{\n  "private_key": "x"\n}')
    await flushPromises()
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(false)
  })

  it('单个上传只收一把：Vertex 粘贴多行服务账号 / 多行 AIza 拦下，整段 JSON 凭据放行', async() => {
    mocks.listSupplyKeyOptions.mockResolvedValue({ code: 200, data: [
      optionRow({ value: 'vertexai', name: 'Vertex AI Gemini', typeCode: 41, models: ['gemini-2.0-flash'] })
    ] })
    const wrapper = await mountPanel()
    // 粘贴文本 + JSON 格式（默认）：逐行贴两个服务账号 = 多把，拦提交并点名
    await pickRadio(wrapper, '.key-format-row', 3)
    await keyTextarea(wrapper).setValue('{"project_id":"a"}\n{"project_id":"b"}')
    await flushPromises()
    expect(wrapper.find('.key-hint').text()).toContain('单个上传只能填一个密钥')
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(true)

    // 多行 AIza（API Key 格式）：同样拦下
    await pickRadio(wrapper, '.key-format-row', 1)
    await keyTextarea(wrapper).setValue('AIza-a\nAIza-b')
    await flushPromises()
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(true)

    // 整段一份 JSON 凭据（含缩进）= 一把，放行
    await pickRadio(wrapper, '.key-format-row', 0)
    await keyTextarea(wrapper).setValue('{\n  "project_id": "a",\n  "private_key": "k"\n}')
    await flushPromises()
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(false)
  })

  it('AWS 三种格式：切换清空旧密钥，AK/SK 与 ABSK 分别校验', async() => {
    const wrapper = await mountPanel()
    wrapper.findComponent({ ref: 'categorySelect' }).vm.$emit('update:modelValue', seedOptions[2].value)
    await flushPromises() // awsb
    await selectAllModels(wrapper)
    await flushPromises()
    // 默认 AK/SK：三种格式（AK/SK、ABSK、带 Base URL），不提供混传档。
    expect(wrapper.findAll('.key-format-row .el-radio-button')).toHaveLength(3)
    expect(keyTextarea(wrapper).attributes('placeholder')).toContain('AKIAxxx|SecretKey')
    expect(wrapper.find('.template-alert').text()).toContain('AK/SK')
    expect(wrapper.find('.template-alert').text()).toContain('AccessKey|SecretAccessKey')
    expect(wrapper.find('.template-alert').text()).toContain('无需 Base URL')

    // 批量档：AK/SK 形式里混入一行单段 = 坏行点名 2 段（混传被拦）
    await pickMode(wrapper)
    await keyTextarea(wrapper).setValue('AKIA1|s1\nABSKpure')
    await flushPromises()
    expect(wrapper.find('.key-hint').text()).toContain('2 段')
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(true)

    // 切 Bedrock API Key：占位换单段口径，带 | 的行反成坏行
    await pickRadio(wrapper, '.key-format-row', 1)
    await flushPromises()
    expect(keyTextarea(wrapper).attributes('placeholder')).toContain('ABSKxxx1')
    expect((keyTextarea(wrapper).element as HTMLTextAreaElement).value).toBe('')
    await keyTextarea(wrapper).setValue('AKIA1|s1\nABSKpure')
    expect(wrapper.find('.key-hint').text()).toContain('单段')
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(true)
    await keyTextarea(wrapper).setValue('ABSK1\nABSK2')
    await flushPromises()
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(false)
  })

  it('AWS 代理录入形式二选一：分开填写两栏拼行上送，BaseURL 白名单拦坏地址；内联不变', async() => {
    const wrapper = await mountPanel()
    wrapper.findComponent({ ref: 'categorySelect' }).vm.$emit('update:modelValue', seedOptions[3].value)
    await flushPromises() // awsb_proxy
    await selectAllModels(wrapper)
    await flushPromises()
    // 默认同行内联：textarea + 白名单占位
    expect(wrapper.find('.proxy-split').exists()).toBe(false)
    expect(keyTextarea(wrapper).attributes('placeholder')).toContain('bedrock-mantle')

    // 切分开填写：API Key + Base URL 两栏出现，textarea 收起
    await pickRadio(wrapper, '.key-format-row', 1)
    await flushPromises()
    expect(wrapper.find('.proxy-split').exists()).toBe(true)
    const splitInputs = wrapper.findAll('.proxy-split input')
    await splitInputs[0].setValue('sk-ant-x')
    await splitInputs[1].setValue('https://evil.example.com')
    await flushPromises()
    expect(wrapper.find('.proxy-split').text()).toContain('Base URL 仅限 AWS 官方地址')
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(true)

    // 合法官方地址：拼行上送（payload key = 同行内联格式），成功后两栏清空
    await splitInputs[1].setValue('https://bedrock-mantle.us-east-1.api.aws')
    await flushPromises()
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[0][0].key).toBe('sk-ant-x https://bedrock-mantle.us-east-1.api.aws')
    expect(wrapper.findAll('.proxy-split input')[0].element as HTMLInputElement).toBeTruthy()
    expect((wrapper.findAll('.proxy-split input')[0].element as HTMLInputElement).value).toBe('')
  })

  it('未选分类不给提交（目录为空的兜底）', async() => {
    mocks.listSupplyKeyOptions.mockResolvedValue({ code: 200, data: [] })
    const wrapper = await mountPanel()
    expect(wrapper.text()).toContain('还没有可上传的渠道分类')
    expect(wrapper.text()).toContain('启用站点、启用推送规则且有启用的模型')
    // 没有分类可选 → 上传表单（含提交行）整体不渲染
    expect(wrapper.find('.submit-row').exists()).toBe(false)
  })
})
