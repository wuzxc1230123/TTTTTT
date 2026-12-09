import { describe, it, expect } from 'vitest'
import {
  scanKeys, nextRequestId, buildUploadPayload, UPLOAD_KEY_LINES_MAX,
  typeTemplateOf, TYPE_ACCENTS, checkKeySegments
} from '@/constants/uploadKeys'

/** 上传密钥纯逻辑：扫描去重、幂等键、载荷组装、类型模板与段校验。 */
describe('uploadKeys constants', () => {
  it('scanKeys：逐行 trim、去空行、保序去重', () => {
    const r = scanKeys('sk-a \n\n sk-b\nsk-a\n')
    expect(r.keys).toEqual(['sk-a', 'sk-b'])
    expect(r.count).toBe(3)
    expect(r.deduped).toBe(1)
    expect(r.keys.length + r.deduped).toBe(r.count)
  })

  it('scanKeys：空文本', () => {
    expect(scanKeys('').keys).toEqual([])
    expect(scanKeys(undefined as unknown as string).count).toBe(0)
  })

  it('nextRequestId：uuid 形态且每次不同', () => {
    const a = nextRequestId()
    const b = nextRequestId()
    expect(a).not.toBe(b)
    expect(a.length).toBeGreaterThan(10)
  })

  it('buildUploadPayload：label trim，字段与后端 SupplyKeyCreateReq 对齐', () => {
    const p = buildUploadPayload({
      channelType: 'anthropic', label: ' 七月批次 ', mode: 'batch',
      key: 'sk-a\n', requestId: 'req-1'
    })
    expect(p).toEqual({ channelType: 'anthropic', label: '七月批次', mode: 'batch', key: 'sk-a\n', requestId: 'req-1' })
    expect(UPLOAD_KEY_LINES_MAX).toBe(50)
  })

  it('typeTemplateOf：已知类型码给专属模板，未知走通用（无校验无占位）', () => {
    expect(typeTemplateOf(14).placeholderSingle).toContain('sk-ant')
    expect(typeTemplateOf(3).segments).toBe(3) // Azure 三段式
    expect(typeTemplateOf(33).segments).toBe(2) // AWS 两段
    expect(typeTemplateOf(41).jsonUpload).toBe(true) // Vertex JSON 上传区
    // 未知类型码：通用模板，不校验不带格式说明
    const generic = typeTemplateOf(999)
    expect(generic.segments).toBe(0)
    expect(generic.hintKey).toBe('')
    expect(generic.placeholderSingle).toBe('')
  })

  it('TYPE_ACCENTS：品牌色按类型码可查（纯视觉，未知不炸）', () => {
    expect(TYPE_ACCENTS[14]).toBe('#d97757')
    expect(TYPE_ACCENTS[999]).toBeUndefined()
  })

  it('checkKeySegments：段数不符或空段是坏行，JSON 行跳过', () => {
    // Azure 三段：两段坏、空段坏、三段好；JSON 凭据行不按行拆
    const r = checkKeySegments(3, ['res|key', 'res|key|v1', 'res||v1', '{ "type": 1 }'])
    expect(r.bad).toBe(2)
    expect(r.firstBad).toBe(1)
    // 段数 0（不校验的类型）：永远全好
    expect(checkKeySegments(0, ['whatever'])).toEqual({ bad: 0, firstBad: 0 })
    // 空清单：没有坏行
    expect(checkKeySegments(3, [])).toEqual({ bad: 0, firstBad: 0 })
  })
})
