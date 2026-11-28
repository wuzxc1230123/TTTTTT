<template>
  <div class="code-json">
    <div class="code-toolbar">
      <span class="code-title">{{ title }}</span>
      <span class="code-actions">
        <el-button v-for="t in templates" :key="t.label" link type="primary" size="small" @click="fill(t.value)">
          {{ t.label }}
        </el-button>
        <el-button link size="small" @click="format">{{ $t('nasub.editors.format') }}</el-button>
        <el-button link size="small" @click="clear">{{ $t('nasub.editors.clear') }}</el-button>
      </span>
    </div>
    <el-input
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
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'

/**
 * JSON 代码编辑器（new-api 同款口径，用于 param_override / header_override
 * 这类复杂结构——它们没有通用的行可视化，保留代码形态但给格式化/校验/
 * 模板按钮）。输入防抖式宽容：半截 JSON 只提示不回传，修好即发。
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
  emit('update:modelValue', s)
}

function format() {
  const s = props.modelValue.trim()
  if (!s) return
  try {
    const pretty = JSON.stringify(JSON.parse(s))
    error.value = ''
    emit('update:modelValue', pretty)
  } catch {
    error.value = t('nasub.editors.jsonBad')
  }
}

function fill(value: string) {
  error.value = ''
  emit('update:modelValue', value.trim())
}

function clear() {
  error.value = ''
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
