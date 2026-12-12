import { describe, it, expect } from 'vitest'
import {
  scanKeys, nextRequestId, buildUploadPayload, UPLOAD_KEY_LINES_MAX,
  typeTemplateOf, CATEGORY_META, categoryMetaOf, TPM_QUICK_VALUES, RPM_QUICK_VALUES,
  checkKeySegments, checkProxyLines, isVertexValue, buildRegionConfig, VERTEX_REGION_OPTIONS
} from '@/constants/uploadKeys'

/** 上传密钥纯逻辑：扫描去重、幂等键、载荷组装、分类元数据与逐行校验。 */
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

  it('buildUploadPayload：label trim，tpm/rpm 可选可省，与后端 SupplyKeyCreateReq 对齐', () => {
    const p = buildUploadPayload({
      channelType: 'anthropic', label: ' 七月批次 ', mode: 'batch',
      key: 'sk-a\n', requestId: 'req-1'
    })
    expect(p).toEqual({ channelType: 'anthropic', label: '七月批次', mode: 'batch', key: 'sk-a\n', requestId: 'req-1' })
    const withRate = buildUploadPayload({
      channelType: 'awsb', label: '', mode: 'single', key: 'k', tpm: 600000, rpm: 300, requestId: 'req-2'
    })
    expect(withRate.tpm).toBe(600000)
    expect(withRate.rpm).toBe(300)
    expect(UPLOAD_KEY_LINES_MAX).toBe(50)
  })

  it('typeTemplateOf：按目录 value 给专属模板，未知 value 走通用', () => {
    expect(typeTemplateOf('anthropic').placeholderSingle).toContain('sk-ant')
    expect(typeTemplateOf('azure').segments).toBe(3) // Azure 三段式
    expect(typeTemplateOf('awsb_proxy').proxyLine).toBe(true) // 代理：行内 BaseURL 校验，不与 awsb 共用模板
    expect(typeTemplateOf('vertexai').jsonUpload).toBe(true) // Vertex JSON 上传区
    expect(typeTemplateOf('vertexai_claude').jsonUpload).toBe(true)
    // OpenRouter 两个变体：sk-or-v1- 占位，专属格式说明
    expect(typeTemplateOf('openrouter_claude').placeholderSingle).toContain('sk-or-v1')
    expect(typeTemplateOf('openrouter_claude').hintKey).toBe('openrouter_claude')
    expect(typeTemplateOf('openrouter_gemini').placeholderBatch).toContain('sk-or-v1')
    // 未知 value（管理员自建分类）：通用模板，不校验不带格式说明——
    // 新分类要家族格式就在 VALUE_TEMPLATES 补一行
    const generic = typeTemplateOf('deepseek')
    expect(generic.segments).toBe(0)
    expect(generic.hintKey).toBe('')
    expect(generic.placeholderSingle).toBe('')
  })

  it('分类元数据：按 value 扁平映射（无品牌归组），未知 value 兜底；RPM/TPM 快捷值档位', () => {
    // 每个目录 value 一张卡（awSB 与 awsb_proxy 不再同卡）
    expect(CATEGORY_META.aws).toBeUndefined()
    expect(categoryMetaOf('awsb')).toMatchObject({ subtitleKey: 'awsb', accent: '#ff9900' })
    expect(categoryMetaOf('awsb_proxy').accent).toBe('#ff9900')
    expect(categoryMetaOf('vertexai_claude').subtitleKey).toBe('vertexai_claude')
    // OpenRouter 两个变体与主入口同色（紫），副标题独立
    expect(categoryMetaOf('openrouter_claude')).toMatchObject({ subtitleKey: 'openrouter_claude', accent: '#8b5cf6' })
    expect(categoryMetaOf('openrouter_gemini')).toMatchObject({ subtitleKey: 'openrouter_gemini', accent: '#8b5cf6' })
    // 未知 value：兜底（无副标题、accent 空串由样式回退主色）
    expect(categoryMetaOf('deepseek')).toEqual({ subtitleKey: '', accent: '' })
    // RPM/TPM 快捷值（对齐 tokenrio 档位）
    expect(TPM_QUICK_VALUES).toEqual([100000, 600000, 1000000, 50000000, 100000000])
    expect(RPM_QUICK_VALUES).toEqual([60, 300, 1000, 5000, 10000])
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

  it('checkProxyLines：每行两段且 BaseURL 限官方地址，否则点名坏行', () => {
    const ok = checkProxyLines([
      'sk-ant-a https://bedrock-mantle.us-east-1.api.aws',
      'sk-ant-b,https://bedrock-runtime.eu-west-3.amazonaws.com',
      'sk-ant-c https://aws-external-anthropic.ap-northeast-1.api.aws/'
    ])
    expect(ok).toEqual({ bad: 0, firstBad: 0 })
    const r = checkProxyLines([
      'sk-ant-a', // 缺 Base URL
      'sk-ant-b https://evil.example.com', // 白名单外
      'sk-ant-c https://bedrock-mantle.us-east-1.api.aws'
    ])
    expect(r.bad).toBe(2)
    expect(r.firstBad).toBe(1)
  })

  it('isVertexValue：仅 vertexai/vertexai_claude 出部署地区与双格式', () => {
    expect(isVertexValue('vertexai')).toBe(true)
    expect(isVertexValue('vertexai_claude')).toBe(true)
    expect(isVertexValue('awsb_proxy')).toBe(false)
    expect(isVertexValue('anthropic')).toBe(false)
  })

  it('buildRegionConfig：无专用行送纯区域字符串，有行送 JSON（default 在前）', () => {
    expect(buildRegionConfig('global', [])).toBe('global')
    expect(buildRegionConfig('', [])).toBe('global') // 空默认兜底 global
    expect(buildRegionConfig('  ', [{ model: '', region: '' }])).toBe('global') // 空行剔除
    expect(buildRegionConfig('global', [
      { model: 'gemini-2.0-flash', region: 'europe-west2' },
      { model: 'claude-3-5-sonnet', region: 'europe-west1' }
    ])).toBe('{"default":"global","gemini-2.0-flash":"europe-west2","claude-3-5-sonnet":"europe-west1"}')
  })

  it('VERTEX_REGION_OPTIONS：global 在列且常用区域齐备（默认区域下拉候选）', () => {
    expect(VERTEX_REGION_OPTIONS).toContain('global')
    expect(VERTEX_REGION_OPTIONS).toContain('us-central1')
    expect(VERTEX_REGION_OPTIONS).toContain('europe-west2')
    expect(VERTEX_REGION_OPTIONS).toContain('asia-northeast1')
    expect(new Set(VERTEX_REGION_OPTIONS).size).toBe(VERTEX_REGION_OPTIONS.length) // 无重复
  })

  it('buildUploadPayload：region 可选（仅 Vertex 分类上送）', () => {
    const p = buildUploadPayload({
      channelType: 'vertexai', label: '', mode: 'batch', key: 'AIza-a',
      region: '{"default":"global"}', requestId: 'req-3'
    })
    expect(p.region).toBe('{"default":"global"}')
    expect(buildUploadPayload({
      channelType: 'anthropic', label: '', mode: 'single', key: 'sk-a', requestId: 'req-4'
    }).region).toBeUndefined()
  })

  it('buildUploadPayload：proxy 可选——空白丢弃，合法值 trim 上送', () => {
    const withProxy = buildUploadPayload({
      channelType: 'anthropic', label: '', mode: 'single', key: 'sk-a',
      proxy: ' socks5://10.0.0.1:1080 ', requestId: 'req-5'
    })
    expect(withProxy.proxy).toBe('socks5://10.0.0.1:1080')
    // 空白 = 不带代理（站点默认直连），键从载荷里消失
    expect(buildUploadPayload({
      channelType: 'anthropic', label: '', mode: 'single', key: 'sk-b',
      proxy: '   ', requestId: 'req-6'
    }).proxy).toBeUndefined()
  })
})
