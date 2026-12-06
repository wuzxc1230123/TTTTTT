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
      <!-- 单选组渲染为下拉框：选项带说明文案时 radio 平铺又占地又难读
           （Vertex 密钥格式 / API 路径版本、AWS 密钥类型 / 调用方式），
           下拉里只显示选项名，宽度与输入框对齐 -->
      <el-select
        v-else-if="f.widget === 'radio'"
        :model-value="String(model[f.key] ?? '')"
        style="width: 100%"
        @update:model-value="emit('set', f.key, $event)"
      >
        <el-option
          v-for="o in f.options"
          :key="o.value"
          :value="o.value"
          :label="o.labelKey ? t(o.labelKey) : o.label"
        />
      </el-select>
      <!-- Vertex 部署区域：双模式 JSON 编辑框（可视化 ↔ 代码，复用
           CodeJsonEditor），「填入默认选项」按钮带入默认区域（模板基线，
           无则内置默认） -->
      <CodeJsonEditor
        v-else-if="f.widget === 'vertexRegion'"
        :model-value="String(model[f.key] ?? '')"
        :rows="4"
        :templates="vertexDefaults"
        @update:model-value="emit('set', f.key, $event)"
      />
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
 * 只管渲染；值经 set 事件回写父级 model，不直接改 prop。Vertex 的部署
 * 地区是双模式 JSON 编辑框（CodeJsonEditor，可视化 ↔ 代码），「填入默认
 * 选项」一键带入模板基线（templateOther，未配置时用内置默认区域）。
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import CodeJsonEditor from '@/components/nasub/CodeJsonEditor.vue'
import { DEFAULT_VERTEX_REGION, type ProviderField } from '@/constants/nasubChannelTypes'

const props = withDefaults(defineProps<{
  fields: ProviderField[]
  model: Record<string, unknown>
  /** 模板下发的 Vertex 部署地区基线（仅 Vertex 类型用到） */
  templateOther?: string
}>(), { templateOther: '' })

const emit = defineEmits<{ set: [key: string, value: unknown] }>()

const { t } = useI18n()

const visibleFields = computed(() =>
  props.fields.filter(f => !f.visibleWhen || props.model[f.visibleWhen.key] === f.visibleWhen.equals)
)

/** 部署区域的「填入默认选项」：模板基线优先，模板未配置用内置默认。 */
const vertexDefaults = computed(() => [{
  label: t('nasub.upload.vxFillDefault'),
  value: props.templateOther.trim() || DEFAULT_VERTEX_REGION
}])
</script>

<style lang="scss" scoped>
.pf-stack {
  display: flex;
  flex-direction: column;
  gap: 4px;
  width: 100%;
}
</style>
