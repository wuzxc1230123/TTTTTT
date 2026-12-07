import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import { defineComponent, h, nextTick, ref } from 'vue'
import ElementPlus from 'element-plus'
import { i18n } from '@/lang'
import CodeJsonEditor from '@/components/nasub/CodeJsonEditor.vue'

/**
 * JSON 双模式编辑器（new-api 同款：可视化键值行 ↔ JSON 代码）。设计里
 * 最容易回归踩线的几处：默认可视化（空值/合法对象都成行），坏 JSON 只能
 * 留在代码态修；字符串值原样往返（"500" 不悄悄变数字），非字符串值按
 * 类型往返（param_override 的数字/布尔/嵌套对象不被拍平成字符串）；整表
 * 删空回传空串（= 未配置），不是 "{}"；代码态半截 JSON 只报错不回传。
 */

const t = (key: string) => i18n.global.t(key)

/** 真父级挂具：模拟 v-model（回传即回写 prop），外面记回传流水供断言。 */
function mountEditor(modelValue = '', templates?: { label: string; value: string }[]) {
  type Tpl = { label: string; value: string }
  const updates: string[] = []
  const v = ref(modelValue)
  const setOuter = (s: string) => { v.value = s }
  const Harness = defineComponent({
    setup() {
      return () => h(CodeJsonEditor, {
        modelValue: v.value,
        'onUpdate:modelValue': (nv: string) => { updates.push(nv); v.value = nv },
        rows: 4,
        templates: (templates ?? []) as Tpl[]
      })
    }
  })
  const w = mount(Harness, { global: { plugins: [ElementPlus, i18n] }})
  return { w, updates, setOuter }
}

type Ctx = ReturnType<typeof mountEditor>

const keyAt = (c: Ctx, i = 0) => c.w.findAll('.kv-key input')[i]!
const valueAt = (c: Ctx, i = 0) => c.w.findAll('.kv-value input')[i]!
/** 就地报错条（原因 alert；期望形态的常驻警示条带 --guard 修饰符，不在其列）。 */
const reasonAlert = (c: Ctx) => c.w.find('.cje__alert:not(.cje__alert--guard)')
/** 最近一次回传值（解析过的）；emittedRaw 取原始串。 */
const lastEmitted = (c: Ctx) => JSON.parse(c.updates[c.updates.length - 1])
const emittedRaw = (c: Ctx) => c.updates[c.updates.length - 1]
const modeBtn = (c: Ctx, which: 'visual' | 'code') =>
  c.w.findAll('button').find(b => b.text() === t(which === 'visual' ? 'nasub.editors.visual' : 'nasub.editors.code'))!

describe('可视化模式（默认）', () => {
  it('空值默认可视化成空表：添加行、填写键值即回传 JSON；键留空的行不落', async() => {
    const c = mountEditor()
    expect(c.w.find('.cje__empty').exists()).toBe(true)
    expect(c.w.find('.code-area').exists()).toBe(false)
    // 两行：第二行键在、值留空也照落（键在即算数）
    await c.w.get('.kv-add').trigger('click')
    await c.w.get('.kv-add').trigger('click')
    await keyAt(c, 0).setValue('gpt-4o')
    await valueAt(c, 0).setValue('gpt-4o-2024-08-06')
    await keyAt(c, 1).setValue('o3')
    expect(lastEmitted(c)).toEqual({ 'gpt-4o': 'gpt-4o-2024-08-06', o3: '' })
    // 删行：只删自己那一行
    await c.w.findAll('.kv-del')[1]!.trigger('click')
    expect(lastEmitted(c)).toEqual({ 'gpt-4o': 'gpt-4o-2024-08-06' })
    c.w.unmount()
  })

  it('整表删空回传空串（= 未配置），不是 "{}"', async() => {
    const c = mountEditor('{"a":"b"}')
    await c.w.get('.kv-del').trigger('click')
    expect(emittedRaw(c)).toBe('')
    c.w.unmount()
  })
})

describe('值的类型保真', () => {
  it('字符串值原样往返："500" 不悄悄变数字', async() => {
    const c = mountEditor('{"429":"500"}')
    expect((keyAt(c).element as HTMLInputElement).value).toBe('429')
    expect((valueAt(c).element as HTMLInputElement).value).toBe('500')
    await valueAt(c).setValue('502')
    const out = lastEmitted(c) as Record<string, unknown>
    expect(out['429']).toBe('502')
    c.w.unmount()
  })

  it('非字符串值按类型往返：数字/布尔/嵌套对象不被拍平成字符串', async() => {
    const c = mountEditor('{"temperature":0.7,"on":true,"thinking":{"type":"disabled"}}')
    const cells = c.w.findAll('.kv-value input').map(i => (i.element as HTMLInputElement).value)
    expect(cells).toEqual(['0.7', 'true', '{"type":"disabled"}'])
    await valueAt(c, 0).setValue('0.9')
    const out = lastEmitted(c) as Record<string, unknown>
    expect(out.temperature).toBe(0.9)
    expect(out.on).toBe(true)
    expect(out.thinking).toEqual({ type: 'disabled' })
    c.w.unmount()
  })
})

describe('模式切换', () => {
  it('可视化 → 代码：textarea 呈现现值；坏 JSON 报错不回传，修好恢复', async() => {
    const c = mountEditor('{"a":"b"}')
    await modeBtn(c, 'code').trigger('click')
    await nextTick()
    const area = () => c.w.get('.code-area textarea')
    // 切到代码态给的是给人读的一份：缩进 2 格、一行一键
    expect((area().element as HTMLTextAreaElement).value).toBe('{\n  "a": "b"\n}')
    // 打坏它：就地报错；代码态所见即所存——坏文本也原样回传（保存前的
    // jsonFieldGuard 闸门负责拦），编辑器自己不悄悄替换父级的值
    await area().setValue('{"a":}')
    expect(reasonAlert(c).text()).toBe(i18n.global.t('nasub.editors.jsonBad', { name: t('nasub.editors.unnamed') }))
    expect(emittedRaw(c)).toBe('{"a":}')
    // 修好：报错消失，合法值正常回传
    await area().setValue('{"a":"c"}')
    await nextTick()
    expect(c.w.find('.code-error').exists()).toBe(false)
    expect(reasonAlert(c).exists()).toBe(false)
    expect(emittedRaw(c)).toBe('{"a":"c"}')
    c.w.unmount()
  })

  it('坏 JSON 拦住切可视化：留在代码态报错，输入不被毁', async() => {
    const c = mountEditor('{"bad":}') // 初始即坏 → 落在代码态
    expect(c.w.find('.code-area').exists()).toBe(true)
    await modeBtn(c, 'visual').trigger('click')
    expect(reasonAlert(c).text()).toBe(i18n.global.t('nasub.editors.jsonBad', { name: t('nasub.editors.unnamed') }))
    expect(c.w.find('.code-area').exists()).toBe(true)
    expect((c.w.get('.code-area textarea').element as HTMLTextAreaElement).value).toBe('{"bad":}')
    c.w.unmount()
  })
})

describe('工具栏', () => {
  it('示例一键填入（可视化态解析成行）与一键清空', async() => {
    const c = mountEditor('', [{ label: '示例', value: '{"gpt-4o":"gpt-4o-2024-08-06"}' }])
    await c.w.findAll('button').find(b => b.text() === '示例')!.trigger('click')
    await nextTick()
    expect((keyAt(c).element as HTMLInputElement).value).toBe('gpt-4o')
    expect((valueAt(c).element as HTMLInputElement).value).toBe('gpt-4o-2024-08-06')
    expect(lastEmitted(c)).toEqual({ 'gpt-4o': 'gpt-4o-2024-08-06' })
    await c.w.findAll('button').find(b => b.text() === t('nasub.editors.clear'))!.trigger('click')
    await nextTick()
    expect(c.w.findAll('.kv-key input')).toHaveLength(0)
    expect(emittedRaw(c)).toBe('')
    c.w.unmount()
  })

  it('格式化只在代码态出现：点了即缩进 2 格重排回传', async() => {
    const c = mountEditor('')
    expect(c.w.findAll('button').some(b => b.text() === t('nasub.editors.format'))).toBe(false)
    await modeBtn(c, 'code').trigger('click')
    await nextTick()
    expect(c.w.findAll('button').some(b => b.text() === t('nasub.editors.format'))).toBe(true)
    await c.w.get('.code-area textarea').setValue('{ "a": "b" }')
    await nextTick() // 回传先落回 prop，格式化读的是现值
    await c.w.findAll('button').find(b => b.text() === t('nasub.editors.format'))!.trigger('click')
    expect(emittedRaw(c)).toBe('{\n  "a": "b"\n}')
    c.w.unmount()
  })
})

describe('外部值变化（父级回填/重置）', () => {
  it('父级回填别的对象：行重建；父级重置空串：行清空、仍是可视化态', async() => {
    const c = mountEditor('')
    await c.w.get('.kv-add').trigger('click')
    await keyAt(c).setValue('a')
    await valueAt(c).setValue('b')
    expect(c.w.findAll('.kv-key input')).toHaveLength(1)
    c.setOuter('{"x":"1","y":"2"}')
    await nextTick()
    expect(c.w.findAll('.kv-key input')).toHaveLength(2)
    expect((keyAt(c, 1).element as HTMLInputElement).value).toBe('y')
    c.setOuter('')
    await nextTick()
    expect(c.w.findAll('.kv-key input')).toHaveLength(0)
    expect(c.w.find('.cje__empty').exists()).toBe(true)
    c.w.unmount()
  })
})
