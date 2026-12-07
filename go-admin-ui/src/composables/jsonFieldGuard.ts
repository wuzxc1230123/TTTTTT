/**
 * JSON 字段的保存闸门：表单提交前逐个过一遍 JSON 编辑框的值，谁不合法就
 * 拦下保存、把页面带到它面前、说清楚原因。
 *
 * 为什么需要这道闸：编辑器是「所见即所存」的——用户敲坏的 JSON 原样留在
 * 表单里（不会悄悄换回上一次的合法值），所以拦的动作必须在保存这一步做，
 * 而且前后端同口径（后端 validateExtra / ParseExtra 也只认 JSON 对象）。
 */
import { nextTick } from 'vue'
import { ElMessage } from 'element-plus'

import { i18n } from '@/lang'
import { checkJsonField, type JsonFieldIssue } from '@/constants/jsonField'

/** 校验没过的原因 → 文案键（编辑器的提示条与这里的 toast 共用一套说法）。 */
export const JSON_ISSUE_KEYS: Record<JsonFieldIssue, string> = {
  bad: 'nasub.editors.jsonBad',
  notObject: 'nasub.editors.notObject',
  notString: 'nasub.editors.notString'
}

export interface JsonFieldRef {
  /** 编辑器根节点上的 data-json-field；拦下后按它找到编辑器滚过去。 */
  field: string
  value: string
  /** 字段名（文案主语，已翻译）。 */
  name: string
  /** 文案里展示的示例对象。 */
  example: string
  /** 映射口径（值必须都是字符串）。 */
  mapping?: boolean
  /** 拦下后先把编辑器露出来：切 Tab、展开折叠面板…… */
  reveal?: () => unknown
}

export interface JsonFieldProblem {
  field: JsonFieldRef
  issue: JsonFieldIssue
}

const { t } = i18n.global

/** 逐个校验，返回第一个不合法的；都合法 = null。 */
export function firstJsonProblem(fields: readonly JsonFieldRef[]): JsonFieldProblem | null {
  for (const field of fields) {
    const check = checkJsonField(field.value, { stringValues: field.mapping })
    if (!check.ok) return { field, issue: check.issue }
  }
  return null
}

/** 期望形态那句话：{name}必须是如下所示的 JSON 对象 {example}。请在保存前修复 JSON。 */
export function jsonGuardrailText(field: Pick<JsonFieldRef, 'name' | 'example'>): string {
  return `${t('nasub.editors.guardrailHead', { name: field.name })} ${field.example}${t('nasub.editors.guardrailTail')}`
}

/** 页面上正在显示的那个编辑器（同名编辑器可能随多个弹窗存在，只认露出来的）。 */
function visibleEditor(field: string): HTMLElement | null {
  const found = [...document.querySelectorAll<HTMLElement>(`[data-json-field="${field}"]`)]
  return found.find(el => el.offsetParent !== null && el.getClientRects().length > 0) ?? null
}

/**
 * 保存前的闸门。返回 true = 放行；false = 已拦下（露出了问题字段、滚过去
 * 闪了一下、弹出原因）。
 */
export async function guardJsonFields(fields: readonly JsonFieldRef[]): Promise<boolean> {
  const problem = firstJsonProblem(fields)
  if (!problem) return true
  await problem.field.reveal?.()
  // 等视图响应（Tab 切换、折叠展开）再去量位置，否则滚的是旧布局
  await nextTick()
  const el = visibleEditor(problem.field.field)
  el?.scrollIntoView({ block: 'center', behavior: 'smooth' })
  if (el) {
    el.classList.remove('is-json-flash')
    // 重新触发动画：先摘掉类、强制的下一次布局后再挂回去
    void el.offsetWidth
    el.classList.add('is-json-flash')
  }
  // toast 说「应该长什么样」；具体哪里不对（哪一行重复、哪一格不是 JSON）
  // 写在编辑器自己的提示条里——页面已经滚到那儿了
  ElMessage.error(jsonGuardrailText(problem.field))
  return false
}
