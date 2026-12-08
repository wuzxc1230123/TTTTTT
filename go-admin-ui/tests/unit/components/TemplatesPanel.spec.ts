import { describe, it, expect, vi, beforeAll, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { nextTick } from 'vue'
import ElementPlus from 'element-plus'
import { i18n } from '@/lang'
import TemplatesPanel from '@/components/nasub/TemplatesPanel.vue'

/**
 * 渠道模板表单（添加 = 修改同一弹窗）的 Tab 分区与 JSON 配置走一遍真实
 * 渲染（真 ElementPlus，只有 ProTable / API 打桩）：四个 Tab 的归属、
 * 公共字段（名称/站点/渠道分组/渠道类型）收进基础配置且标签列定宽（切
 * 分区不跳动）、JSON 字段全部为双模式编辑器且默认可视化、测试模型与标签
 * 确实下线、编辑器的非法 JSON 防线（不合法不回传）——这几处是重构后最
 * 容易接错线的地方。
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
  setTemplateStatus: vi.fn()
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

// 真 el-select 在 jsdom 里递归更新到爆栈（导航/尺寸观察链），这里只需要
// 「有下拉、占位符对得上、change 能触发」——行为替身即可，其余组件全用
// 真的。multiple 口径发数组（数值选项还原成数字，对齐渠道分组绑定的
// number[]）；单选把纯数字串还原成数字（站点/渠道分组绑的是 number，对齐
// 真 el-select 直接发选项 value 的口径），其余保持字符串。布尔 prop 用类
// 型声明（数组式声明下裸属性是 ""，falsy，多选分支走不进）
const selectStubs = {
  'el-select': {
    props: {
      modelValue: null, placeholder: String,
      clearable: Boolean, filterable: Boolean,
      multiple: Boolean, disabled: Boolean, loading: Boolean
    },
    emits: ['update:modelValue', 'change'],
    template: `<div class="select-stub">
      <input class="select-stub-input" :value="modelValue" :placeholder="placeholder"
        :disabled="disabled" @input="onInput" />
      <slot />
    </div>`,
    methods: {
      // 替身组件的最小形态：multiple prop + $emit（独立对象没有 mount 选项
      // 的上下文推导，this 得自己标）
      onInput(
        this: { multiple: boolean; $emit: (ev: string, ...args: unknown[]) => void },
        e: Event
      ) {
        const raw = (e.target as HTMLInputElement).value
        if (this.multiple) {
          const arr = raw.split(',').map(s => s.trim()).filter(Boolean)
            .map(v => (/^\d+$/.test(v) ? Number(v) : v))
          this.$emit('update:modelValue', arr)
          this.$emit('change', arr)
        } else {
          const v = /^\d+$/.test(raw) ? Number(raw) : raw
          this.$emit('update:modelValue', v)
          this.$emit('change', v)
        }
      }
    }
  },
  'el-option': { props: ['label', 'value'], template: '<div class="option-stub">{{ label }}</div>' },
  'el-option-group': { props: ['label'], template: '<div class="option-group-stub"><slot /></div>' }
}

async function openDialog() {
  const wrapper = mount(TemplatesPanel, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        // 默认插槽是 el-table-column（真 el-table-column 离开 el-table 会
        // 在 setup 里炸），只渲染 search / toolbar 两个具名插槽
        ProTable: { template: '<div class="protable-stub"><slot name="search" /><slot name="toolbar" /></div>' },
        ...selectStubs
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
    // 基础配置默认激活：公共字段（名称）+ 分组 / 地址 / 模型都在，JSON 文本框不在
    expect(activeTabText(wrapper)).toBe(t('nasub.templates.tabBasic'))
    expect(wrapper.find('.el-dialog input[placeholder="https://api.example.com"]').exists()).toBe(true)
    expect(wrapper.findAll('.el-dialog input[maxlength="128"]').filter(inActivePane)).toHaveLength(1)
    expect(wrapper.findAll('.mono-input').filter(inActivePane)).toHaveLength(0)
    // 标签列定宽：切分区不按 label 实测宽左右跳动
    expect(wrapper.get('.el-dialog .el-form-item__label').attributes('style')).toContain('width: 150px')
    wrapper.unmount()
  })

  it('路由与映射 = 模型重定向（双模式编辑器）；请求与响应 = 状态码映射 + 参数/请求头（同款，可视化默认）', async() => {
    const wrapper = await openDialog()
    // el-tab-pane 不懒加载：所有编辑器都挂载着，看的只是当前分区里的
    await clickTab(wrapper, 1)
    // 公共字段只住在基础配置：名称不在路由与映射分区里
    expect(wrapper.findAll('.el-dialog input[maxlength="128"]').filter(inActivePane)).toHaveLength(0)
    // 路由与映射：模型重定向是双模式编辑器，默认可视化（空值 = 空表空态；
    // 默认类型非 Vertex，无区域字段）
    expect(wrapper.findAll('.code-json').filter(inActivePane)).toHaveLength(1)
    expect(wrapper.findAll('.code-json .cje__empty').filter(inActivePane)).toHaveLength(1)
    await clickTab(wrapper, 2)
    // 请求与响应：状态码映射 + 参数覆盖 / 请求头覆盖，三处同款
    expect(wrapper.findAll('.code-json').filter(inActivePane)).toHaveLength(3)
    expect(wrapper.findAll('.code-json .cje__empty').filter(inActivePane)).toHaveLength(3)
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

  it('渠道分组单选：换绑即按新分组带出模型；换类型重置基线，范围空走自由填写', async() => {
    mocks.listChannelGroups.mockResolvedValueOnce({ code: 200, data: [
      { id: 7, name: 'A', channelType: 1, settleRate: 1, models: 'gpt-4o,gpt-4o-mini', enabled: true },
      { id: 9, name: 'B', channelType: 1, settleRate: 0.8, models: 'gpt-4o,o3', enabled: true },
      { id: 11, name: 'C', channelType: 3, settleRate: 1, models: '', enabled: true }
    ] })
    const wrapper = await openDialog()
    const groupInput = () => wrapper.findAll('.el-dialog .select-stub-input')[1]
    const modelsSelect = () => wrapper.findAll('.el-dialog .select-stub-input')[3]
    // 新建默认绑 A：模型整单带出
    expect((groupInput().element as HTMLInputElement).value).toBe('7')
    expect((modelsSelect().element as HTMLInputElement).value).toBe('gpt-4o,gpt-4o-mini')
    // 同类型换绑（A→B）：模型跟随新分组的范围带出
    await groupInput().setValue('9')
    expect((modelsSelect().element as HTMLInputElement).value).toBe('gpt-4o,o3')
    // 换类型（C，Azure、无范围）：基线重置，范围空走自由填写（textarea）
    await groupInput().setValue('11')
    expect(wrapper.findAll('.el-dialog .select-stub-input')).toHaveLength(3)
    expect(wrapper.find('.el-dialog textarea[placeholder="gpt-4o,gpt-4o-mini"]').exists()).toBe(true)
    // 再换回 A：模型按 A 的范围整单带出
    await groupInput().setValue('7')
    expect((modelsSelect().element as HTMLInputElement).value).toBe('gpt-4o,gpt-4o-mini')
    wrapper.unmount()
  })

  it('远端分组多选：勾选集合以逗号串提交口径（多选框数组 ↔ 表单逗号串）', async() => {
    mocks.listPoolGroups.mockResolvedValueOnce({ code: 200, data: ['default', 'vip'] })
    const wrapper = await openDialog()
    const remoteInput = () => wrapper.findAll('.el-dialog .select-stub-input')[2]
    // 新建默认第一个；多选值回填（数组 toString 即逗号串）
    expect((remoteInput().element as HTMLInputElement).value).toBe('default')
    await remoteInput().setValue('default,vip')
    expect((remoteInput().element as HTMLInputElement).value).toBe('default,vip')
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

  it('编辑器一键示例：可视化态点「填入示例模板」即成键值行，「清空」一键还原为空', async() => {
    const wrapper = await openDialog()
    await clickTab(wrapper, 1)
    // 编辑器子树在重渲染时可能整棵重建，每步都从活树重新解析
    const editor = () => wrapper.findAll('.code-json').filter(inActivePane)[0]
    // 工具栏的示例按钮：点了即解析成可视化键值行
    const fill = editor().findAll('button').find(b => b.text() === t('nasub.templates.jsonTemplate'))
    await fill!.trigger('click')
    await nextTick()
    expect((editor().get('.kv-key input').element as HTMLInputElement).value).toBe('gpt-4o')
    expect((editor().get('.kv-value input').element as HTMLInputElement).value).toBe('gpt-4o-2024-08-06')
    // 一键清空：行没了、值回空串
    const clear = editor().findAll('button').find(b => b.text() === t('nasub.editors.clear'))
    await clear!.trigger('click')
    await nextTick()
    expect(editor().findAll('.kv-key input')).toHaveLength(0)
    wrapper.unmount()
  })

  it('非法 JSON 就地报错且不回传，修好即恢复', async() => {
    const wrapper = await openDialog()
    await clickTab(wrapper, 1)
    // 编辑器子树在重渲染时可能整棵重建，每步都从活树重新解析
    const editor = () => wrapper.findAll('.code-json').filter(inActivePane)[0]
    // 坏值防线在 JSON 代码形态里走：先把编辑器切到代码态
    const codeBtn = editor().findAll('button').find(b => b.text() === t('nasub.editors.code'))
    await codeBtn!.trigger('click')
    await nextTick()
    const area = () => editor().get('.code-area textarea')
    // 合法值正常回传
    await area().setValue('{"gpt-4o":"gpt-4o-2024-08-06"}')
    expect(editor().find('.code-error').exists()).toBe(false)
    // 打坏它：就地报错（原因条说清哪里不对；期望形态的警示条是另一条）
    await area().setValue('{"gpt-4o":}')
    expect(editor().find('.cje__alert:not(.cje__alert--guard)').text())
      .toBe(i18n.global.t('nasub.editors.jsonBad', { name: t('nasub.templates.modelMapping') }))
    // 修好：报错消失。el-input 对「与 modelValue 相同的值」不回传（非法输入
    // 后原生框已被重置回合法串），恢复步的值必须真的变化才会再进校验
    await area().setValue('{"gpt-4o": "gpt-4o-2024-08-06"}')
    await nextTick()
    expect(editor().find('.code-error').exists()).toBe(false)
    wrapper.unmount()
  })
})

/** 列表渲染形态：ProTable 的 default 槽包进真 el-table（列定义靠它注入
 *  表格上下文，行渲染也要它）——站点状态标记列与行操作（编辑弹窗）的
 *  用例走这里。actions 具名槽挂在表格后面，行取第一行。 */
async function mountList() {
  const wrapper = mount(TemplatesPanel, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        ProTable: {
          props: ['table'],
          template: '<div class="protable-stub"><el-table :data="table.rows"><slot /></el-table>' +
            '<slot name="actions" :row="table.rows[0]" /></div>'
        },
        ...selectStubs
      }
    }
  })
  await flushPromises()
  await nextTick()
  return wrapper
}

describe('TemplatesPanel 模板列表的站点状态标记', () => {
  // 绑定站点停收（accept_new=false）/连接不可用（poolReason）：行仍列出
  // （管理面看得见受影响面），但带红标记——模板已不可被上号选中
  it('停收/失联站点的模板行带标记，健康站点无标记', async() => {
    const row = (over: Record<string, unknown>) => ({
      id: 0, name: '', groupIds: [7], channelGroupNames: ['官方直连'], channelType: 1,
      baseUrl: '', models: 'gpt-4o', groupName: 'default', poolId: 1, poolName: 'p1',
      priority: 0, weight: 0, enabled: true, ...over
    })
    mocks.listTemplates.mockResolvedValueOnce({ code: 200, data: { list: [
      row({ id: 1, name: 'ok-tpl', poolAcceptNew: true, poolReason: '' }),
      row({ id: 2, name: 'stopped-tpl', poolId: 2, poolName: 'p2', poolAcceptNew: false, poolReason: '' }),
      row({ id: 3, name: 'down-tpl', poolId: 2, poolName: 'p2', poolAcceptNew: true, poolReason: 'ping refused' })
    ] as never, count: 3 }})
    const wrapper = await mountList()
    const rows = wrapper.findAll('.el-table__row')
    expect(rows).toHaveLength(3)
    expect(rows[0].find('.pool-state-tag').exists()).toBe(false)
    expect(rows[1].find('.pool-state-tag').text()).toBe(t('nasub.templates.poolStopped'))
    expect(rows[2].find('.pool-state-tag').text()).toBe(t('nasub.templates.poolDisabled'))
    wrapper.unmount()
  })
})

describe('TemplatesPanel 编辑弹窗的渠道分组只读', () => {
  // 绑定分组创建后锁定：编辑弹窗里渠道分组下拉禁用，提示语换成锁定口径
  // （换分组走新建模板）——列表的编辑按钮经 actions 槽点进去
  it('编辑模板：渠道分组下拉禁用，提示绑定创建后不可更改', async() => {
    mocks.listTemplates.mockResolvedValueOnce({ code: 200, data: { list: [{
      id: 5, name: 't5', groupIds: [7], channelGroupNames: ['官方直连'], channelType: 1,
      baseUrl: 'https://api.example.com', models: 'gpt-4o', groupName: 'default', poolId: 1,
      poolName: 'p1', priority: 0, weight: 0, enabled: true
    }] as never, count: 1 }})
    const wrapper = await mountList()
    const edit = wrapper.findAll('button').find(b => b.text() === t('common.edit'))
    await edit!.trigger('click')
    await flushPromises()
    await nextTick()
    const inputs = wrapper.findAll('.el-dialog .select-stub-input')
    // [0]=站点（恒锁定） [1]=渠道分组（编辑只读） [2]=远端分组 [3]=模型
    expect(inputs).toHaveLength(4)
    expect(inputs[1].attributes('disabled')).toBeDefined()
    // 模型仍按存量行回显，未被只读的分组连累
    expect((inputs[3].element as HTMLInputElement).value).toBe('gpt-4o')
    expect(wrapper.get('.el-dialog').text()).toContain(t('nasub.templates.channelGroupLocked'))
    wrapper.unmount()
  })
})

/**
 * 停用不再是一步到位：开关关掉先出确认弹窗（名下还有多少渠道在跑、要不要
 * 一并停），模板自己此刻还没停——弹窗替身只负责把「谁被点名」摆出来。行开
 * 关在 ProTable 的默认插槽里（替身不渲染），这里直接调面板上的同一入口。
 */
describe('TemplatesPanel 停用确认', () => {
  const mountPanel = async() => {
    const wrapper = mount(TemplatesPanel, {
      global: {
        plugins: [ElementPlus],
        stubs: {
          teleport: true,
          ProTable: { template: '<div class="protable-stub"><slot name="search" /><slot name="toolbar" /></div>' },
          DisableConfirmDialog: {
            props: ['visible', 'targets'],
            template: '<div v-if="visible" class="disable-stub">{{ JSON.stringify(targets) }}</div>'
          },
          ...selectStubs
        }
      }
    })
    await flushPromises()
    return wrapper
  }
  const pointed = (wrapper: Awaited<ReturnType<typeof mountPanel>>) =>
    JSON.parse(wrapper.find('.disable-stub').text()) as Array<{ kind: string; id: number; name: string }>
  const toggle = (wrapper: Awaited<ReturnType<typeof mountPanel>>, enabled: boolean) =>
    (wrapper.vm as unknown as { toggleEnabled(row: { id: number; name: string }, enabled: boolean): Promise<void> })
      .toggleEnabled({ id: 21, name: 'gpt-4o 模板' }, enabled)

  beforeEach(() => {
    mocks.setTemplateStatus.mockClear()
  })

  it('开关关掉先出确认弹窗：此刻模板没停，弹窗点名的是这一个模板', async() => {
    const wrapper = await mountPanel()
    expect(wrapper.find('.disable-stub').exists()).toBe(false)

    await toggle(wrapper, false)
    await flushPromises()

    expect(mocks.setTemplateStatus).not.toHaveBeenCalled()
    expect(pointed(wrapper)).toEqual([{ kind: 'template', id: 21, name: 'gpt-4o 模板' }])
  })

  it('开关打开照旧一步到位（启用没有影响面可看）', async() => {
    const wrapper = await mountPanel()

    await toggle(wrapper, true)
    await flushPromises()

    expect(mocks.setTemplateStatus).toHaveBeenCalledWith(21, true)
    expect(wrapper.find('.disable-stub').exists()).toBe(false)
  })
})
