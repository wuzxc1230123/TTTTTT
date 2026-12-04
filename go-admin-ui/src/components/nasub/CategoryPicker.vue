<template>
  <div class="picker">
    <div class="picker-label">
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
        <span class="type-avatar" :style="c.accent ? { background: c.accent } : undefined">{{ c.label.charAt(0).toUpperCase() }}</span>
        <span class="type-name">{{ c.label }}</span>
      </button>
    </div>
    <div v-if="typeId > 0" class="form-hint">
      {{ $t('nasub.upload.categoryHint', { count: modelUnionCount }) }}
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'

import { channelTypeOf } from '@/constants/nasubChannelTypes'
import type { ChannelTypeView } from '@/api/nasub'

/**
 * 上传页渠道分类选择器（匹配上号第一步，也是唯一一步目标选择）：没有站点、
 * 没有模板——候选 = 启用模板跨站点聚合出的渠道分类（只要该类型下有启用
 * 模板就出现，卡片不透露模板数量），推送目标由后端按模型交集在这些模板里
 * 挑。视觉对齐 tokenrio 上传页：品牌色字母头像卡片（未知类型回退中性底），
 * 选中 = 主色描边。
 */
const props = defineProps<{
  /** 可用方案清单（每个启用模板一条，GET /nasub/channel-types） */
  types: ChannelTypeView[]
  typeId: number
}>()

const emit = defineEmits<{
  'update:typeId': [value: number]
}>()

// 品牌色（纯视觉，与通道语义无关）：已知类型给各自的品牌色，未知类型
// 不给 accent（回退中性底色）。
const ACCENTS: Record<number, string> = {
  1: '#10a37f', // OpenAI
  3: '#0078d4', // Azure
  14: '#d97757', // Anthropic
  20: '#8b5cf6', // OpenRouter
  24: '#1a73e8', // Gemini
  33: '#ff9900', // AWS
  41: '#3367d6', // Vertex AI
  57: '#0f172a' // Codex
}

/** 类型卡片：有启用模板的类型才出现（跨站点去重）；只给字母与名称，
 *  不透露模板数量。 */
const typeCards = computed(() => {
  const seen = new Map<number, { type: number; label: string; accent?: string }>()
  for (const tp of props.types) {
    if (!seen.has(tp.type)) {
      seen.set(tp.type, { type: tp.type, label: channelTypeOf(tp.type).name, accent: ACCENTS[tp.type] })
    }
  }
  return [...seen.values()]
})

/** 所选分类下启用模板的模型并集大小（去重）——「模型」多选的候选源。 */
const modelUnionCount = computed(() => {
  const out: string[] = []
  for (const tp of props.types.filter(tp => tp.type === props.typeId)) {
    for (const m of (tp.models || '').split(',').map(s => s.trim()).filter(Boolean)) {
      if (!out.includes(m)) out.push(m)
    }
  }
  return out.length
})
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

.type-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(96px, 1fr));
  gap: 10px;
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

// 有品牌色时字母反白（style 内联注入 accent 背景）
.type-avatar[style] { color: #fff; }

.type-name {
  font-size: 13px;
  font-weight: 600;
  color: var(--el-text-color-primary);
  line-height: 1.3;
}

.form-hint {
  margin-top: 10px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.4;
}
</style>
