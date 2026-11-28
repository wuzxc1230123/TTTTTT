<template>
  <div class="picker">
    <!-- 第一步：站点（模板所挂的站点；只列有启用模板且接收新渠道的）。
         下拉框形态：站点数量随部署增长，芯片行会挤满一行 -->
    <div class="picker-label">
      {{ $t('nasub.upload.poolPicker') }}
      <span class="picker-optional">{{ $t('nasub.upload.requiredMark') }}</span>
    </div>
    <el-select
      class="pool-select"
      :model-value="poolId || undefined"
      :placeholder="$t('nasub.upload.poolPlaceholder')"
      @update:model-value="emit('update:poolId', ($event ?? 0) as number)"
    >
      <el-option v-for="p in poolOptions" :key="p.id" :label="p.name" :value="p.id" />
    </el-select>
    <!-- 第二步：渠道分类（类型卡片，tokenrio 同款网格；选定后第三步出模板） -->
    <template v-if="poolId > 0">
      <div class="picker-label picker-gap">
        {{ $t('nasub.upload.typePicker') }}
        <span class="picker-optional">{{ $t('nasub.upload.requiredMark') }}</span>
      </div>
      <div class="type-grid">
        <button
          v-for="c in typeCards"
          :key="c.type"
          type="button"
          class="type-card"
          :class="{ 'is-active': c.type === typeId }"
          @click="emit('update:typeId', c.type)"
        >
          <span class="type-avatar">{{ c.label.charAt(0).toUpperCase() }}</span>
          <span class="type-name">{{ c.label }}</span>
          <span class="type-sub">{{ $t('nasub.upload.typeSubtitle', { count: c.templates }) }}</span>
        </button>
      </div>
      <!-- 第三步：渠道模板（= 方案/账号，一个模板绑定一个站点） -->
      <template v-if="typeId > 0">
        <div class="picker-label">
          {{ $t('nasub.upload.templatePicker') }}
          <span class="picker-optional">{{ $t('nasub.upload.requiredMark') }}</span>
        </div>
        <div class="chip-row">
          <el-tooltip v-for="c in templateChips" :key="c.templateId" :content="c.tooltip" placement="top">
            <button
              type="button"
              class="plan-chip"
              :class="{ 'is-active': c.templateId === templateId }"
              @click="emit('update:templateId', c.templateId)"
            >
              <span class="chip-name">{{ c.name }}</span>
              <span class="chip-sub">{{ c.subtitle }}</span>
            </button>
          </el-tooltip>
        </div>
        <div v-if="target" class="form-hint">
          {{ $t('nasub.upload.targetLine', { group: target.group, priority: target.priority, weight: target.weight }) }}
          · {{ $t('nasub.upload.templatePool', { pool: poolName }) }}
        </div>
      </template>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import { channelTypeOf } from '@/constants/nasubChannelTypes'
import type { ChannelTypeView } from '@/api/nasub'

/**
 * 上号目标选择器（添加供货页第一步）：先选站点（模板芯片行，只列有启用
 * 模板且接收新渠道的），再选该站点下的渠道分类（类型卡片网格），最后选
 * 该分类下的渠道模板（= 方案/账号）。三级递进：站点 → 分类 → 模板，每
 * 一步都收窄下一步的候选。视觉遵循一致性规范：无品牌色，选中 = 主色描边。
 */
const props = defineProps<{
  /** 可用方案清单（每个启用模板一条） */
  types: ChannelTypeView[]
  /** 站点清单（GET /nasub/pool-names，站点行/模板芯片副标题/目标行用） */
  pools: { id: number; name: string; accept_new: boolean; enabled?: boolean }[]
  poolId: number
  typeId: number
  templateId: number
}>()

const emit = defineEmits<{
  'update:poolId': [value: number]
  'update:typeId': [value: number]
  'update:templateId': [value: number]
}>()

const { t } = useI18n()

/** 站点行候选：有启用模板且还在接收新渠道的（停收的站点提交必被拒）。 */
const poolOptions = computed(() => {
  const withTemplates = new Set(props.types.map(tp => tp.pool_id))
  return props.pools
    .filter(p => withTemplates.has(p.id) && p.accept_new && p.enabled !== false)
    .map(p => ({ id: p.id, name: p.name }))
})

/** 所选站点下的类型卡片；有启用模板的类型才出现。 */
const poolTypes = computed(() => props.types.filter(tp => tp.pool_id === props.poolId))

const typeCards = computed(() => {
  const seen = new Map<number, { type: number; label: string; templates: number }>()
  for (const tp of poolTypes.value) {
    const c = seen.get(tp.type)
    if (c) {
      c.templates++
      continue
    }
    seen.set(tp.type, { type: tp.type, label: channelTypeOf(tp.type).name, templates: 1 })
  }
  return [...seen.values()]
})

/** 选中分类下的模板芯片（副标题 = 站点 · N 个模型，悬浮看分组）。 */
const templateChips = computed(() =>
  poolTypes.value
    .filter(tp => tp.type === props.typeId)
    .map(tp => {
      const modelCount = (tp.models || '').split(',').filter(Boolean).length
      return {
        templateId: tp.template_id,
        name: tp.template_name,
        subtitle: `${props.pools.find(p => p.id === tp.pool_id)?.name ?? `#${tp.pool_id}`} · ${t('nasub.upload.planSubtitle', { count: modelCount })}`,
        tooltip: t('nasub.upload.planTooltip', { group: tp.group, count: modelCount })
      }
    }))

const target = computed(() => props.types.find(tp => tp.template_id === props.templateId))

const poolName = computed(() =>
  props.pools.find(p => p.id === target.value?.pool_id)?.name ?? `#${target.value?.pool_id ?? 0}`)
</script>

<style lang="scss" scoped>
.picker { width: 100%; }

.picker-label {
  margin-bottom: 8px;
  font-weight: 600;
  font-size: 13px;
  color: var(--el-text-color-primary);

  // 第二步起与前一步的候选区拉开间距
  &.picker-gap { margin-top: 16px; }
}

.pool-select { width: 100%; }

.picker-optional {
  margin-left: 4px;
  color: var(--el-text-color-secondary);
  font-weight: 400;
  font-size: 12px;
}

.type-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(96px, 1fr));
  gap: 10px;
  margin-bottom: 14px;
}

.type-card {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
  padding: 12px 6px 10px;
  border: 1px solid var(--el-border-color);
  border-radius: 10px;
  background: var(--el-bg-color);
  cursor: pointer;
  text-align: center;
  transition: border-color 0.2s, box-shadow 0.2s;

  &:hover { border-color: var(--el-color-primary-light-5); }

  &.is-active {
    border-color: var(--el-color-primary);
    box-shadow: 0 0 0 1px var(--el-color-primary) inset;
  }
}

.type-avatar {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 34px;
  border-radius: 10px;
  background: var(--el-fill-color);
  color: var(--el-text-color-primary);
  font-weight: 600;
  font-size: 15px;
}

.type-name {
  font-size: 13px;
  font-weight: 600;
  color: var(--el-text-color-primary);
  line-height: 1.3;
}

.type-sub {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  line-height: 1.3;
}

.chip-row {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.plan-chip {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 1px;
  padding: 6px 12px;
  border: 1px solid var(--el-border-color);
  border-radius: 14px;
  background: var(--el-bg-color);
  cursor: pointer;
  transition: border-color 0.2s;

  &:hover { border-color: var(--el-color-primary-light-5); }

  &.is-active {
    border-color: var(--el-color-primary);
    background: var(--el-color-primary-light-9);
  }
}

.chip-name {
  font-size: 13px;
  color: var(--el-text-color-primary);
  line-height: 1.4;
}

.chip-sub {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  line-height: 1.4;
}

.form-hint {
  margin-top: 8px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.4;
}
</style>
