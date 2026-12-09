import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import UploadKeysPanel from '@/components/nasub/UploadKeysPanel.vue'

/**
 * 上传密钥面板（tokenrio 对齐版：顶部 Tab + 左右两栏，纯上传面——列表
 * 与生命周期在后台密钥管理页）：守八条主线——分类候选来自工作台
 * /upload-options（只回接得了单的分类，服务端已过滤，前端不再有停用/
 * 无码守卫，分组不在页面展示——那是推送规则的上游分组）；上传模板随
 * 类型码切换（专属占位 + 格式说明 + Vertex JSON 上传区）；Azure 三段式
 * 逐行段校验；模型范围默认全部（摘要行）、点此自定义出全选/搜索/已选
 * 清单且清空拦提交；RPM 保护开关与快捷值随载荷；批量计数去重与行数上
 * 限；提交载荷与幂等键（成功换新/失败保留）；单个多行非 JSON 禁提交；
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

async function mountPanel() {
  const wrapper = mount(UploadKeysPanel, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true
      }
    }
  })
  await flushPromises()
  return wrapper
}

const buttonByText = (wrapper: ReturnType<typeof mount>, text: string) =>
  wrapper.findAll('button').find(b => b.text().replace(/\s/g, '').includes(text))!

const tabByText = (wrapper: ReturnType<typeof mount>, text: string) =>
  wrapper.findAll('.el-tabs__item').find(b => b.text().replace(/\s/g, '').includes(text))!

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
  mocks.listSupplyKeyOptions.mockResolvedValue({ code: 200, data: [
    optionRow(),
    optionRow({ value: 'openai', name: 'OpenAI', typeCode: 1, groups: undefined, models: undefined }),
    optionRow({ value: 'azure', name: 'Azure', typeCode: 3, groups: undefined, models: undefined })
  ] })
  mocks.uploadKeys.mockResolvedValue(receipt())
})

describe('UploadKeysPanel', () => {
  it('分类卡片：候选全部可用（服务端已过滤）；默认选第一枚；带品牌副标题', async() => {
    const wrapper = await mountPanel()
    const cards = wrapper.findAll('.type-card')
    expect(cards).toHaveLength(3)
    // 默认选中 = 第一枚（anthropic）
    expect(cards[0].classes()).toContain('active')
    expect(cards[1].classes()).not.toContain('active')
    // 副标题（tokenrio 口径）：已知类型码给品牌描述行
    expect(cards[0].text()).toContain('Claude 官方')
    expect(cards[1].text()).toContain('GPT 官方')
  })

  it('上传模板：占位与格式说明随分类类型码切换；批量换逐行占位', async() => {
    const wrapper = await mountPanel()
    // 默认 anthropic（typeCode 14）：sk-ant 专属占位 + 格式说明框
    expect(wrapper.find('.pane-key textarea').attributes('placeholder')).toContain('sk-ant-...')
    expect(wrapper.find('.template-alert').text()).toContain('sk-ant-')

    // 切到 OpenAI（typeCode 1）：占位与说明换成 OpenAI 口径
    await wrapper.findAll('.type-card')[1].trigger('click')
    await flushPromises()
    expect(wrapper.find('.pane-key textarea').attributes('placeholder')).toContain('sk-...')
    expect(wrapper.find('.template-alert').text()).toContain('sk- 开头')

    // 切到无模板的类型码 0 守卫外的 azure（typeCode 3）也能出三段式占位
    await wrapper.findAll('.type-card')[2].trigger('click')
    await flushPromises()
    expect(wrapper.find('.pane-key textarea').attributes('placeholder')).toContain('|')

    // 批量 Tab：占位换逐行多把的样子
    await tabByText(wrapper, '批量上传').trigger('click')
    expect(wrapper.find('.pane-key textarea').attributes('placeholder')).toContain('\n')
  })

  it('Azure 三段式：批量逐行段校验，坏行禁提交并点名行号', async() => {
    const wrapper = await mountPanel()
    await wrapper.findAll('.type-card')[2].trigger('click') // azure typeCode 3
    await tabByText(wrapper, '批量上传').trigger('click')

    const textarea = wrapper.find('.pane-key textarea')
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

  it('Vertex 模板：JSON 凭据上传区只在单个模式出现', async() => {
    mocks.listSupplyKeyOptions.mockResolvedValue({ code: 200, data: [optionRow({ typeCode: 41 })] })
    const wrapper = await mountPanel()
    expect(wrapper.find('.key-upload-zone').exists()).toBe(true)
    expect(wrapper.find('.pane-key textarea').attributes('placeholder')).toContain('service_account')

    // 批量 Tab：JSON 整段放不进逐行口径，上传区收起
    await tabByText(wrapper, '批量上传').trigger('click')
    expect(wrapper.find('.key-upload-zone').exists()).toBe(false)
  })

  it('分组不展示：上游分组是推送规则的运营概念，表单只有标签；载荷不带 group', async() => {
    const wrapper = await mountPanel()
    // 表单里没有分组胶囊（上游分组 = 推送规则概念，不在页面展示）
    expect(wrapper.find('.pill-row').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('全部接收分组')

    await tabByText(wrapper, '批量上传').trigger('click')
    await wrapper.find('.pane-key textarea').setValue('sk-a\n')
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    // 载荷不带 group（空 = 全部接收分组，后端口径）
    expect(mocks.uploadKeys.mock.calls[0][0].group).toBeUndefined()
  })

  it('模型范围：默认全部（摘要行）；点此自定义出全选/搜索/已选清单，清空拦提交', async() => {
    const wrapper = await mountPanel()
    // 默认：摘要行「全部 N 个模型 · 点此自定义」，无复选清单
    expect(wrapper.find('.models-summary').text()).toContain('全部 2 个模型')
    expect(wrapper.find('.models-list').exists()).toBe(false)

    // 默认口径：提交载荷 models 是空数组（后端按可推模型全集推）
    await tabByText(wrapper, '批量上传').trigger('click')
    await wrapper.find('.pane-key textarea').setValue('sk-a\n')
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[0][0].models).toEqual([])

    // 点此自定义：进入即全选（已选 2/2）
    const customize = wrapper.findAll('button').find(b => b.text().includes('点此自定义'))!
    await customize.trigger('click')
    await flushPromises()
    expect(wrapper.find('.models-picked').text()).toContain('2/2')
    expect(wrapper.findAll('.models-list .el-checkbox')).toHaveLength(2)

    // 搜索过滤清单（只显示命中的模型，勾选状态不动）
    await wrapper.find('.models-search input').setValue('opus')
    await flushPromises()
    expect(wrapper.findAll('.models-list .el-checkbox')).toHaveLength(1)

    // 清空（全选取消到 0）：点名并拦提交
    await wrapper.find('.models-toolbar input[type="checkbox"]').setValue(false)
    await flushPromises()
    expect(wrapper.find('.models-box .form-hint').text()).toContain('至少选择一个模型')
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(true)

    // 恢复默认：回到摘要行，提交闸门放行（密钥在中途成功提交时被清空，回填再验）
    const back = wrapper.findAll('button').find(b => b.text().includes('恢复默认'))!
    await back.trigger('click')
    await flushPromises()
    expect(wrapper.find('.models-summary').exists()).toBe(true)
    await wrapper.find('.pane-key textarea').setValue('sk-b\n')
    await flushPromises()
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(false)
  })

  it('RPM 保护：默认关闭不限；开启出默认档与快捷值，档位/载荷随开关', async() => {
    const wrapper = await mountPanel()
    // 默认关闭：数值框与快捷值不出现，载荷 rpm 0（不限）
    expect(wrapper.find('.rpm-switch-row + .el-input-number').exists()).toBe(false)
    await tabByText(wrapper, '批量上传').trigger('click')
    await wrapper.find('.pane-key textarea').setValue('sk-a\n')
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[0][0].rpm).toBe(0)

    // 开启：出默认档 60 与快捷值行
    await wrapper.find('.rpm-switch-row .el-switch').trigger('click')
    await flushPromises()
    expect(wrapper.find('.el-input-number input').element).toBeTruthy()
    expect(wrapper.findAll('.quick-row .el-button')).toHaveLength(5)

    // 点快捷值 300：载荷带上 300
    await buttonByText(wrapper, '300').trigger('click')
    await wrapper.find('.pane-key textarea').setValue('sk-b\n')
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[1][0].rpm).toBe(300)

    // 再关掉：载荷回到 0（不限）
    await wrapper.find('.rpm-switch-row .el-switch').trigger('click')
    await wrapper.find('.pane-key textarea').setValue('sk-c\n')
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[2][0].rpm).toBe(0)
  })

  it('批量：计数去重提示；超 50 行禁提交并点名', async() => {
    const wrapper = await mountPanel()
    await tabByText(wrapper, '批量上传').trigger('click')

    const textarea = wrapper.find('.pane-key textarea')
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
    await tabByText(wrapper, '批量上传').trigger('click')
    await wrapper.find('.pane-key textarea').setValue('sk-a\nsk-b\n')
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
    expect((wrapper.find('.pane-key textarea').element as HTMLTextAreaElement).value).toBe('')
    // 回执弹窗：标签/任务数 + 命中站点 + 异步说明
    const dialog = wrapper.find('.el-dialog')
    expect(dialog.text()).toContain('已受理')
    expect(dialog.text()).toContain('auto-20261209-120000-ab12')
    expect(dialog.text()).toContain('站点一')
    expect(dialog.text()).toContain('推送异步进行')
  })

  it('幂等键：失败保留重试去重，成功（含回放）换新', async() => {
    const wrapper = await mountPanel()
    await tabByText(wrapper, '批量上传').trigger('click')
    await wrapper.find('.pane-key textarea').setValue('sk-a\n')

    mocks.uploadKeys.mockRejectedValueOnce(new Error('network down'))
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    const firstId = mocks.uploadKeys.mock.calls[0][0].requestId

    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[1][0].requestId).toBe(firstId) // 失败保留

    // 成功回放后键换新
    mocks.uploadKeys.mockResolvedValueOnce(receipt({ replayed: true }))
    await wrapper.find('.pane-key textarea').setValue('sk-a\n')
    await buttonByText(wrapper, '提交').trigger('click')
    await flushPromises()
    expect(mocks.uploadKeys.mock.calls[2][0].requestId).not.toBe(firstId)
    // 回放口径如实说明，不报成普通受理
    expect(wrapper.find('.el-dialog').text()).toContain('重复提交')
  })

  it('单个：多行非 JSON 禁提交；合法 JSON 多行凭据放行', async() => {
    const wrapper = await mountPanel()
    const textarea = wrapper.find('.pane-key textarea')
    await textarea.setValue('sk-a\nsk-b')
    await flushPromises()
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(true)

    await textarea.setValue('{\n  "private_key": "x"\n}')
    await flushPromises()
    expect((buttonByText(wrapper, '提交').element as HTMLButtonElement).disabled).toBe(false)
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
