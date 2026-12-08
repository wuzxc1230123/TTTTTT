<template>
  <div
    class="jca"
    :class="{ 'is-invalid': invalid, 'is-composing': composing }"
    :style="{ '--jca-lines': lines }"
  >
    <div class="jca__bar">
      <span class="jca__lang">
        <IconBraces />
        <span>JSON</span>
        <span class="jca__cursor">{{ cursor.line }}:{{ cursor.column }}</span>
      </span>
      <span class="jca__tools">
        <span v-if="modelValue.trim()" class="jca__status" :class="invalid ? 'is-bad' : 'is-ok'">
          <el-icon><CircleClose v-if="invalid" /><CircleCheck v-else /></el-icon>
          {{ $t(invalid ? 'nasub.editors.invalid' : 'nasub.editors.valid') }}
        </span>
        <button
          type="button"
          class="jca__btn"
          :disabled="disabled || !modelValue.trim()"
          @click="copy"
        >
          <el-icon><CopyDocument /></el-icon>{{ $t('nasub.editors.copy') }}
        </button>
        <button
          type="button"
          class="jca__btn"
          :disabled="disabled || invalid || !modelValue.trim()"
          :title="invalid ? $t('nasub.editors.formatBlocked') : undefined"
          @click="format"
        >
          <el-icon><MagicStick /></el-icon>{{ $t('nasub.editors.format') }}
        </button>
      </span>
    </div>
    <div class="jca__body">
      <pre class="jca__gutter" aria-hidden="true">{{ gutterText }}</pre>
      <div class="jca__scroll">
        <!-- 高亮层：与下面的输入框同字体同行高叠放，输入框文字透明、只留光标 -->
        <pre class="jca__hl" aria-hidden="true" v-html="highlighted" />
        <textarea
          ref="area"
          class="jca__input"
          :value="modelValue"
          :placeholder="placeholder"
          :disabled="disabled"
          :aria-label="$t('nasub.editors.code')"
          :aria-invalid="invalid || undefined"
          spellcheck="false"
          wrap="off"
          autocapitalize="off"
          autocomplete="off"
          @input="onInput"
          @scroll="syncScroll"
          @keydown="onKeydown"
          @click="syncCursor"
          @keyup="syncCursor"
          @select="syncCursor"
          @compositionstart="composing = true"
          @compositionend="composing = false"
        />
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { CircleCheck, CircleClose, CopyDocument, MagicStick } from '@element-plus/icons-vue'

import { highlightJson } from '@/utils/jsonHighlight'
import { applyCodeKey } from '@/utils/jsonCodeEdit'
import { i18n } from '@/lang'
import { IconBraces } from './jsonIcons'

/**
 * JSON 代码框：等宽字体 + 语法着色 + 行号，顶栏带光标位置、合法性状态、
 * 复制与格式化。键入体验对齐代码编辑器——Tab 缩进不跳焦点、回车自动带
 * 上当前行的缩进、括号与引号成对补齐。
 *
 * 着色是「压在输入框下面的一层」：输入框文字透明、只画光标，用户看到的
 * 是高亮层；两层同字体同行高，滚动时高亮层与行号跟着输入框走。输入法组
 * 字期间（中文字符串）临时还原输入框文字并藏起高亮层——组字中的拼音是
 * 浏览器直接画在输入框上的，透明文字会让它看不见。
 *
 * 只负责「看起来像个代码编辑器」：值是否合法由调用方（CodeJsonEditor）
 * 判定后经 invalid 传进来，只影响描边与状态灯。非法文本照样原样回传——
 * 表单里存的就是用户看到的，保存前由表单校验拦下。
 */
const props = withDefaults(defineProps<{
  modelValue: string
  placeholder?: string
  /** 最少显示的行数；内容更长时框内滚动，可拖右下角加高。 */
  lines?: number
  /** 当前值不是合法的 JSON 对象。 */
  invalid?: boolean
  disabled?: boolean
}>(), { placeholder: '', lines: 6, invalid: false, disabled: false })

const emit = defineEmits<{ 'update:modelValue': [value: string] }>()

const { t } = i18n.global

const area = ref<HTMLTextAreaElement>()
const hl = ref<HTMLElement>()
const gutter = ref<HTMLElement>()
const composing = ref(false)

// v-html 的内容只来自 highlightJson：它把用户文本里的 & < > 全部转义后才
// 包进 span，不可能带进标签或事件属性。
const highlighted = computed(() => highlightJson(props.modelValue))

/** 行号：内容行数与最少行数取大。 */
const gutterText = computed(() =>
  Array.from({ length: Math.max(props.lines, props.modelValue.split('\n').length) }, (_, i) => i + 1).join('\n'))

const cursor = ref({ line: 1, column: 1 })

function syncCursor() {
  const el = area.value
  if (!el) return
  const before = el.value.slice(0, el.selectionStart)
  const lines = before.split('\n')
  cursor.value = { line: lines.length, column: lines[lines.length - 1]!.length + 1 }
}

function syncScroll() {
  const el = area.value
  if (!el) return
  if (hl.value) {
    hl.value.scrollTop = el.scrollTop
    hl.value.scrollLeft = el.scrollLeft
  }
  if (gutter.value) gutter.value.scrollTop = el.scrollTop
}

/** 内容变化后高亮层可能错位（换行/删行/外部回填），对齐一次并刷新光标。 */
watch(() => props.modelValue, async() => {
  await nextTick()
  syncScroll()
  syncCursor()
})

function onInput(e: Event) {
  emit('update:modelValue', (e.target as HTMLTextAreaElement).value)
}

/** 接管一次按键：回传新文本，并在 DOM 更新后把光标放到编辑结果指定的位置。 */
function commit(value: string, start: number, end: number) {
  emit('update:modelValue', value)
  void nextTick(() => {
    const el = area.value
    if (!el) return
    el.setSelectionRange(start, end)
    syncCursor()
    syncScroll()
  })
}

function onKeydown(e: KeyboardEvent) {
  // 输入法组字中、带修饰键的组合键（Ctrl+V / Cmd+Z…）一律不接管
  if (props.disabled || composing.value || e.ctrlKey || e.metaKey || e.altKey) return
  const el = e.target as HTMLTextAreaElement
  const edit = applyCodeKey(el.value, el.selectionStart, el.selectionEnd, e.key, e.shiftKey)
  if (!edit) return
  e.preventDefault()
  commit(edit.value, edit.start, edit.end)
}

/** 格式化：缩进 2 格重排。非法 JSON 没有唯一的排法，所以按钮在非法时禁用。 */
function format() {
  const src = props.modelValue.trim()
  if (!src) return
  try {
    commit(JSON.stringify(JSON.parse(src), null, 2), 0, 0)
  } catch {
    // 点下去的瞬间值刚被改坏：什么都不做，状态灯随即变红
  }
}

async function copy() {
  try {
    await navigator.clipboard.writeText(props.modelValue)
    ElMessage.success(t('nasub.editors.copied'))
  } catch {
    // 剪贴板被拒（非 https、权限被关）：说出来，不然按钮像卡住了
    ElMessage.error(t('nasub.editors.copyFailed'))
  }
}

/** 光标落到代码框末尾（父级切到代码态时用）。 */
function focus() {
  const el = area.value
  if (!el) return
  el.focus()
  el.setSelectionRange(el.value.length, el.value.length)
  syncCursor()
}

defineExpose({ focus })
</script>

<style lang="scss" scoped>
/*
 * 两层叠放，字体度量必须逐项一致：行高、字号、字距、内边距只要有一处不同，
 * 高亮就会和光标错位。所以字体相关的声明只写在 .jca 这一个地方，行号、
 * 高亮层、输入框三层都从它继承。
 */
.jca {
  --jca-font: var(--ga-font-mono);
  --jca-size: 12.5px;
  --jca-lh: 1.65;
  --jca-pad-y: 10px;
  --jca-pad-x: 12px;
  --jca-key: var(--el-color-primary);
  --jca-str: var(--ga-json-str);
  --jca-num: var(--ga-json-num);
  --jca-lit: var(--ga-json-lit);
  --jca-bad: var(--el-color-danger);

  overflow: hidden;
  border: 1px solid var(--el-border-color);
  border-radius: var(--ga-radius);
  background: var(--el-fill-color-blank);
  transition: border-color 0.15s ease, box-shadow 0.15s ease;

  &:focus-within {
    border-color: var(--el-color-primary);
    box-shadow: var(--ga-focus-ring);
  }

  &.is-invalid,
  &.is-invalid:focus-within {
    border-color: var(--el-color-danger);
    box-shadow: 0 0 0 3px var(--el-color-danger-light-8);
  }
}

/* 暗色下的着色：同一套语义，色相由 tokens.css 的 --ga-json-* 切换 */
:global(html.dark) .jca {
  --jca-str: var(--ga-json-str);
  --jca-num: var(--ga-json-num);
  --jca-lit: var(--ga-json-lit);
}

.jca__bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  height: 34px;
  padding: 0 8px 0 12px;
  border-bottom: 1px solid var(--el-border-color-lighter);
  background: var(--ga-bg-subtle);
}

.jca__lang {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  color: var(--ga-text-2);
  font-size: 12px;
  font-weight: 500;

  svg { width: 14px; height: 14px; }
}

.jca__cursor {
  color: var(--ga-text-3);
  font-family: var(--jca-font);
  font-weight: 400;
  font-variant-numeric: tabular-nums;
}

.jca__tools {
  display: inline-flex;
  flex-shrink: 0;
  align-items: center;
  gap: 4px;
}

.jca__status {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  margin-right: 6px;
  color: var(--ga-success);
  font-size: 12px;

  &.is-bad { color: var(--el-color-danger); }
}

.jca__btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 24px;
  padding: 0 8px;
  color: var(--ga-text-2);
  font-size: 12px;
  cursor: pointer;
  background: none;
  border: 0;
  border-radius: var(--ga-radius-sm);
  transition: background-color 0.15s ease, color 0.15s ease;

  &:hover:not(:disabled) {
    color: var(--ga-text-1);
    background: var(--ga-bg-hover);
  }

  &:disabled {
    color: var(--ga-text-disabled);
    cursor: not-allowed;
  }
}

.jca__body {
  display: flex;
  align-items: stretch;
}

.jca__gutter,
.jca__hl,
.jca__input {
  margin: 0;
  font-family: var(--jca-font);
  font-size: var(--jca-size);
  line-height: var(--jca-lh);
  letter-spacing: 0;
  tab-size: 2;
}

.jca__gutter {
  flex: none;
  width: 46px;
  padding: var(--jca-pad-y) 10px var(--jca-pad-y) 0;
  overflow: hidden;
  color: var(--ga-text-3);
  text-align: right;
  user-select: none;
  border-right: 1px solid var(--el-border-color-lighter);
}

.jca__scroll {
  position: relative;
  flex: 1;
  min-width: 0;
}

.jca__hl,
.jca__input {
  padding: var(--jca-pad-y) var(--jca-pad-x);
  white-space: pre;
  overflow-wrap: normal;
  word-break: normal;
}

.jca__hl {
  position: absolute;
  inset: 0;
  overflow: hidden;
  color: var(--ga-text-1);
  pointer-events: none;
}

.jca__input {
  display: block;
  width: 100%;
  min-height: calc(var(--jca-lines) * var(--jca-size) * var(--jca-lh) + var(--jca-pad-y) * 2);
  color: transparent;
  caret-color: var(--ga-text-1);
  resize: vertical;
  background: none;
  border: 0;
  outline: none;
  overflow: auto;

  &::placeholder {
    color: var(--ga-text-3);
  }

  &:disabled {
    cursor: not-allowed;
    opacity: 0.6;
  }
}

/* 输入法组字中：还原输入框文字、藏起高亮层，组字过程中的拼音才看得见 */
.jca.is-composing .jca__input { color: var(--ga-text-1); }
.jca.is-composing .jca__hl { visibility: hidden; }

:deep(.tok-key) { color: var(--jca-key); }
:deep(.tok-str) { color: var(--jca-str); }
:deep(.tok-num) { color: var(--jca-num); }
:deep(.tok-bool),
:deep(.tok-null) { color: var(--jca-lit); }
:deep(.tok-punct) { color: var(--ga-text-2); }
:deep(.tok-bad) { color: var(--jca-bad); }
</style>
