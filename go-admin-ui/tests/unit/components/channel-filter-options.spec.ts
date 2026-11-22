import { describe, it, expect } from 'vitest'
import { templateOptionsOf, poolOptionsOf, templateKeptAfterPoolChange } from '@/components/nasub/channel-filter-options'
import type { ChannelTypeView } from '@/api/nasub'

/** 每条模板一个号池；同一模板可能因多渠道类型在 types 里出现两行。 */
const type = (template_id: number, template_name: string, pool_id: number): ChannelTypeView =>
  ({ type: 1, template_id, template_name, models: '', pool_id, group: '' })

const types: ChannelTypeView[] = [
  type(1, 'GLM-5.3-标准', 10),
  type(2, 'sub2api-Claude', 20),
  type(2, 'sub2api-Claude', 20), // 同模板多渠道类型的重复行
  type(3, 'GLM-4-极速', 10)
]

const pools = [
  { id: 10, name: 'newapi-GLM池' },
  { id: 20, name: 'sub2api-池' },
  { id: 30, name: '空池' }
]

describe('templateOptionsOf（号池 → 模板收窄）', () => {
  it('去重列出全部启用模板', () => {
    expect(templateOptionsOf(types)).toEqual([
      { id: 1, name: 'GLM-5.3-标准' },
      { id: 2, name: 'sub2api-Claude' },
      { id: 3, name: 'GLM-4-极速' }
    ])
  })

  it('选了号池只留该池的模板', () => {
    expect(templateOptionsOf(types, 10)).toEqual([
      { id: 1, name: 'GLM-5.3-标准' },
      { id: 3, name: 'GLM-4-极速' }
    ])
    expect(templateOptionsOf(types, 20)).toEqual([{ id: 2, name: 'sub2api-Claude' }])
  })

  it('号池没有启用模板时为空', () => {
    expect(templateOptionsOf(types, 30)).toEqual([])
  })
})

describe('poolOptionsOf（模板 → 号池收窄）', () => {
  it('未选模板时是全部号池', () => {
    expect(poolOptionsOf(pools, types, undefined)).toEqual(pools)
  })

  it('选了模板只剩它所在的号池', () => {
    expect(poolOptionsOf(pools, types, 2)).toEqual([{ id: 20, name: 'sub2api-池' }])
  })

  it('模板已不在启用列表（停用）时退回全部号池', () => {
    expect(poolOptionsOf(pools, types, 99)).toEqual(pools)
  })
})

describe('templateKeptAfterPoolChange（换号池后模板去留）', () => {
  it('模板属于新号池：保留', () => {
    expect(templateKeptAfterPoolChange(types, 1, 10)).toBe(true)
  })

  it('模板不属于新号池：清掉', () => {
    expect(templateKeptAfterPoolChange(types, 2, 10)).toBe(false)
  })

  it('清空号池：模板单独筛选仍有效，保留', () => {
    expect(templateKeptAfterPoolChange(types, 2, undefined)).toBe(true)
  })

  it('未选模板：无事可清', () => {
    expect(templateKeptAfterPoolChange(types, undefined, 10)).toBe(true)
  })

  it('模板已停用（不在启用列表）：清掉', () => {
    expect(templateKeptAfterPoolChange(types, 99, 10)).toBe(false)
  })
})
