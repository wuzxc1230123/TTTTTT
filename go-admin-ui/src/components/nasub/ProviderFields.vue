<template>
  <el-form-item v-for="f in visibleFields" :key="f.key" :label="t(f.labelKey)" :required="f.required">
    <!-- 单一根容器：widget 分支 + hint 同层平铺会让 input 分支的整个
         form-item 在构建后被吞（rolldown 编译问题），包一层规避 -->
    <div class="pf-stack">
      <el-input
        v-if="f.widget === 'input'"
        :model-value="String(model[f.key] ?? '')"
        :placeholder="f.placeholderKey ? t(f.placeholderKey) : f.placeholder"
        @update:model-value="emit('set', f.key, $event)"
      />
      <el-radio-group
        v-else-if="f.widget === 'radio'"
        :model-value="String(model[f.key] ?? '')"
        @update:model-value="emit('set', f.key, $event)"
      >
        <el-radio v-for="o in f.options" :key="o.value" :value="o.value">
          {{ o.labelKey ? t(o.labelKey) : o.label }}
        </el-radio>
      </el-radio-group>
      <el-switch
        v-else
        :model-value="!!model[f.key]"
        @update:model-value="emit('set', f.key, $event)"
      />
      <!-- hintKey：字段下方的说明行（如 Vertex 部署区域的 JSON 映射写法） -->
      <div v-if="f.hintKey" class="form-hint">{{ t(f.hintKey) }}</div>
    </div>
  </el-form-item>
</template>

<script setup lang="ts">
/**
 * 供应商动态字段渲染器：按 CHANNEL_TYPE_CATALOG 的 fields 渲染上号表单里
 * 随密钥走的类型附加配置（other/settings/organization）。字段规格、显隐
 * 条件与文案键都来自 schema（src/constants/nasubChannelTypes.ts），本组件
 * 只管渲染；值经 set 事件回写父级 model，不直接改 prop。
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import type { ProviderField } from '@/constants/nasubChannelTypes'

const props = defineProps<{
  fields: ProviderField[]
  model: Record<string, unknown>
}>()

const emit = defineEmits<{ set: [key: string, value: unknown] }>()

const { t } = useI18n()

const visibleFields = computed(() =>
  props.fields.filter(f => !f.visibleWhen || props.model[f.visibleWhen.key] === f.visibleWhen.equals)
)
</script>

<style lang="scss" scoped>
.pf-stack {
  display: flex;
  flex-direction: column;
  gap: 4px;
  width: 100%;
}
</style>
