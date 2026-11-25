import { useDict, dictLabel } from '@/composables/useDict'

/**
 * The lists are frozen constants now, so what is left to test is the shape the
 * pages consume -- a ref per requested type, holding the seed's exact
 * value/label pairs -- and the label lookup those columns render through.
 */
describe('useDict', () => {
  it('returns the seed options for each requested type', () => {
    const { sys_normal_disable, sys_show_hide } = useDict('sys_normal_disable', 'sys_show_hide')

    expect(sys_normal_disable.value).toEqual([
      { label: '正常', value: '2' },
      { label: '停用', value: '1' }
    ])
    expect(sys_show_hide.value).toEqual([
      { label: '显示', value: '0' },
      { label: '隐藏', value: '1' }
    ])
  })

  it('serves an unknown type as an empty list rather than throwing', () => {
    const { sys_user_sex } = useDict('sys_user_sex')
    expect(sys_user_sex.value).toEqual([])
  })
})

describe('dictLabel', () => {
  const statuses = [
    { label: '正常', value: '2' },
    { label: '停用', value: '1' }
  ]

  it('maps a value to its label', () => {
    expect(dictLabel(statuses, '2')).toBe('正常')
  })

  // The option values are strings while several tables store the same field
  // as a number, so the comparison is deliberately loose.
  it('matches a number against a string value', () => {
    expect(dictLabel(statuses, 1)).toBe('停用')
  })

  it('falls back to the raw value when nothing matches', () => {
    expect(dictLabel(statuses, '9')).toBe('9')
  })

  it('renders nothing for a missing value', () => {
    expect(dictLabel(statuses, undefined)).toBe('')
    expect(dictLabel(statuses, null)).toBe('')
  })
})
