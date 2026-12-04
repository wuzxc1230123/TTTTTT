import { describe, it, expect, vi, beforeAll } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { nextTick } from 'vue'
import ElementPlus from 'element-plus'
import { i18n } from '@/lang'
import TemplatesPanel from '@/components/nasub/TemplatesPanel.vue'

/**
 * 渠道模板表单（添加 = 修改同一弹窗）的 Tab 分区与 JSON 配置走一遍真实
 * 渲染（真 ElementPlus，只有 ProTable / ProofDialog / API 打桩）：四个 Tab
 * 的归属、JSON 字段全部为代码编辑器（无可视化）、测试模型与标签确实下线、
 * 编辑器的非法 JSON 防线（不合法不回传）——这几处是重构后最容易接错线的
 * 地方。
 */

const mocks = vi.hoisted(() => ({
  listTemplates: vi.fn(async() => ({ code: 200, data: { list: [], count: 0 }})),
  listPools: vi.fn(async() => ({ code: 200, data: { list: [{
    id: 1, name: 'p1', base_url: 'https://na.example', dialect: 'newapi',
    accept_new: true, quota_per_unit: 500000, version: 0, pat_set: true
  }], count: 1 }})),
  listPoolGroups: vi.fn(async() => ({ code: 200, data: ['default'] })),
  listPoolDialects: vi.fn(async() => ({ code: 200, data: [{
    id: 'newapi', label: 'NewAPI', note: '', channel_types: [1, 3, 41]
  }] })),
  // 模板绑定渠道分组：一个启用分组（OpenAI，带模型范围）——新建默认绑定
  // 它，模型整单带出
  listChannelGroups: vi.fn(async() => ({ code: 200, data: [
    { id: 7, name: '官方直连', channelType: 1, settleRate: 1, models: 'gpt-4o,gpt-4o-mini', enabled: true }
  ] })),
  addTemplate: vi.fn(), updateTemplate: vi.fn(),
  setTemplateStatus: vi.fn(), delTemplate: vi.fn()
}))

vi.mock('@/api/nasub', () => mocks)

// 只把 ElMessage 换成桩便于断言保存被拦时的报错；其余 element-plus 原样
vi.mock('element-plus', async importOriginal => ({
  ...(await importOriginal<typeof import('element-plus')>()),
  ElMessage: { error: vi.fn(), success: vi.fn() }
}))

const t = (key: string, named?: Record<string, string>) =>
  (named ? i18n.global.t(key, named) : i18n.global.t(key))

const TAB_KEYS = ['nasub.templates.tabBasic', 'nasub.templates.tabRouting',
  'nasub.templates.tabReqRes', 'nasub.templates.tabOps'] as const

beforeAll(() => {
  // jsdom 没有 ResizeObserver；el-tabs 的导航条在挂载时要观察容器
  if (!('ResizeObserver' in globalThis)) {
    globalThis.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    }
  }
})

async function openDialog() {
  const wrapper = mount(TemplatesPanel, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        // 默认插槽是 el-table-column（真 el-table-column 离开 el-table 会
        // 在 setup 里炸），只渲染 search / toolbar 两个具名插槽
        ProTable: { template: '<div class="protable-stub"><slot name="search" /><slot name="toolbar" /></div>' },
        ProofDialog: true,
        // 真 el-select 在 jsdom 里递归更新到爆栈（导航/尺寸观察链），这里
        // 只需要「有下拉、占位符对得上、change 能触发」——行为替身即可，
        // 其余组件全用真的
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
              this.$emit('update:modelValue', (e.target as HTMLInputElement).value)
              this.$emit('change', (e.target as HTMLInputElement).value)
            }
          }
        },
        'el-option': { props: ['label', 'value'], template: '<div class="option-stub">{{ label }}</div>' },
        'el-option-group': { props: ['label'], template: '<div class="option-group-stub"><slot /></div>' }
      }
    }
  })
  await flushPromises()
  await nextTick()
  const add = wrapper.findAll('button').find(b => b.text() === t('common.add'))
  await add!.trigger('click')
  await flushPromises()
  await nextTick()
  await nextTick()
  return wrapper
}

/** 点击第 i 个 Tab 头。 */
const clickTab = async(wrapper: Awaited<ReturnType<typeof openDialog>>, i: number) => {
  await wrapper.findAll('.el-tabs__item')[i].trigger('click')
  await nextTick()
}

/** 当前激活 Tab 头的文案。 */
const activeTabText = (wrapper: Awaited<ReturnType<typeof openDialog>>) =>
  wrapper.get('.el-tabs__item.is-active').text()

/** 编辑器/字段是否在当前激活分区：jsdom 的 getComputedStyle 不跟随 v-show
 *  的行内样式变化（isVisible 不可靠），直接读 pane 的行内 display。 */
const inActivePane = (field: { element: Element }) => {
  const pane = field.element.closest('.el-tab-pane') as HTMLElement | null
  return !!pane && pane.style.display !== 'none'
}

describe('TemplatesPanel 表单的 Tab 分区（直接 JSON 配置）', () => {
  it('弹窗按 new-api 格式分四个 Tab：基础配置 / 路由与映射 / 请求与响应 / 测试与运维', async() => {
    const wrapper = await openDialog()
    expect(wrapper.findAll('.el-tabs__item').map(x => x.text())).toEqual(TAB_KEYS.map(k => t(k)))
    // 基础配置默认激活：分组 / 地址 / 模型 / 折扣都在，JSON 文本框不在
    expect(activeTabText(wrapper)).toBe(t('nasub.templates.tabBasic'))
    expect(wrapper.find('.el-dialog input[placeholder="https://api.example.com"]').exists()).toBe(true)
    expect(wrapper.findAll('.mono-input').filter(inActivePane)).toHaveLength(0)
    wrapper.unmount()
  })

  it('路由与映射 = 模型重定向（JSON 代码）；请求与响应 = 状态码映射 + 参数/请求头（全代码编辑器，无可视化）', async() => {
    const wrapper = await openDialog()
    // el-tab-pane 不懒加载：所有编辑器都挂载着，看的只是当前分区里的
    await clickTab(wrapper, 1)
    // 路由与映射：模型重定向是代码编辑器（默认类型非 Vertex，无区域字段），无双模式编辑器
    expect(wrapper.findAll('.kv-editor').filter(inActivePane)).toHaveLength(0)
    expect(wrapper.findAll('.code-json').filter(inActivePane)).toHaveLength(1)
    await clickTab(wrapper, 2)
    // 请求与响应：状态码映射 + 参数覆盖 / 请求头覆盖，三处都是代码编辑器
    expect(wrapper.findAll('.kv-editor').filter(inActivePane)).toHaveLength(0)
    expect(wrapper.findAll('.code-json').filter(inActivePane)).toHaveLength(3)
    wrapper.unmount()
  })

  it('测试与运维只剩自动禁用与出口代理：测试模型下拉与标签输入已下线', async() => {
    const wrapper = await openDialog()
    await clickTab(wrapper, 3)
    // 弹窗里的下拉只剩：站点 / 渠道分组 / 远端分组 / 模型（分组范围非空
    // 时多选；列表搜索区另有两个过滤下拉，不在弹窗内）
    expect(wrapper.findAll('.el-dialog .select-stub')).toHaveLength(4)
    // 标签输入（maxlength=64）不存在；代理是密码框
    expect(wrapper.find('.el-dialog input[maxlength="64"]').exists()).toBe(false)
    expect(wrapper.find('.el-dialog input[type="password"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('新建默认绑定第一个可选分组：类型随分组只读展示，模型整单从分组范围带出', async() => {
    const wrapper = await openDialog()
    const inputs = wrapper.findAll('.el-dialog .select-stub-input')
    // [0]=站点（钉死） [1]=渠道分组（默认第一个可选，值为分组 id）
    expect((inputs[0].element as HTMLInputElement).value).toBe('1')
    expect((inputs[1].element as HTMLInputElement).value).toBe('7')
    // [3]=模型多选：已按分组范围整单带出
    expect((inputs[3].element as HTMLInputElement).value).toBe('gpt-4o,gpt-4o-mini')
    // 渠道类型随分组只读展示（信息 tag）
    expect(wrapper.get('.el-dialog').text()).toContain('OpenAI')
    wrapper.unmount()
  })

  it('模型必选：分组范围空时自由填写，留空拦住保存，填上即放行', async() => {
    // 只有「范围空 = 不限」的分组：模型走自由填写分支，但同样不允许为空
    mocks.listChannelGroups.mockResolvedValueOnce({ code: 200, data: [
      { id: 8, name: '无范围', channelType: 1, settleRate: 1, models: '', enabled: true }
    ] })
    const wrapper = await openDialog()
    const save = () => wrapper.findAll('button').find(b => b.text() === t('nasub.templates.saveTpl'))!
    const saveDisabled = () => (save().element as HTMLButtonElement).disabled
    // 自由填写分支：多选不在，textarea 在；提示模型不允许为空
    const area = () => wrapper.find('.el-dialog textarea[placeholder="gpt-4o,gpt-4o-mini"]')
    expect(area().exists()).toBe(true)
    expect(wrapper.get('.el-dialog').text()).toContain(t('nasub.templates.modelsRequired'))
    // 名称先补齐（其余必填项已就绪），模型留空：保存仍被拦
    await wrapper.find('.el-dialog input[maxlength="128"]').setValue('t1')
    await nextTick()
    expect(saveDisabled()).toBe(true)
    // 填上模型即放行
    await area().setValue('gpt-4o')
    await nextTick()
    expect(saveDisabled()).toBe(false)
    wrapper.unmount()
  })

  it('编辑器一键示例：点「填入示例模板」即填入 JSON 代码，「清空」一键还原为空', async() => {
    const wrapper = await openDialog()
    await clickTab(wrapper, 1)
    // 编辑器子树在重渲染时可能整棵重建，每步都从活树重新解析
    const editor = () => wrapper.findAll('.code-json').filter(inActivePane)[0]
    // 工具栏的示例按钮：点了即填入 JSON 代码
    const fill = editor().findAll('button').find(b => b.text() === t('nasub.templates.jsonTemplate'))
    await fill!.trigger('click')
    await nextTick()
    expect((editor().get('.code-area textarea').element as HTMLTextAreaElement).value)
      .toBe('{"gpt-4o":"gpt-4o-2024-08-06"}')
    // 一键清空
    const clear = editor().findAll('button').find(b => b.text() === t('nasub.editors.clear'))
    await clear!.trigger('click')
    await nextTick()
    expect((editor().get('.code-area textarea').element as HTMLTextAreaElement).value).toBe('')
    wrapper.unmount()
  })

  it('非法 JSON 就地报错且不回传，修好即恢复', async() => {
    const wrapper = await openDialog()
    await clickTab(wrapper, 1)
    // 编辑器子树在重渲染时可能整棵重建，每步都从活树重新解析
    const editor = () => wrapper.findAll('.code-json').filter(inActivePane)[0]
    const area = () => editor().get('.code-area textarea')
    // 合法值正常回传
    await area().setValue('{"gpt-4o":"gpt-4o-2024-08-06"}')
    expect(editor().find('.code-error').exists()).toBe(false)
    // 打坏它：就地报错，且组件不向父级回传非法值（保存天然拿不到坏 JSON）
    await area().setValue('{"gpt-4o":}')
    expect(editor().find('.code-error').text()).toBe(t('nasub.editors.jsonBad'))
    // 修好：报错消失。el-input 对「与 modelValue 相同的值」不回传（非法输入
    // 后原生框已被重置回合法串），恢复步的值必须真的变化才会再进校验
    await area().setValue('{"gpt-4o": "gpt-4o-2024-08-06"}')
    await nextTick()
    expect(editor().find('.code-error').exists()).toBe(false)
    wrapper.unmount()
  })
})
