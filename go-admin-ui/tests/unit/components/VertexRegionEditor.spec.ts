import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import ElementPlus from 'element-plus'
import { i18n } from '@/lang'
import VertexRegionEditor from '@/components/nasub/VertexRegionEditor.vue'

/**
 * Vertex 部署区域编辑器（对齐 tokenrio 部署地区设计）：可视化 = 默认区域
 * + 模型专用区域行，手动编辑 = JSON 原文；存储口径是对象字符串（default
 * 在前），全空 = 未设置（''）。坏 JSON 留在手动模式并被提示，不合法不切
 * 回可视化；「填入模板」带入基线（无则 {"default":"global"}）。
 */

const mountEditor = (modelValue = '', templateBaseline = '') =>
  mount(VertexRegionEditor, {
    props: { modelValue, field: 'pf:other', templateBaseline },
    global: { plugins: [ElementPlus, i18n] }
  })

const emitOf = (w: ReturnType<typeof mountEditor>): string => {
  const emitted = w.emitted('update:modelValue')
  return emitted && emitted.length > 0 ? String(emitted![emitted!.length - 1]![0]) : ''
}

describe('VertexRegionEditor 部署区域编辑器', () => {
  it('合法对象进可视化：默认区域 + 模型专用行按 JSON 灌入', async() => {
    const w = mountEditor('{"default":"global","gemini-1.5-pro-002":"us-central1"}')
    await nextTick()
    expect(w.text()).toContain('默认区域')
    expect(w.text()).toContain('模型专用区域')
    const inputs = w.findAll('input')
    expect((inputs[0]!.element as HTMLInputElement).value).toBe('global')
    expect((inputs[1]!.element as HTMLInputElement).value).toBe('gemini-1.5-pro-002')
    expect((inputs[2]!.element as HTMLInputElement).value).toBe('us-central1')
    expect(w.attributes('data-json-field')).toBe('pf:other')
    w.unmount()
  })

  it('可视化编辑即改即存：添加模型行并填区域 → emit 对象串（default 在前）', async() => {
    const w = mountEditor('{"default":"global"}')
    await nextTick()
    // 添加一行模型专用区域（默认区域输入 + 行的模型/区域输入 = 共 3 个）
    await w.findAll('button').find(b => b.text() === '添加模型区域')!.trigger('click')
    await nextTick()
    const inputs = w.findAll('input')
    expect(inputs).toHaveLength(3)
    await inputs[1]!.setValue('gemini-1.5-pro-002')
    await inputs[2]!.setValue('us-central1')
    const last = emitOf(w)
    expect(JSON.parse(last)).toEqual({ default: 'global', 'gemini-1.5-pro-002': 'us-central1' })
    expect(last.indexOf('default')).toBeLessThan(last.indexOf('gemini-1.5-pro-002'))
    w.unmount()
  })

  it('全空 = 未设置（emit 空串）', async() => {
    const w = mountEditor('{"default":"global"}')
    await nextTick()
    await w.findAll('input')[0]!.setValue('')
    expect(emitOf(w)).toBe('')
    w.unmount()
  })

  it('坏 JSON 落在手动模式且提示；修好才能切可视化', async() => {
    const w = mountEditor('{"default":')
    await nextTick()
    expect(w.text()).toContain('手动编辑')
    expect(w.text()).toContain('JSON 不合法')
    // textarea 修正为合法对象后即可切回可视化
    await w.find('textarea').setValue('{"default":"global"}')
    await nextTick()
    const vis = w.findAll('button').find(b => b.text() === '可视化')!
    await vis.trigger('click')
    await nextTick()
    expect((w.findAll('input')[0]!.element as HTMLInputElement).value).toBe('global')
    w.unmount()
  })

  it('填入模板：无基线用 {"default":"global"}；有基线用基线', async() => {
    const w1 = mountEditor('')
    await nextTick()
    await w1.findAll('button').find(b => b.text() === '填入模板')!.trigger('click')
    expect(emitOf(w1)).toBe('{"default":"global"}')
    w1.unmount()

    const w2 = mountEditor('', '{"default":"asia-east1","m":"eu-west1"}')
    await nextTick()
    await w2.findAll('button').find(b => b.text() === '填入模板')!.trigger('click')
    const v = emitOf(w2)
    expect(JSON.parse(v)).toEqual({ default: 'asia-east1', m: 'eu-west1' })
    // 基线灌进可视化：两个模型行
    expect(w2.findAll('.vreg-row')).toHaveLength(1)
    w2.unmount()
  })
})
