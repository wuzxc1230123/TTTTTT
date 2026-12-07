<template>
  <!-- 有候选 → 组合框（自由输入 + 建议）；没有 → 普通输入框。两种形态对外的
       行为一致：回传字符串、focus() 把焦点交给里面的输入框 -->
  <el-autocomplete
    v-if="options.length > 0"
    ref="ac"
    class="jcell"
    :class="{ 'is-error': error }"
    :model-value="modelValue"
    :fetch-suggestions="suggest"
    :placeholder="placeholder"
    :aria-label="ariaLabel"
    :disabled="disabled"
    :trigger-on-focus="false"
    :debounce="80"
    :fit-input-width="false"
    value-key="value"
    @update:model-value="emit('update:modelValue', String($event))"
    @select="emit('update:modelValue', String($event.value))"
  >
    <template #suffix>
      <el-icon class="jcell__chev" @mousedown.prevent="open"><ArrowDown /></el-icon>
    </template>
  </el-autocomplete>
  <el-input
    v-else
    ref="plain"
    class="jcell"
    :class="{ 'is-error': error }"
    :model-value="modelValue"
    :placeholder="placeholder"
    :aria-label="ariaLabel"
    :disabled="disabled"
    @update:model-value="emit('update:modelValue', $event)"
    @keydown.enter.prevent="emit('enter')"
  />
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { ArrowDown } from '@element-plus/icons-vue'

/**
 * JSON 编辑器可视化表里的一格：键或值。给了候选就是组合框——照常打字，
 * 打字时在下方给出匹配的候选，右侧的箭头能一次展开全部；没给候选就是
 * 普通输入框（回车交给编辑器，用来「加一行并把焦点挪过去」）。
 */
const props = withDefaults(defineProps<{
  modelValue: string
  /** 候选项；空数组 = 不提供建议，渲染成普通输入框。 */
  options?: string[]
  placeholder?: string
  ariaLabel?: string
  error?: boolean
  disabled?: boolean
}>(), { options: () => [], placeholder: '', ariaLabel: '', error: false, disabled: false })

const emit = defineEmits<{
  'update:modelValue': [value: string]
  /** 普通输入框里按了回车（组合框的回车留给「选中候选」）。 */
  enter: []
}>()

const ac = ref<{ focus: () => void; getData: (query: string) => Promise<void> }>()
const plain = ref<{ focus: () => void }>()

/** 建议：包含即匹配、不分大小写；输入为空时给全部（最多 50 条）。 */
function suggest(query: string, done: (items: { value: string }[]) => void) {
  const keyword = query.trim().toLowerCase()
  const matched = keyword
    ? props.options.filter(option => option.toLowerCase().includes(keyword))
    : props.options
  done(matched.slice(0, 50).map(value => ({ value })))
}

/** 点右侧箭头：聚焦并展开全部候选。mousedown 上 prevent，焦点不离开输入框。 */
function open() {
  ac.value?.focus()
  void ac.value?.getData('')
}

function focus() {
  ac.value?.focus()
  plain.value?.focus()
}

defineExpose({ focus })
</script>

<style lang="scss" scoped>
.jcell {
  // flex 而不是 Element Plus 默认的 inline-flex：行内级盒子会在行框底部多出
  // 一截基线空隙，表格每一行都比输入框高一截
  display: flex;
  width: 100%;
}

// 报错红框不能用 scoped：el-autocomplete 的根节点外面包着 tooltip（片段根），
// 本组件的 data-v 属性落不到它身上，带作用域的选择器永远匹配不上。
// 三个 class 的优先级高于 Element Plus 的 hover / is-focus，聚焦时红框不退
:global(.jcell.is-error .el-input__wrapper) {
  box-shadow: 0 0 0 1px var(--el-color-danger) inset;
}

.jcell__chev {
  color: var(--ga-text-3);
  cursor: pointer;

  &:hover { color: var(--ga-text-1); }
}
</style>
