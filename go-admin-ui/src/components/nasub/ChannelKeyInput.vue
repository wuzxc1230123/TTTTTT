<template>
  <div class="key-input">
    <div v-if="!batchOnly && !hideMode" class="mode-row">
      <el-radio-group
        :model-value="mode"
        :disabled="modeLocked"
        @update:model-value="onPickMode"
      >
        <el-radio-button value="single">{{ $t('nasub.upload.modeSingle') }}</el-radio-button>
        <el-radio-button value="batch" :disabled="singleOnly">{{ $t('nasub.upload.modeBatch') }}</el-radio-button>
        <el-radio-button value="multi_to_single" :disabled="singleOnly">
          {{ $t('nasub.upload.modeMulti') }}
        </el-radio-button>
      </el-radio-group>
    </div>
    <div class="mode-note-row">
      <span class="mode-note">
        <template v-if="count > 0">
          {{ $t(deduped > 0 ? 'nasub.upload.detectedDedup' : 'nasub.upload.detected', { count, deduped }) }}
        </template>
        <template v-else-if="singleOnly">{{ $t('nasub.upload.singleOnlyNote') }}</template>
        <template v-else>{{ $t('nasub.upload.keyMultiPh') }}</template>
      </span>
    </div>

    <!-- 批量页 = 常驻多行（一行一把）；单个 = 密文 + 眼睛（对齐 TokenRIO） -->
    <el-input
      v-if="!batchOnly && mode === 'single' && !multiline"
      :model-value="content"
      type="password"
      show-password
      clearable
      :placeholder="keyPlaceholder"
      @update:model-value="emit('update:content', $event)"
    />
    <el-input
      v-else
      :model-value="content"
      type="textarea"
      :rows="batchOnly ? (singleOnly ? 3 : 8) : mode === 'single' ? 3 : 5"
      :placeholder="keyPlaceholder"
      @update:model-value="emit('update:content', $event)"
    />

    <!-- 多密钥聚合的策略：随机 / 轮询（后端 multi_key_mode） -->
    <div v-if="mode === 'multi_to_single'" class="strategy-row">
      <span class="strategy-label">{{ $t('nasub.upload.strategy') }}</span>
      <el-radio-group :model-value="multiKeyMode" @update:model-value="emit('update:multiKeyMode', $event)">
        <el-radio value="random">{{ $t('nasub.upload.strategyRandom') }}</el-radio>
        <el-radio value="polling">{{ $t('nasub.upload.strategyPolling') }}</el-radio>
      </el-radio-group>
    </div>

    <!-- Vertex 服务账号 JSON：与 new-api 对齐的虚线上传区（api_key 模式隐藏） -->
    <div
      v-if="keyUploadAccept && !singleOnly"
      class="key-upload-zone"
      @click="fileInput?.click()"
    >
      <el-icon><UploadFilled /></el-icon>
      <span>{{ $t('nasub.channels.tf.keyUploadBtn') }}</span>
    </div>
    <input
      ref="fileInput"
      type="file"
      :accept="keyUploadAccept"
      multiple
      hidden
      @change="onKeyFiles"
    >

    <div v-if="keyHint" class="form-hint">{{ keyHint }}</div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import { UploadFilled } from '@element-plus/icons-vue'

import { scanKeys } from '@/constants/channelKeyMode'
import type { UploadMode } from '@/constants/channelKeyMode'

/**
 * 上号密钥输入：模式分段（单个 / 批量 / 多密钥聚合）+ 密文单行 / 多行
 * 文本框切换 + 实时行数与去重计数 + 多密钥策略 + Vertex JSON 凭据上传。
 * 模式本身可被页面按粘贴内容自动切换（autoMode）；用户手动点选后由页面
 * 停止自动切换（pick-mode 事件）。
 */
const props = withDefaults(defineProps<{
  content: string
  mode: UploadMode
  multiKeyMode?: string
  /** 批量页口径：无模式分段，常驻多行文本框（页面自行保证 mode 正确） */
  batchOnly?: boolean
  /** 隐藏模式分段（单个上传 Tab：模式由 Tab 决定，不给切换） */
  hideMode?: boolean
  /** Vertex API 密钥模式：只允许单个（后端同规则） */
  singleOnly?: boolean
  /** Vertex JSON 凭据模式：上传区与按对象计数 */
  vertexJson?: boolean
  /** 密钥格式提示（类型目录的 keyHintKey） */
  keyHint?: string
  /** 密钥占位（留空用 i18n 默认） */
  keyPlaceholder?: string
  /** Vertex JSON 上传的 accept */
  keyUploadAccept?: string
  /** 单个模式强制单行（Vertex api_key） */
  singleLineSingle?: boolean
}>(), { multiKeyMode: 'random', batchOnly: false, hideMode: false, singleOnly: false, vertexJson: false, keyHint: '', keyPlaceholder: '', keyUploadAccept: '', singleLineSingle: false })

const emit = defineEmits<{
  'update:content': [value: string]
  'update:mode': [value: UploadMode]
  'update:multiKeyMode': [value: string]
  /** 用户手动点选模式：页面据此停止自动切换 */
  'pick-mode': []
}>()

const { t } = useI18n()

const fileInput = ref<HTMLInputElement>()

const modeLocked = computed(() => props.singleOnly)

const multiline = computed(() => props.singleLineSingle)

const scan = computed(() => scanKeys(props.content))
const count = computed(() => (props.vertexJson ? jsonCount.value : scan.value.count))
const deduped = computed(() => (props.vertexJson ? 0 : scan.value.deduped))

/** JSON 模式的段数（完整对象才算）。 */
const jsonCount = computed(() => {
  let n = 0
  for (const line of props.content.split(/\r?\n/)) {
    const s = line.trim()
    if (!s) continue
    try {
      JSON.parse(s)
      n++
    } catch { /* 半截输入不计 */ }
  }
  return n
})

const keyPlaceholder = computed(() => {
  if (props.keyPlaceholder) return props.keyPlaceholder
  return props.mode === 'single' && !props.vertexJson ? 'sk-...' : t('nasub.upload.keyMultiPh')
})

function onPickMode(value: string | number | boolean | undefined) {
  emit('update:mode', value as UploadMode)
  emit('pick-mode')
}

/** Vertex JSON 文件：单模式取第一个文件，其余模式每文件一行追加（同旧上号表单）。 */
function onKeyFiles(e: Event) {
  const input = e.target as HTMLInputElement
  const files = [...(input.files ?? [])]
  input.value = ''
  if (files.length === 0) return
  void Promise.all(files.map(f => f.text())).then(texts => {
    const cleaned = texts.map(x => x.trim()).filter(Boolean)
    if (cleaned.length === 0) return
    if (props.mode === 'single') {
      emit('update:content', cleaned[0])
    } else {
      const lines = props.content.trim() ? props.content.split(/\r?\n/).filter(Boolean) : []
      emit('update:content', [...lines, ...cleaned].join('\n'))
    }
    ElMessage.success(t('nasub.channels.tf.keyUploadOk', { n: cleaned.length }))
  })
}

defineExpose({ fileInput })
</script>

<style lang="scss" scoped>
.key-input { width: 100%; }

.mode-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 8px;
}

.mode-note-row { margin-bottom: 6px; }

.mode-note {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.strategy-row {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 8px;
}

.strategy-label {
  color: var(--el-text-color-regular);
  font-size: 13px;
}

.form-hint {
  margin-top: 4px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.4;
}

/* Vertex 服务账号 JSON 的上传区：new-api 同款虚线拖放区观感 */
.key-upload-zone {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  width: 100%;
  padding: 10px 0;
  margin-top: 8px;
  border: 1px dashed var(--el-border-color);
  border-radius: 6px;
  color: var(--el-text-color-secondary);
  font-size: 13px;
  cursor: pointer;
  transition: border-color 0.2s, color 0.2s;

  &:hover {
    border-color: var(--el-color-primary);
    color: var(--el-color-primary);
  }
}
</style>
