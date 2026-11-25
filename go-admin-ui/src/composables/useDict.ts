import { computed } from 'vue'
import type { ComputedRef } from 'vue'
import { translateDictLabel } from '@/lang/backend'
import type { DictOption } from '@/types/api'

/**
 * The option lists that used to live in the sys_dict_data table.
 *
 * The dictionary admin module is gone and the tables were dropped, but a few
 * surviving pages still render status/visibility selects and columns. Those
 * values ('1'/'2' codes) are stored on rows in the database, so the lists stay
 * -- frozen here as constants, exactly what the seed data held.
 *
 *   const { sys_normal_disable, sys_show_hide } = useDict('sys_normal_disable', 'sys_show_hide')
 *
 * Labels still go through translateDictLabel, which maps them per language the
 * same way it did when the rows came from the API.
 */
const DICTIONARIES: Record<string, DictOption[]> = {
  // seed values: '2' 正常 / '1' 停用
  sys_normal_disable: [
    { label: '正常', value: '2' },
    { label: '停用', value: '1' }
  ],
  // seed values: '0' 显示 / '1' 隐藏
  sys_show_hide: [
    { label: '显示', value: '0' },
    { label: '隐藏', value: '1' }
  ]
}

export function useDict<T extends string>(...types: T[]): Record<T, ComputedRef<DictOption[]>> {
  const result = {} as Record<T, ComputedRef<DictOption[]>>

  for (const type of types) {
    // Computed, not a static array: the labels are Chinese constants, and
    // translating in a computed re-runs on the locale so a page already on
    // screen switches languages without remount.
    result[type] = computed(() =>
      (DICTIONARIES[type] ?? []).map(option => ({
        ...option,
        label: translateDictLabel(type, option.value, option.label)
      }))
    )
  }

  return result
}

/**
 * Look up the label for a value.
 *
 * NOT interchangeable with utils/costum.js's selectDictLabel, which the
 * unmigrated Options-API pages still use: that one compares strictly after
 * stringifying and falls back to an empty string. This compares loosely -- the
 * option values are strings while several tables store the same field as a
 * number -- and falls back to the raw value, so an unmapped code shows as
 * itself instead of vanishing from the column.
 */
export function dictLabel(options: DictOption[], value: unknown): string {
  if (value === undefined || value === null) return ''
  // eslint-disable-next-line eqeqeq
  const hit = options.find(option => option.value == value)
  return hit ? hit.label : String(value)
}
