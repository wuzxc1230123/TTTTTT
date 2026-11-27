<template>
  <el-dialog
    :model-value="visible"
    :title="$t('nasub.upload.modelRangeTitle')"
    width="520px"
    append-to-body
    @update:model-value="emit('update:visible', $event)"
  >
    <el-input
      v-model="term"
      :placeholder="$t('nasub.typeModels.filterPh')"
      clearable
      class="range-search"
    />
    <div class="range-toolbar">
      <el-button link type="primary" size="small" @click="selectAll">{{ $t('nasub.upload.modelRangeAll') }}</el-button>
      <el-button link size="small" @click="picked = []">{{ $t('nasub.upload.modelRangeClear') }}</el-button>
      <span class="range-count">{{ $t('nasub.upload.modelRangeCount', { picked: picked.length, total: models.length }) }}</span>
    </div>
    <el-checkbox-group v-model="picked" class="range-list">
      <el-checkbox v-for="m in filtered" :key="m" :value="m">{{ m }}</el-checkbox>
    </el-checkbox-group>
    <div v-if="models.length === 0" class="form-hint">{{ $t('nasub.upload.modelRangeEmpty') }}</div>
    <template #footer>
      <el-button @click="emit('update:visible', false)">{{ $t('common.dialogCancel') }}</el-button>
      <el-button type="primary" :disabled="picked.length === 0" @click="confirm">
        {{ $t('common.dialogConfirm') }}
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'

/**
 * 可用模型范围：模板模型的勾选子集（后端 pickModels 校验「至少一个、
 * 不出模板清单、按模板顺序回排」）。默认全选 = 不送 models（后端取
 * 全量）；子集随提交冻结，提交后不可修改（领域红线：渠道不可改模型）。
 */
const props = defineProps<{
  visible: boolean
  /** 模板的全量模型（逗号串已拆） */
  models: string[]
  /** 当前选中；null = 全选口径（提交不带 models） */
  selected: string[] | null
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
  /** null = 回到全选口径 */
  'update:selected': [value: string[] | null]
}>()

const term = ref('')
const picked = ref<string[]>([])

// 打开时按外部状态重置本地编辑态
watch(() => props.visible, v => {
  if (v) {
    term.value = ''
    picked.value = props.selected === null ? [...props.models] : [...props.selected]
  }
})

const filtered = computed(() => {
  const q = term.value.trim().toLowerCase()
  return q ? props.models.filter(m => m.toLowerCase().includes(q)) : props.models
})

function selectAll() {
  picked.value = [...props.models]
}

function confirm() {
  // 全选 = 回到「不带 models」的全量口径；部分选中才送子集
  const full = picked.value.length === props.models.length
  emit('update:selected', full ? null : [...picked.value])
  emit('update:visible', false)
}
</script>

<style lang="scss" scoped>
.range-search { margin-bottom: 8px; }

.range-toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}

.range-count {
  margin-left: auto;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.range-list {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  max-height: 320px;
  overflow: auto;
}

.form-hint {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
</style>
