<template>
  <div class="picker">
    <!-- 第一步：站点（一个方案一个站点，选定站点即定了渠道去哪） -->
    <div class="picker-label">
      {{ $t('nasub.upload.poolPicker') }}
      <span class="picker-optional">{{ $t('nasub.upload.requiredMark') }}</span>
    </div>
    <div class="pool-grid">
      <button
        v-for="p in poolCards"
        :key="p.id"
        type="button"
        class="pool-card"
        :class="{ 'is-active': p.id === poolId, 'is-stopped': !p.acceptNew }"
        :disabled="!p.acceptNew"
        @click="pickPool(p.id)"
      >
        <span class="pool-name">{{ p.name }}</span>
        <span class="pool-sub">
          {{ $t('nasub.upload.poolPlans', { count: p.plans }) }}
          <el-tag v-if="!p.acceptNew" size="small" type="info" disable-transitions class="pool-tag">
            {{ $t('nasub.templates.poolStopped') }}
          </el-tag>
        </span>
      </button>
    </div>
    <!-- 第二步：可选方案（= 模板，账号），按渠道类型分组 -->
    <template v-if="poolId > 0">
      <div class="picker-label">
        {{ $t('nasub.upload.planPicker') }}
        <span class="picker-optional">{{ $t('nasub.upload.requiredMark') }}</span>
      </div>
      <div v-for="g in planGroups" :key="g.type" class="plan-group">
        <div class="plan-group-head">
          <span class="plan-group-avatar">{{ g.label.charAt(0).toUpperCase() }}</span>
          <span class="plan-group-name">{{ g.label }}</span>
        </div>
        <div class="chip-row">
          <el-tooltip v-for="c in g.chips" :key="c.templateId" :content="c.tooltip" placement="top">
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
      </div>
      <div v-if="target" class="form-hint">
        {{ $t('nasub.upload.targetLine', { group: target.group, priority: target.priority, weight: target.weight }) }}
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import { channelTypeOf } from '@/constants/nasubChannelTypes'
import type { ChannelTypeView } from '@/api/nasub'

/**
 * 上号目标选择器（添加供货页第一步）：先选站点，再选方案（= 模板，
 * 即供应商要上的账号），方案按渠道类型分组。一个方案绑定一个站点，
 * 选定方案后类型随之确定——原「类型卡片 → 方案」两级改为「站点 →
 * 方案」。视觉遵循一致性规范：无品牌色，选中 = 主色描边，停收站点
 * 保留展示但禁选。
 */
const props = defineProps<{
  /** 可用方案清单（每个启用模板一条） */
  types: ChannelTypeView[]
  /** 站点清单（GET /nasub/pool-names：含 accept_new） */
  pools: { id: number; name: string; accept_new: boolean }[]
  poolId: number
  templateId: number
}>()

const emit = defineEmits<{
  'update:poolId': [value: number]
  'update:templateId': [value: number]
}>()

const { t } = useI18n()

/** 有方案的站点才出现；停收站点保留展示但禁选。 */
const poolCards = computed(() => {
  const planCount = new Map<number, number>()
  const seenTemplate = new Set<number>()
  for (const tp of props.types) {
    if (seenTemplate.has(tp.template_id)) continue
    seenTemplate.add(tp.template_id)
    planCount.set(tp.pool_id, (planCount.get(tp.pool_id) ?? 0) + 1)
  }
  return props.pools
    .filter(p => (planCount.get(p.id) ?? 0) > 0)
    .map(p => ({ id: p.id, name: p.name, acceptNew: p.accept_new, plans: planCount.get(p.id) ?? 0 }))
})

/** 选中站点下的方案，按渠道类型分组（类型名 + 图标首字母做组头）。 */
const planGroups = computed(() => {
  const seen = new Map<number, ChannelTypeView>()
  for (const tp of props.types) {
    if (tp.pool_id !== props.poolId) continue
    if (!seen.has(tp.template_id)) seen.set(tp.template_id, tp)
  }
  const byType = new Map<number, ChannelTypeView[]>()
  for (const tp of seen.values()) {
    if (!byType.has(tp.type)) byType.set(tp.type, [])
    byType.get(tp.type)!.push(tp)
  }
  return [...byType.entries()].map(([type, list]) => ({
    type,
    label: channelTypeOf(type).name,
    chips: list.map(tp => {
      const modelCount = (tp.models || '').split(',').filter(Boolean).length
      return {
        templateId: tp.template_id,
        name: tp.template_name,
        subtitle: t('nasub.upload.planSubtitle', { count: modelCount }),
        tooltip: t('nasub.upload.planTooltip', { group: tp.group, count: modelCount })
      }
    })
  }))
})

const target = computed(() => props.types.find(tp => tp.template_id === props.templateId))

function pickPool(id: number) {
  if (id === props.poolId) return
  // 只发站点变更：默认方案由页面在确认后选定（换站点可能要确认清空
  // 已填内容，取消时页面保持原状）
  emit('update:poolId', id)
}
</script>

<style lang="scss" scoped>
.picker { width: 100%; }

.picker-label {
  margin-bottom: 8px;
  font-weight: 600;
  font-size: 13px;
  color: var(--el-text-color-primary);
}

.picker-optional {
  margin-left: 4px;
  color: var(--el-text-color-secondary);
  font-weight: 400;
  font-size: 12px;
}

.pool-required { color: var(--el-color-danger); }

.pool-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
  gap: 10px;
  margin-bottom: 14px;
}

.pool-card {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
  padding: 12px 14px;
  border: 1px solid var(--el-border-color);
  border-radius: 8px;
  background: var(--el-bg-color);
  cursor: pointer;
  text-align: left;
  transition: border-color 0.2s, box-shadow 0.2s;

  &:hover:not(:disabled) { border-color: var(--el-color-primary-light-5); }

  &.is-active {
    border-color: var(--el-color-primary);
    box-shadow: 0 0 0 1px var(--el-color-primary) inset;
  }

  &:disabled {
    cursor: not-allowed;
    opacity: 0.6;
  }
}

.pool-name {
  font-size: 14px;
  font-weight: 600;
  color: var(--el-text-color-primary);
  line-height: 1.3;
}

.pool-sub {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.pool-tag { margin: 0; }

.plan-group { margin-bottom: 12px; }

.plan-group-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}

.plan-group-avatar {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  border-radius: 50%;
  background: var(--el-fill-color);
  color: var(--el-text-color-primary);
  font-weight: 600;
  font-size: 13px;
}

.plan-group-name {
  font-size: 13px;
  color: var(--el-text-color-regular);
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
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.4;
}
</style>
