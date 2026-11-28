<template>
  <div class="range-panel">
    <el-select
      :model-value="picked"
      multiple
      filterable
      clearable
      :placeholder="$t('nasub.upload.modelRangeBtnAll', { count: models.length })"
      class="range-select"
      @update:model-value="setPicked($event as string[])"
    >
      <el-option v-for="m in models" :key="m" :label="m" :value="m" />
    </el-select>
    <div class="range-toolbar">
      <el-button link type="primary" size="small" @click="selectAll">{{ $t('nasub.upload.modelRangeAll') }}</el-button>
      <el-button link size="small" @click="setPicked([])">{{ $t('nasub.upload.modelRangeClear') }}</el-button>
      <span class="range-count">{{ $t('nasub.upload.modelRangeCount', { picked: picked.length, total: models.length }) }}</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'

/**
 * 可用模型范围：模板模型的多选下拉（原复选框平铺改下拉，
 * 搜索用 select 自带的 filterable）。语义与后端 pickModels 一致——
 * selected 为 null = 全选口径（提交不带 models，后端取模板全量）；
 * 子集按模板顺序回排。上号时选定，之后仍可在「修改渠道」调整。
 */
const props = defineProps<{
  /** 模板的全量模型（逗号串已拆） */
  models: string[]
  /** 当前选中；null = 全选口径 */
  selected: string[] | null
}>()

const emit = defineEmits<{
  /** null = 回到全选口径 */
  'update:selected': [value: string[] | null]
}>()

const picked = ref<string[]>([])

// 外部口径（换方案重置为全量 / 回填子集）或模板模型清单变化时同步本地
// 选中。只盯 selected 不够：全量口径（null）下换模板 selected 不变，
// picked 会残留上一个模板的模型名
watch([() => props.selected, () => props.models], ([v]) => {
  picked.value = v === null ? [...props.models] : [...v]
}, { immediate: true })

function selectAll() {
  setPicked([...props.models])
}

/** 全选 = 回到「不带 models」的全量口径；部分选中才送子集。 */
function setPicked(next: string[]) {
  picked.value = next
  emit('update:selected', next.length === props.models.length ? null : [...next])
}
</script>

<style lang="scss" scoped>
.range-panel {
  width: 100%;
}

.range-select {
  width: 100%;
}

.range-toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 4px;
}

.range-count {
  margin-left: auto;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
</style>
