import { describe, it, expect } from 'vitest'
import {
  scanKeys, autoMode, vertexJsonBadAt, buildUploadPayload,
  buildMatchPayload, groupOptions, modelsOfGroup
} from '@/constants/channelKeyMode'

/**
 * 添加供货页的密钥纯逻辑：行扫描 / 去重与后端 dedupKeys 同口径，模式
 * 自动识别（单行=单个、多行=批量、Vertex JSON 按对象计数、api_key 恒
 * 单个），提交体与后端 CreateRequest 字段一一对应。
 */

describe('scanKeys', () => {
  it('trim、丢空行、保序去重并计数', () => {
    const r = scanKeys('  a \n\n b \na\n')
    expect(r.keys).toEqual(['a', 'b'])
    expect(r.count).toBe(3) // 非空行
    expect(r.deduped).toBe(1)
  })

  it('空输入得空清单', () => {
    expect(scanKeys('').keys).toEqual([])
    expect(scanKeys('  \n \n').count).toBe(0)
  })
})

describe('autoMode', () => {
  it('单行 = 单个，多行 = 批量', () => {
    expect(autoMode('sk-1')).toBe('single')
    expect(autoMode('sk-1\nsk-2')).toBe('batch')
    expect(autoMode('')).toBe('single')
  })

  it('Vertex API 密钥模式恒为单个', () => {
    expect(autoMode('k1\nk2', { singleOnly: true })).toBe('single')
  })

  it('Vertex JSON 模式按完整对象计数：一个 = 单个，两个 = 批量', () => {
    const obj = '{"type":"service_account"}'
    expect(autoMode(obj, { vertexJson: true })).toBe('single')
    expect(autoMode(`${obj}\n${obj}`, { vertexJson: true })).toBe('batch')
    // 半截对象不计：落定前归单个
    expect(autoMode('{"type":', { vertexJson: true })).toBe('single')
  })
})

describe('vertexJsonBadAt', () => {
  it('逐段校验，返回第一段非法的序号（1 起）', () => {
    expect(vertexJsonBadAt('{"a":1}\n{"b":2}')).toBe(0)
    expect(vertexJsonBadAt('{"a":1}\nnot-json')).toBe(2)
    expect(vertexJsonBadAt('')).toBe(0)
    expect(vertexJsonBadAt('\n \n{"a":1}')).toBe(0) // 空行跳过
  })
})

describe('buildUploadPayload', () => {
  it('基础字段与后端 CreateRequest 对齐，label 收尾去空白', () => {
    const p = buildUploadPayload({ templateId: 7, label: ' 客户A ', key: 'sk-1', mode: 'single' })
    expect(p).toEqual({ template_id: 7, label: '客户A', key: 'sk-1', mode: 'single' })
  })

  it('多密钥聚合携带策略；其余模式不带', () => {
    const multi = buildUploadPayload({ templateId: 1, label: '', key: 'k', mode: 'multi_to_single', multiKeyMode: 'polling' })
    expect(multi.multi_key_mode).toBe('polling')
    const batch = buildUploadPayload({ templateId: 1, label: '', key: 'k', mode: 'batch', multiKeyMode: 'polling' })
    expect(batch.multi_key_mode).toBeUndefined()
  })

  it('模型子集与 extra 非空才携带', () => {
    const bare = buildUploadPayload({ templateId: 1, label: '', key: 'k', mode: 'single' })
    expect(bare.models).toBeUndefined()
    expect(bare.extra).toBeUndefined()

    const full = buildUploadPayload({
      templateId: 1, label: '', key: 'k', mode: 'single',
      models: 'm1,m2', extra: { azureEndpoint: 'https://x' }
    })
    expect(full.models).toBe('m1,m2')
    expect(full.extra).toEqual({ azureEndpoint: 'https://x' })
  })
})

// 分组级联（分类→分组→模型）：后端 Types() 每个启用模板一行下发
// group_id/group_name，前端按它去重出分组选项、模型候选收窄到所选分组。
describe('groupOptions', () => {
  const rows = [
    { type: 1, group_id: 11, group_name: '官方直连', models: 'gpt-4o,gpt-4o-mini' },
    { type: 1, group_id: 11, group_name: '官方直连', models: 'gpt-4o,o3' },
    { type: 1, group_id: 12, group_name: '倍率组', models: 'gpt-4o' },
    { type: 2, group_id: 21, group_name: '别的分类', models: 'm' }
  ]

  it('按分类过滤并按 group_id 去重，保序', () => {
    expect(groupOptions(rows, 1)).toEqual([
      { id: 11, name: '官方直连' },
      { id: 12, name: '倍率组' }
    ])
    expect(groupOptions(rows, 2)).toEqual([{ id: 21, name: '别的分类' }])
    expect(groupOptions(rows, 99)).toEqual([])
  })

  it('缺 group_id 的行（旧后端/未绑定）不产生选项', () => {
    expect(groupOptions([{ type: 1, models: 'm' }], 1)).toEqual([])
  })

  it('启用模板 models 为空的分组不可选（避免「点进去模型列表为空」的死胡同）', () => {
    const rows = [
      { type: 1, group_id: 11, group_name: '官方直连', models: 'gpt-4o' },
      { type: 1, group_id: 12, group_name: '坏种子组', models: '' },
      { type: 1, group_id: 13, models: undefined }
    ]
    expect(groupOptions(rows, 1)).toEqual([{ id: 11, name: '官方直连' }])
    // 名字缺失退化为 #id（有模型时）
    expect(groupOptions([{ type: 1, group_id: 33, models: 'm' }], 1)).toEqual([{ id: 33, name: '#33' }])
  })

  it('停用分组（group_enabled=false）不产生选项，缺省视为启用', () => {
    const rows = [
      { type: 1, group_id: 11, group_name: 'Test2', group_enabled: true, models: 'gpt-4o' },
      { type: 1, group_id: 12, group_name: 'Test', group_enabled: false, models: 'gpt-4o' },
      { type: 1, group_id: 13, group_name: '旧行无标记', models: 'gpt-4o' }
    ]
    // 停用组不可见亦不可选（与后端 createMatched 的 enabled 校验同口径）；
    // 行照发的口径留给显示侧（分组名解析），级联在这里收窄
    expect(groupOptions(rows, 1)).toEqual([
      { id: 11, name: 'Test2' },
      { id: 13, name: '旧行无标记' }
    ])
    // 全组停用 = 该分类无可选分组（上传页走「暂无分组」空态提示）
    expect(groupOptions([
      { type: 2, group_id: 21, group_name: 'Test', group_enabled: false, models: 'm' }
    ], 2)).toEqual([])
  })
})

describe('modelsOfGroup', () => {
  const rows = [
    { type: 1, group_id: 11, models: 'gpt-4o,gpt-4o-mini' },
    { type: 1, group_id: 11, models: 'gpt-4o,o3' },
    { type: 1, group_id: 12, models: 'gpt-4o' }
  ]

  it('只取所选分组模板模型的并集（去重保序）', () => {
    expect(modelsOfGroup(rows, 1, 11)).toEqual(['gpt-4o', 'gpt-4o-mini', 'o3'])
    expect(modelsOfGroup(rows, 1, 12)).toEqual(['gpt-4o'])
    expect(modelsOfGroup(rows, 1, 99)).toEqual([])
  })

  it('跨分类同名分组不串味', () => {
    expect(modelsOfGroup([{ type: 2, group_id: 11, models: 'm2' }], 2, 11)).toEqual(['m2'])
    expect(modelsOfGroup([{ type: 2, group_id: 11, models: 'm2' }], 1, 11)).toEqual([])
  })
})

describe('buildMatchPayload', () => {
  it('group_id 随提交体下发（匹配只在该分组的启用模板里进行）', () => {
    const p = buildMatchPayload({
      type: 1, groupId: 11, label: ' 客户A ', key: 'sk-1', mode: 'single', models: ['gpt-4o', 'o3']
    })
    expect(p.type).toBe(1)
    expect(p.group_id).toBe(11)
    expect(p.template_id).toBe(0)
    expect(p.label).toBe('客户A')
    expect(p.models).toBe('gpt-4o,o3')
  })

  it('聚合模式携带策略；基础字段其余对齐', () => {
    const p = buildMatchPayload({
      type: 1, groupId: 12, label: '', key: 'k', mode: 'multi_to_single',
      multiKeyMode: 'random', models: ['m1']
    })
    expect(p.multi_key_mode).toBe('random')
    expect(p.mode).toBe('multi_to_single')
  })
})
