import { describe, it, expect } from 'vitest'
import {
  scanKeys, autoMode, vertexJsonBadAt, buildUploadPayload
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
