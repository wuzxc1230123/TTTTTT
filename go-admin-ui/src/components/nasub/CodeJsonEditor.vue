<template>
  <div
    class="code-json cje"
    :class="{ 'is-invalid': invalid }"
    :data-json-field="field || undefined"
  >
    <!-- 工具栏：左 = 模式切换；右 = 批量添加 / 一键示例 / 清空 -->
    <div class="cje__bar">
      <div class="cje__mode" role="group" :aria-label="$t('nasub.editors.modeLabel')">
        <button
          v-for="opt in MODES"
          :key="opt.value"
          type="button"
          class="cje__mode-btn"
          :class="{ 'is-active': mode === opt.value }"
          :aria-pressed="mode === opt.value"
          :disabled="disabled || (opt.value === 'visual' && visualBlocked)"
          @click="switchMode(opt.value)"
        >
          <component :is="opt.icon" class="cje__mode-icon" />
          {{ opt.label }}
        </button>
      </div>
      <div class="cje__actions">
        <el-button v-if="canBatch" size="small" class="cje__batch" :disabled="disabled" @click="batchOpen = true">
          <el-icon><Operation /></el-icon>{{ $t('nasub.editors.batchAdd') }}
        </el-button>
        <el-button
          v-for="tpl in templates"
          :key="tpl.label"
          link
          type="primary"
          size="small"
          :disabled="disabled"
          @click="fill(tpl.value)"
        >{{ tpl.label }}</el-button>
        <el-button link size="small" class="cje__clear" :disabled="disabled || !modelValue" @click="clear">
          {{ $t('nasub.editors.clear') }}
        </el-button>
      </div>
    </div>

    <!-- 具体原因（只在无效时出现）：代码态 = 这段文本哪里不对；可视化 = 哪一行有问题 -->
    <el-alert v-if="reason" class="cje__alert" type="error" :closable="false" show-icon :title="reason" />

    <!-- 可视化：一行一条，键留空的行是半截输入、不落库 -->
    <template v-if="mode === 'visual'">
      <div v-if="showFilter" class="cje__filter">
        <el-input v-model="filter" clearable size="small" :placeholder="$t('nasub.editors.filterPh')">
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>
        <span v-if="filter.trim()" class="cje__filter-count">{{ shownText }}</span>
      </div>

      <div v-if="tableRows.length > 0" class="kv-table cje__grid">
        <div v-if="!filter.trim() || visibleRows.length" class="cje__head">
          <span>{{ keyLabel }}</span>
          <span class="cje__arrow" />
          <span>{{ valueLabel }}</span>
          <span class="cje__op" />
        </div>
        <template v-for="item in visibleRows" :key="item.row.id">
          <div class="cje__cell">
            <JsonComboCell
              :ref="setKeyCell(item.row.id)"
              v-model="item.row.key"
              class="kv-key"
              :options="keyOptions"
              :placeholder="keyPh"
              :aria-label="keyLabel"
              :error="dupSet.has(keyOf(item.row))"
              :disabled="disabled"
              @update:model-value="syncRows"
            />
          </div>
          <span class="cje__arrow" aria-hidden="true"><el-icon><Right /></el-icon></span>
          <div class="cje__cell">
            <JsonComboCell
              v-model="item.row.value"
              class="kv-value"
              :options="valueOptions"
              :placeholder="valuePh"
              :aria-label="valueLabel"
              :error="state.badValues.includes(item.index + 1) || nonStringRows.includes(item.index + 1)"
              :disabled="disabled"
              @update:model-value="syncRows"
              @enter="addRowBelow(item.index)"
            />
          </div>
          <el-tooltip :content="$t('common.delete')" placement="top" :show-after="200">
            <el-button class="kv-del" text :disabled="disabled" :aria-label="$t('common.delete')" @click="removeRow(item.index)">
              <el-icon><Delete /></el-icon>
            </el-button>
          </el-tooltip>
        </template>
        <p v-if="filter.trim() && !visibleRows.length" class="cje__no-match">{{ $t('nasub.editors.noMatch') }}</p>
      </div>
      <div v-else class="cje__empty">
        <el-icon class="cje__empty-icon"><DocumentAdd /></el-icon>
        <span>{{ $t('nasub.editors.emptyVisual', { action: addLabel }) }}</span>
      </div>

      <button type="button" class="kv-add cje__add" :disabled="disabled" @click="addRowBelow()">
        <el-icon><Plus /></el-icon>{{ addLabel }}
      </button>

      <p v-if="hasTyped" class="cje__note">{{ $t('nasub.editors.typedHint') }}</p>
      <p v-if="state.drafts.length" class="cje__note is-warn">
        <el-icon><Warning /></el-icon>
        {{ $t('nasub.editors.draftRows', { n: state.drafts.length, rows: state.drafts.join(', ') }) }}
      </p>
    </template>

    <!-- 代码：语法着色 + 行号 + 格式化/复制 -->
    <JsonCodeArea
      v-else
      ref="codeRef"
      class="code-area"
      :model-value="modelValue"
      :lines="rows"
      :placeholder="placeholder"
      :invalid="invalid"
      :disabled="disabled"
      @update:model-value="onCodeInput"
    />

    <!-- 期望形态 + 处置：只要当前值不合法就常驻，保存前一直看得见 -->
    <el-alert v-if="invalid" class="cje__alert cje__alert--guard" type="error" :closable="false" show-icon>
      <template #title>
        <span class="code-error">{{ $t('nasub.editors.guardrailHead', { name }) }}</span>
        <code class="cje__example">{{ example }}</code>
        <span class="code-error">{{ $t('nasub.editors.guardrailTail') }}</span>
      </template>
    </el-alert>

    <JsonBatchDialog
      v-model:visible="batchOpen"
      :candidates="keyOptions"
      :current="mappingText"
      :name="name"
      @apply="fill"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Delete, DocumentAdd, Operation, Plus, Right, Search, Warning } from '@element-plus/icons-vue'

import JsonCodeArea from './JsonCodeArea.vue'
import JsonComboCell from './JsonComboCell.vue'
import JsonBatchDialog from './JsonBatchDialog.vue'
import { IconBraces, IconTable } from './jsonIcons'
import {
  checkJsonField, evaluateRows, parseJsonField, rowsFromObject, sameJsonField, textFromRows,
  type JsonRow
} from '@/constants/jsonField'
import { JSON_ISSUE_KEYS } from '@/composables/jsonFieldGuard'

/**
 * JSON 对象字段的双模式编辑器（对齐 new-api 的「模型映射」模块）：可视化
 * 键值行 ↔ JSON 代码。默认可视化；值不是合法的 JSON 对象时落在代码态。
 *
 * 值只有一个来源——父级的 modelValue，两种模式改的都是它：
 *   · 可视化：每次改动都把整张表折成 JSON 回传（缩进 2 格，给人读）。
 *   · 代码：输入框里是什么就回传什么，**包括没写完的、写坏的**。
 * 表单里存的永远是用户眼前的那一份，不会出现「框里是坏的、存的是上一次
 * 合法值」。坏值靠保存前的校验拦（jsonField.checkJsonField，前后端同口径），
 * 本组件只负责把哪里不对、应该长什么样说清楚。
 *
 * 可视化表里有两样东西 JSON 对象表达不了：重复的键、没写完的 typed 值。
 * 这两种情况回传一段必然非法的占位串（jsonField.invalidDraft）——同样被
 * 保存前的校验拦下，而不是悄悄丢行或悄悄把数字变成字符串。
 */
const props = withDefaults(defineProps<{
  modelValue: string
  /** 字段名（报错文案的主语，如「模型映射」）。 */
  name?: string
  /** 报错提示里展示的示例对象。 */
  example?: string
  /**
   * 映射口径（请求名 → 上游名）：值必须是字符串，列头/占位/提示换成映射
   * 的说法；给了键候选时出现「批量添加」。
   */
  mapping?: boolean
  keyLabel?: string
  valueLabel?: string
  keyPlaceholder?: string
  valuePlaceholder?: string
  /** 键 / 值的候选（可视化行的组合框建议）。 */
  keyOptions?: string[]
  valueOptions?: string[]
  /** 工具栏的一键示例。 */
  templates?: { label: string; value: string }[]
  /** 代码态最少显示的行数。 */
  rows?: number
  placeholder?: string
  disabled?: boolean
  /** 宿主表单定位用：保存被拦时按它把页面滚到这个编辑器。 */
  field?: string
}>(), {
  name: '',
  example: '{"key":"value"}',
  mapping: false,
  keyLabel: '',
  valueLabel: '',
  keyPlaceholder: '',
  valuePlaceholder: '',
  keyOptions: () => [],
  valueOptions: () => [],
  templates: () => [],
  rows: 6,
  placeholder: '',
  disabled: false,
  field: ''
})

const emit = defineEmits<{ 'update:modelValue': [value: string] }>()

const { t } = useI18n()

const spec = computed(() => ({ stringValues: props.mapping }))

// ── 文案：映射与通用键值两套说法 ──────────────────────────────────
const MODES = computed(() => [
  { value: 'visual' as const, label: t('nasub.editors.visual'), icon: IconTable },
  { value: 'code' as const, label: t('nasub.editors.code'), icon: IconBraces }
])
const name = computed(() => props.name || t('nasub.editors.unnamed'))
const keyLabel = computed(() => props.keyLabel || t(props.mapping ? 'nasub.editors.sourceName' : 'nasub.editors.keyCol'))
const valueLabel = computed(() => props.valueLabel || t(props.mapping ? 'nasub.editors.targetName' : 'nasub.editors.valueCol'))
const keyPh = computed(() => props.keyPlaceholder || t('nasub.editors.keyPh'))
const valuePh = computed(() => props.valuePlaceholder || t('nasub.editors.valuePh'))
const addLabel = computed(() => t(props.mapping ? 'nasub.editors.addMapping' : 'nasub.editors.addRow'))
const canBatch = computed(() => props.mapping && !props.disabled && props.keyOptions.length > 0)

// ── 可视化键值行 ──────────────────────────────────────────────────
type Row = JsonRow & { id: number }
let seq = 0
const tableRows = ref<Row[]>([])

/** JSON 对象 → 行。调用方保证 obj 来自 parseJsonField 的 value。 */
function loadRows(obj: Record<string, unknown>) {
  tableRows.value = rowsFromObject(obj).map(row => ({ ...row, id: ++seq }))
}

const state = computed(() => evaluateRows(tableRows.value))
const dupSet = computed(() => new Set(state.value.duplicates))
const hasTyped = computed(() => tableRows.value.some(row => row.typed))
const keyOf = (row: JsonRow) => row.key.trim()

/** 键值行 → JSON 回传：表里当下的样子就是表单里的值。 */
function syncRows() {
  const text = textFromRows(tableRows.value)
  lastEmitted = text
  emit('update:modelValue', text)
}

/** 最近一次对外回传的串：回环阀（自己回传再绕回来的那次 prop 变化不重算）。 */
let lastEmitted = props.modelValue

function addRowBelow(index?: number) {
  const row: Row = { id: ++seq, key: '', value: '', typed: false }
  if (index === undefined) tableRows.value.push(row)
  else tableRows.value.splice(index + 1, 0, row)
  // 新行的键格接管焦点：回车加行后可以直接接着打字
  void nextTick(() => keyCells.get(row.id)?.focus())
}

function removeRow(index: number) {
  tableRows.value.splice(index, 1)
  syncRows()
}

// 每行键格的句柄（加行后把焦点交给新行用）；函数 ref 在卸载时回传 null
const keyCells = new Map<number, { focus: () => void }>()
const setKeyCell = (id: number) => (el: unknown) => {
  const cell = el as { focus: () => void } | null
  if (cell) keyCells.set(id, cell)
  else keyCells.delete(id)
}

// ── 行多了先筛后找 ────────────────────────────────────────────────
const FILTER_FROM = 6
const filter = ref('')
const showFilter = computed(() => tableRows.value.length >= FILTER_FROM)
const visibleRows = computed(() => {
  const keyword = filter.value.trim().toLowerCase()
  const all = tableRows.value.map((row, index) => ({ row, index }))
  return keyword ? all.filter(({ row }) => row.key.toLowerCase().includes(keyword) || row.value.toLowerCase().includes(keyword)) : all
})
const shownText = computed(() => t('nasub.editors.shownOf', { shown: visibleRows.value.length, total: tableRows.value.length }))

// ── 模式 ──────────────────────────────────────────────────────────
// 初始模式：空值或合法的 JSON 对象 = 可视化；其余 = 代码（错误就地显示）
const initial = parseJsonField(props.modelValue)
const mode = ref<'visual' | 'code'>(initial.ok ? 'visual' : 'code')
if (initial.ok) loadRows(initial.value)
/** 用户是否自己切过模式（区分「选了 JSON」与「被坏值带进代码态」）。 */
let chosen = false
const codeRef = ref<{ focus: () => void }>()

function switchMode(next: 'visual' | 'code') {
  if (props.disabled || next === mode.value) return
  chosen = true
  if (next === 'code') {
    // 切到代码态给的是一份给人读的 JSON：缩进 2 格、一行一个键。表里有 JSON
    // 对象表达不了的东西（重复键 / 没写完的 typed 值）时同样折成这一份（同键
    // 取后者、坏值按字面）——用户在代码里看到的就是折出来的结果
    const st = state.value
    const messy = st.duplicates.length > 0 || st.badValues.length > 0
    const text = Object.keys(st.obj).length > 0 ? JSON.stringify(st.obj, null, 2) : ''
    if (messy || text !== props.modelValue) {
      lastEmitted = text
      emit('update:modelValue', text)
    }
    mode.value = 'code'
    void nextTick(() => codeRef.value?.focus())
    return
  }
  // 坏 JSON 拦在代码态修：可视化行表达不了半截输入，报错已就地显示
  const parsed = parseJsonField(props.modelValue)
  if (!parsed.ok) return
  loadRows(parsed.value)
  filter.value = ''
  mode.value = 'visual'
}

/**
 * 一份文本落成可视化行。不是合法的 JSON 对象就退到代码态就地显示；可视化
 * 态下与眼前的表等价的（只差空白）不重建，免打断输入。
 */
function adopt(value: string) {
  const parsed = parseJsonField(value)
  if (!parsed.ok) {
    mode.value = 'code'
    return
  }
  if (mode.value === 'visual' && sameJsonField(value, textFromRows(tableRows.value))) return
  loadRows(parsed.value)
  filter.value = ''
  mode.value = 'visual'
}

/** 代码态输入：原样回传，合法与否交给提示条与保存前校验。 */
function onCodeInput(value: string) {
  lastEmitted = value
  emit('update:modelValue', value)
}

// 外部带入（表单重置 / 回填）。用户自己点了 JSON 的，换来有内容的值就留在
// 代码态看文本；空值在代码态只是一只空框，回到可视化的空状态（那里写着从哪
// 开始）。不是自己选的代码态同理——否则下一条没配映射的记录会顶着空代码框打开
watch(() => props.modelValue, value => {
  if (value === lastEmitted) return
  lastEmitted = value
  if (mode.value === 'code' && chosen && value.trim()) return
  adopt(value)
})

// ── 校验提示 ──────────────────────────────────────────────────────
/** 映射口径下值必须是字符串：行里的 typed 值（数字/布尔/对象）在可视化态
 *  看着像文本，存下来却不是字符串——按坏值标出来，别等到保存才说。 */
const nonStringRows = computed(() => (props.mapping
  ? tableRows.value.map((row, i) => (row.typed ? i + 1 : 0)).filter(Boolean)
  : []))

/** 当前值不合法：代码态看文本，可视化看表。 */
const invalid = computed(() => (mode.value === 'code'
  ? !checkJsonField(props.modelValue, spec.value).ok
  : state.value.duplicates.length > 0 || state.value.badValues.length > 0 || nonStringRows.value.length > 0))

/** 代码态的文本不是 JSON 对象（半截、写坏、是数组）时，「可视化」点不了：
 * 行表表达不了它，先在代码里修好——按钮置灰，原因写在下面的提示条里。 */
const visualBlocked = computed(() => mode.value === 'code' && !parseJsonField(props.modelValue).ok)

const reason = computed(() => {
  if (mode.value === 'code') {
    const check = checkJsonField(props.modelValue, spec.value)
    return check.ok ? '' : t(JSON_ISSUE_KEYS[check.issue], { name: name.value })
  }
  const st = state.value
  if (st.duplicates.length) {
    return t(props.mapping ? 'nasub.editors.dupSources' : 'nasub.editors.dupKeys', { keys: st.duplicates.join(', ') })
  }
  if (st.badValues.length) {
    const first = tableRows.value[st.badValues[0]! - 1]
    return t('nasub.editors.badValue', { n: st.badValues[0], text: first ? first.value : '' })
  }
  if (nonStringRows.value.length) return t(JSON_ISSUE_KEYS.notString, { name: name.value })
  return ''
})

// ── 工具栏动作 ────────────────────────────────────────────────────
/** 一键填入：两模式皆可（用户选了代码态就留在那里看文本，坏串退回代码态展示）。 */
function fill(value: string) {
  if (props.disabled) return
  const text = value.trim()
  lastEmitted = text
  emit('update:modelValue', text)
  if (mode.value === 'code' && chosen) return
  adopt(text)
}

function clear() {
  lastEmitted = ''
  tableRows.value = []
  emit('update:modelValue', '')
}

// ── 批量添加 ──────────────────────────────────────────────────────
const batchOpen = ref(false)
/** 并进去的那一份：表不合法（占位串）时按空处理，从零并。 */
const mappingText = computed(() => (invalid.value ? '' : props.modelValue))
</script>

<style lang="scss" scoped>
.code-error { color: var(--el-color-danger); }

/* 字段卡片：两种模式共用一个外框，切换时容器不跳 */
.cje {
  width: 100%;
  padding: 12px 14px 14px;
  border: 1px solid var(--ga-border-light);
  border-radius: var(--ga-radius-lg);
  background: var(--el-bg-color);
  transition: border-color 0.15s ease, box-shadow 0.15s ease;

  &.is-invalid {
    border-color: var(--el-color-danger-light-5);
  }
}

.cje__bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 12px;
  margin-bottom: 12px;
}

/* 分段切换（new-api 同款）：灰底轨道 + 白色滑块 */
.cje__mode {
  display: inline-flex;
  gap: 2px;
  padding: 3px;
  border-radius: 10px;
  background: var(--ga-bg-subtle);
  border: 1px solid var(--ga-border-light);
}

.cje__mode-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 26px;
  padding: 0 12px;
  color: var(--ga-text-2);
  font-size: 12.5px;
  font-weight: 500;
  line-height: 1;
  cursor: pointer;
  background: none;
  border: 0;
  border-radius: 7px;
  transition: background-color 0.15s ease, color 0.15s ease, box-shadow 0.15s ease;

  &:hover:not(.is-active):not(:disabled) { color: var(--ga-text-1); }

  &.is-active {
    color: var(--ga-text-1);
    background: var(--el-bg-color);
    box-shadow: 0 1px 2px rgba(16, 24, 40, 0.08), 0 0 0 1px rgba(16, 24, 40, 0.03);
  }

  &:disabled { cursor: not-allowed; opacity: 0.6; }
}

.cje__mode-icon {
  width: 14px;
  height: 14px;
  color: var(--ga-text-2);
}

.cje__mode-btn.is-active .cje__mode-icon { color: var(--ga-brand); }

.cje__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px;

  :deep(.el-button + .el-button) { margin-left: 0; }
}

.cje__batch {
  font-weight: 500;

  .el-icon { margin-right: 4px; }
}

.cje__clear {
  color: var(--ga-text-2);

  &:hover:not(:disabled) { color: var(--el-color-danger); }
}

.cje__alert {
  margin-bottom: 12px;
}

.cje__alert--guard {
  margin: 12px 0 0;
}

.cje__example {
  margin: 0 4px;
  padding: 2px 6px;
  color: inherit;
  font-family: var(--ga-font-mono);
  font-size: 12px;
  background: rgba(255, 255, 255, 0.55);
  border-radius: 5px;
  word-break: break-all;
}

.cje__note {
  display: flex;
  align-items: flex-start;
  gap: 5px;
  margin: 10px 0 0;
  color: var(--ga-text-3);
  font-size: 12.5px;
  line-height: 1.6;

  .el-icon {
    flex: none;
    margin-top: 2px;
  }

  &.is-warn { color: var(--el-color-warning-dark-2, var(--el-color-warning)); }
}

/* 行多了先筛后找 */
.cje__filter {
  display: flex;
  align-items: center;
  gap: 10px;
  max-width: 360px;
  margin-bottom: 10px;
}

.cje__filter-count {
  flex: none;
  color: var(--ga-text-3);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

/* 表格：键 | 箭头 | 值 | 删除 */
.cje__grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 22px minmax(0, 1fr) 34px;
  gap: 8px;
  align-items: center;
}

.cje__head {
  display: contents;

  > span {
    padding-bottom: 2px;
    color: var(--ga-text-2);
    font-size: 12.5px;
    font-weight: 500;
  }
}

.cje__cell { min-width: 0; }

.cje__arrow {
  display: inline-flex;
  justify-content: center;
  color: var(--ga-text-3);
  font-size: 12px;
}

/* 空表：虚线框里一句话，说清楚点哪里开始 */
.cje__empty {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  min-height: 88px;
  color: var(--ga-text-3);
  font-size: 13px;
  border: 1px dashed var(--ga-border);
  border-radius: var(--ga-radius);
}

.cje__empty-icon { font-size: 16px; }

.cje__no-match {
  grid-column: 1 / -1;
  padding: 12px 0;
  margin: 0;
  color: var(--ga-text-3);
  font-size: 13px;
  text-align: center;
}

/* 加行：通栏虚线按钮 */
.cje__add {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  width: 100%;
  height: 34px;
  margin-top: 8px;
  color: var(--ga-text-2);
  font-size: 13px;
  cursor: pointer;
  background: none;
  border: 1px dashed var(--ga-border);
  border-radius: var(--ga-radius);
  transition: border-color 0.15s ease, color 0.15s ease, background-color 0.15s ease;

  &:hover:not(:disabled) {
    color: var(--ga-brand);
    background: var(--el-color-primary-light-9);
    border-color: var(--el-color-primary-light-5);
  }

  &:disabled { cursor: not-allowed; opacity: 0.6; }
}

.kv-table { width: 100%; }

.kv-del {
  justify-content: center;
  width: 32px;
  height: 32px;
  margin: 0;
  color: var(--ga-text-3);

  &:hover:not(:disabled) {
    color: var(--el-color-danger);
    background: var(--el-color-danger-light-9);
  }
}
</style>
