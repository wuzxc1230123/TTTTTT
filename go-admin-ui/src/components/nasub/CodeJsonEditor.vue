<template>
  <div class="code-json">
    <div class="code-toolbar">
      <span class="code-title">{{ title }}</span>
      <span class="code-actions">
        <!-- 双模式切换（new-api 同款）：可视化键值行编辑 ↔ JSON 代码。
             坏 JSON 拦在代码态修，切模式永不丢数据。 -->
        <el-button-group class="mode-toggle">
          <el-button size="small" :type="mode === 'visual' ? 'primary' : ''" @click="setMode('visual')">
            {{ $t('nasub.editors.visual') }}
          </el-button>
          <el-button size="small" :type="mode === 'code' ? 'primary' : ''" @click="setMode('code')">
            {{ $t('nasub.editors.code') }}
          </el-button>
        </el-button-group>
        <el-button v-for="t in templates" :key="t.label" link type="primary" size="small" @click="fill(t.value)">
          {{ t.label }}
        </el-button>
        <el-button v-if="mode === 'code'" link size="small" @click="format">{{ $t('nasub.editors.format') }}</el-button>
        <el-button link size="small" @click="clear">{{ $t('nasub.editors.clear') }}</el-button>
      </span>
    </div>

    <!-- 可视化模式：键值行编辑。键留空的行不落 JSON（视为半截输入），
         整表删空回传空串（= 未配置，与后端「非空即有配置」同口径）。 -->
    <div v-if="mode === 'visual'" class="kv-table">
      <div v-for="(row, i) in kvs" :key="row.id" class="kv-row">
        <el-input v-model="row.key" class="kv-key" :placeholder="$t('nasub.editors.keyPh')" @update:model-value="onRowsChange" />
        <span class="kv-arrow">→</span>
        <el-input v-model="row.value" class="kv-value" :placeholder="$t('nasub.editors.valuePh')" @update:model-value="onRowsChange" />
        <el-button class="kv-del" link type="danger" size="small" @click="removeRow(i)">
          {{ $t('common.delete') }}
        </el-button>
      </div>
      <el-button class="kv-add" link type="primary" size="small" @click="addRow">{{ $t('nasub.editors.addRow') }}</el-button>
    </div>

    <!-- 代码模式：复杂/嵌套结构或手工微调的形态，等宽字体 + 格式化/校验 -->
    <el-input
      v-else
      :model-value="modelValue"
      type="textarea"
      :rows="rows"
      :placeholder="placeholder"
      class="code-area"
      @update:model-value="onInput"
    />
    <div v-if="error" class="form-hint code-error">{{ error }}</div>
  </div>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

/**
 * JSON 双模式编辑器（new-api 同款口径）：可视化键值行编辑 ↔ JSON 代码，
 * 用于 model_mapping / status_code_mapping / param_override / header_override /
 * Vertex 部署地区这类「JSON 对象」配置。默认可视化（空值或合法对象都成行）；
 * 值不是合法 JSON 对象时落在代码态并报错——切模式永不毁输入。
 * 两模式共享同一份字符串值：字符串值原样往返；数字/布尔/嵌套对象在行里
 * 以 JSON 文本呈现并按类型往返。代码形态保留格式化/校验/模板按钮，输入
 * 防抖式宽容：半截 JSON 只提示不回传，修好即发。
 */
const props = withDefaults(defineProps<{
  modelValue: string
  title?: string
  placeholder?: string
  rows?: number
  templates?: { label: string; value: string }[]
}>(), { title: '', placeholder: '', rows: 5, templates: () => [] })

const emit = defineEmits<{ 'update:modelValue': [value: string] }>()

const { t } = useI18n()

const error = ref('')

// ── 可视化键值行 ──────────────────────────────────────────────────
// typed：来源值是非字符串（数字/布尔/对象…）→ 行里存 JSON 文本、重建时
// 按类型解析回去；字符串行原样往返（"500" 不会悄悄变成数字 500）。
type KvRow = { id: number; key: string; value: string; typed: boolean }
let kvSeq = 0
const kvs = ref<KvRow[]>([])

/** JSON 串 → 键值行。空串 = 空表（合法）；非法/非对象 = false 并置错。 */
function kvsFromJson(s: string): boolean {
  const str = s.trim()
  if (!str) {
    kvs.value = []
    return true
  }
  try {
    const obj = JSON.parse(str)
    if (!obj || typeof obj !== 'object' || Array.isArray(obj)) {
      error.value = t('nasub.editors.notObject')
      return false
    }
    kvs.value = Object.entries(obj as Record<string, unknown>).map(([k, v]) => ({
      id: ++kvSeq,
      key: k,
      typed: typeof v !== 'string',
      value: typeof v === 'string' ? v : JSON.stringify(v)
    }))
    return true
  } catch {
    error.value = t('nasub.editors.jsonBad')
    return false
  }
}

/** 键值行 → JSON 串：键留空的行忽略；typed 行按 JSON 解析（坏文本回退
 *  字符串）；整表为空回传空串（= 未配置）。 */
function jsonFromKvs(): string {
  const obj: Record<string, unknown> = {}
  for (const r of kvs.value) {
    const k = r.key.trim()
    if (!k || k === '__proto__') continue
    if (r.typed) {
      try {
        obj[k] = JSON.parse(r.value)
        continue
      } catch { /* 坏 JSON 文本按字面字符串落 */ }
    }
    obj[k] = r.value
  }
  const keys = Object.keys(obj)
  return keys.length ? JSON.stringify(obj) : ''
}

/** 上次对外回传/外部带入的串：编辑回环的防抖阀（等值不再重建行）。 */
let lastSynced = props.modelValue

function onRowsChange() {
  const s = jsonFromKvs()
  lastSynced = s
  error.value = ''
  emit('update:modelValue', s)
}

function addRow() {
  kvs.value.push({ id: ++kvSeq, key: '', value: '', typed: false })
}

function removeRow(i: number) {
  kvs.value.splice(i, 1)
  onRowsChange()
}

// ── 模式切换 ──────────────────────────────────────────────────────
// 初始模式：空值或合法 JSON 对象 = 可视化；其余 = 代码（错误随后由切换
// 或输入给出，挂载时不带历史错误）。
const mode = ref<'visual' | 'code'>(kvsFromJson(props.modelValue) ? 'visual' : 'code')
error.value = ''

function setMode(m: 'visual' | 'code') {
  if (m === mode.value) return
  if (m === 'visual') {
    error.value = ''
    // 坏 JSON 拦在代码态修：可视化行表达不了半截输入
    if (!kvsFromJson(props.modelValue)) return
    mode.value = 'visual'
  } else {
    // 行数据早已随编辑回传，代码态直接呈现现值
    mode.value = 'code'
  }
}

// 外部带入（表单重置/回填）：可视化态下与行内容等价的微调（trim 等）
// 只记账不重建行，免打断输入；真不同才重解析，坏值退回代码态。
watch(() => props.modelValue, (v) => {
  if (v === lastSynced) return
  if (mode.value === 'visual' && sameAsKvs(v)) {
    lastSynced = v
    return
  }
  lastSynced = v
  if (mode.value === 'visual' && !kvsFromJson(v)) mode.value = 'code'
})

/** v 与当前行内容等价（键序一致、类型一致）：外部微调不重建行。 */
function sameAsKvs(v: string): boolean {
  try {
    const obj = JSON.parse(v)
    return JSON.stringify(obj) === jsonFromKvs()
  } catch {
    return false
  }
}

// ── 代码模式动作 ──────────────────────────────────────────────────
function onInput(v: string) {
  error.value = ''
  const s = v.trim()
  if (s) {
    try {
      const obj = JSON.parse(s)
      if (!obj || typeof obj !== 'object' || Array.isArray(obj)) {
        error.value = t('nasub.editors.notObject')
        return
      }
    } catch {
      error.value = t('nasub.editors.jsonBad')
      return
    }
  }
  lastSynced = s
  emit('update:modelValue', s)
}

function format() {
  const s = props.modelValue.trim()
  if (!s) return
  try {
    const pretty = JSON.stringify(JSON.parse(s))
    error.value = ''
    lastSynced = pretty
    emit('update:modelValue', pretty)
  } catch {
    error.value = t('nasub.editors.jsonBad')
  }
}

/** 示例一键填入：两模式皆可（可视化态解析成行，坏串退回代码态展示）。 */
function fill(value: string) {
  const s = value.trim()
  error.value = ''
  lastSynced = s
  emit('update:modelValue', s)
  if (mode.value === 'visual' && !kvsFromJson(s)) mode.value = 'code'
}

function clear() {
  error.value = ''
  lastSynced = ''
  kvs.value = []
  emit('update:modelValue', '')
}
</script>

<style lang="scss" scoped>
.code-json { width: 100%; }

.code-toolbar {
  display: flex;
  align-items: center;
  margin-bottom: 4px;
}

.code-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.code-actions {
  display: flex;
  align-items: center;
  gap: 4px;
  margin-left: auto;
}

.mode-toggle { margin-right: 8px; }

.kv-table { width: 100%; }

.kv-row {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 6px;
}

.kv-key,
.kv-value { flex: 1; }

.kv-arrow {
  flex: none;
  color: var(--el-text-color-secondary);
}

.kv-del { flex: none; }

.kv-add { margin-top: 2px; }

.code-area :deep(textarea) {
  font-family: Consolas, 'JetBrains Mono', Menlo, monospace;
  font-size: 12px;
  line-height: 1.5;
}

.code-error { color: var(--el-color-danger); }

.form-hint {
  margin-top: 4px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.4;
}
</style>
