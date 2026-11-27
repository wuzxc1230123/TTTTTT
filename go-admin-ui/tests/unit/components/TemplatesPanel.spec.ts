import { describe, it, expect, vi, beforeAll } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { nextTick } from 'vue'
import ElementPlus, { ElMessage } from 'element-plus'
import { i18n } from '@/lang'
import TemplatesPanel from '@/components/nasub/TemplatesPanel.vue'

/**
 * 渠道模板表单（添加 = 修改同一弹窗）的 Tab 分区与直接 JSON 配置走一遍
 * 真实渲染（真 ElementPlus，只有 ProTable / ProofDialog / API 打桩）：
 * 四个 Tab 的归属、JSON 文本框挂在哪个分区、测试模型与标签确实下线、
 * 以及保存被 JSON 校验拦下时的报错与自动跳 Tab——这几处是重构后最容易
 * 接错线的地方。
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
  listTypeModels: vi.fn(async() => ({ code: 200, data: [] })),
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
        // 只需要「有下拉、占位符对得上」——行为替身即可，其余组件全用真的
        'el-select': {
          props: ['modelValue', 'placeholder', 'clearable', 'filterable', 'multiple', 'disabled', 'loading'],
          emits: ['update:modelValue'],
          template: `<div class="select-stub">
            <input class="select-stub-input" :value="modelValue" :placeholder="placeholder"
              @input="$emit('update:modelValue', $event.target.value)" />
            <slot />
          </div>`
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

/** JSON 文本框（.mono-input）是否在当前激活分区：jsdom 的 getComputedStyle
 *  不跟随 v-show 的行内样式变化（isVisible 不可靠），直接读 pane 的行内
 *  display。 */
const inActivePane = (field: { element: Element }) => {
  const pane = field.element.closest('.el-tab-pane') as HTMLElement | null
  return !!pane && pane.style.display !== 'none'
}

/** 第 key 个 JSON 字段的文本框（按分区顺序：模型重定向 / 参数覆盖 /
 *  请求头覆盖 / 状态码映射）。 */
const jsonTextarea = (wrapper: Awaited<ReturnType<typeof openDialog>>, i: number) =>
  wrapper.findAll('.mono-input textarea')[i]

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

  it('路由与映射 = 模型重定向；请求与响应 = 参数覆盖 / 请求头覆盖 / 状态码映射', async() => {
    const wrapper = await openDialog()
    // el-tab-pane 不懒加载：四个文本框都挂载着，看的只是当前分区里的
    await clickTab(wrapper, 1)
    expect(wrapper.findAll('.mono-input').filter(inActivePane)).toHaveLength(1)
    await clickTab(wrapper, 2)
    expect(wrapper.findAll('.mono-input').filter(inActivePane)).toHaveLength(3)
    // 每个字段带「格式化」按钮
    expect(wrapper.findAll('.fmt-row button').length).toBeGreaterThanOrEqual(4)
    wrapper.unmount()
  })

  it('测试与运维只剩自动禁用与出口代理：测试模型下拉与标签输入已下线', async() => {
    const wrapper = await openDialog()
    await clickTab(wrapper, 3)
    // 弹窗里的下拉只剩：站点 / 类型 / 分组（测试模型不再渲染；列表搜索
    // 区另有两个过滤下拉，不在弹窗内）
    expect(wrapper.findAll('.el-dialog .select-stub')).toHaveLength(3)
    // 标签输入（maxlength=64）不存在；代理是密码框
    expect(wrapper.find('.el-dialog input[maxlength="64"]').exists()).toBe(false)
    expect(wrapper.find('.el-dialog input[type="password"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('「填入示例模板」：空字段一键展开默认 JSON，填了内容后按钮消失', async() => {
    const wrapper = await openDialog()
    await clickTab(wrapper, 1)
    const rows = wrapper.findAll('.fmt-row')
    // 空字段：第一格是「填入示例模板」
    expect(rows[0].text()).toContain(t('nasub.templates.jsonTemplate'))
    await rows[0].findAll('button')[0].trigger('click')
    await nextTick()
    // 示例已展开（模型重定向的模板含 gpt-4o 映射）
    expect((jsonTextarea(wrapper, 0).element as HTMLTextAreaElement).value).toContain('"gpt-4o"')
    // 有内容后填入按钮消失，只剩「格式化」——绝不覆盖已写的配置
    expect(rows[0].text()).not.toContain(t('nasub.templates.jsonTemplate'))
    // 手动清空后按钮回来
    await jsonTextarea(wrapper, 0).setValue('')
    await nextTick()
    expect(wrapper.findAll('.fmt-row')[0].text()).toContain(t('nasub.templates.jsonTemplate'))
    wrapper.unmount()
  })

  it('「格式化」按钮：合法 JSON 就地缩进两格', async() => {
    const wrapper = await openDialog()
    await clickTab(wrapper, 1)
    await jsonTextarea(wrapper, 0).setValue('{"gpt-4o":"gpt-4o-2024-08-06"}')
    await wrapper.findAll('.fmt-row button')[0].trigger('click')
    await nextTick()
    expect((jsonTextarea(wrapper, 0).element as HTMLTextAreaElement).value).toBe(
      '{\n  "gpt-4o": "gpt-4o-2024-08-06"\n}')
    wrapper.unmount()
  })

  it('JSON 非法时保存被拦：报错指向字段并自动跳到出错的 Tab，不进 proof', async() => {
    const wrapper = await openDialog()
    // 凑齐必填（分组已由远端分组列表自动选中）
    await wrapper.find('.el-dialog input').setValue('tpl-1')
    await wrapper.find('.el-dialog textarea').setValue('gpt-4o')
    // 请求与响应里的参数覆盖填一段非法 JSON（四个文本框里的第二个）
    await clickTab(wrapper, 2)
    await jsonTextarea(wrapper, 1).setValue('{"a":}')
    // 回到基础配置再保存：应当被拦下并跳回请求与响应
    await clickTab(wrapper, 0)
    const save = wrapper.findAll('button').find(b => b.text() === t('nasub.templates.saveTpl'))!
    await save.trigger('click')
    await nextTick()
    expect(vi.mocked(ElMessage.error)).toHaveBeenCalledWith(
      t('nasub.templates.jsonInvalid', { field: t('nasub.templates.paramOverride') }))
    expect(activeTabText(wrapper)).toBe(t('nasub.templates.tabReqRes'))
    expect(mocks.addTemplate).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})
