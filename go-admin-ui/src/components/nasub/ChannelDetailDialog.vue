<template>
  <el-dialog
    :model-value="visible"
    width="560px"
    top="6vh"
    append-to-body
    class="ga-dlg"
    :title="channel?.name || channel?.label || ''"
    @update:model-value="emit('update:visible', $event)"
  >
    <template v-if="channel">
      <div class="detail-status">
        <ChannelStatusCell :row="channel" :disable-failed="disableFailed" />
      </div>

      <el-divider content-position="left">{{ $t('nasub.portal.detailBasic') }}</el-divider>
      <el-descriptions :column="1" border size="small">
        <el-descriptions-item :label="$t('nasub.channels.channelId')">
          <div>{{ channel.id }}</div>
          <div v-if="channel.newapi_channel_id" class="muted">{{ $t('nasub.channels.remoteId') }} {{ channel.newapi_channel_id }}</div>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.channels.label')">{{ channel.label }}</el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.channels.type')">{{ typeName(channel.type) }}</el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.channels.pool')">{{ channel.pool_name || (channel.pool_id ? '#' + channel.pool_id : '—') }}</el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.channels.template')">{{ channel.template_name || '—' }}</el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.templates.group')">{{ channel.group }}</el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.templates.priority')">{{ priorityWeight.priority }}</el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.templates.weight')">{{ priorityWeight.weight }}</el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.portal.createdAt')">{{ formatTime(channel.created_time) }}</el-descriptions-item>
      </el-descriptions>

      <el-divider content-position="left">{{ $t('nasub.portal.detailModels') }}</el-divider>
      <div class="model-tags">
        <el-tag
          v-for="m in modelList"
          :key="m"
          size="small"
          type="info"
          disable-transitions
          class="model-tag"
        >
          {{ m }}
        </el-tag>
        <span v-if="modelList.length === 0" class="muted">—</span>
      </div>
    </template>

    <template #footer>
      <el-button @click="emit('update:visible', false)">{{ $t('common.close') }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed } from 'vue'

import ChannelStatusCell from '@/components/nasub/ChannelStatusCell.vue'
import { channelTypeOf } from '@/constants/nasubChannelTypes'
import { fmtMinute } from '@/utils/format'
import type { ChannelItem } from '@/api/nasub'

/**
 * 渠道详情弹窗（只读）：把列表行放不下的信息收进来——远端 id、优先级 /
 * 权重、全量模型标签。不展示：上游地址、模板基线（映射/覆盖/标签）、
 * 密钥及其片段（密文不回显红线）。动作都在列表行内，这里没有操作。
 */
const props = withDefaults(defineProps<{
  visible: boolean
  channel: ChannelItem | null
  /** 该渠道最近一次禁用被远端拒绝（页面记忆态，透传给状态列） */
  disableFailed?: boolean
}>(), { disableFailed: false })

const emit = defineEmits<{ 'update:visible': [value: boolean] }>()

const typeName = (id: number) => channelTypeOf(id).name

const modelList = computed(() =>
  (props.channel?.models || '').split(',').map(s => s.trim()).filter(Boolean))

const priorityWeight = computed(() => ({
  priority: props.channel?.priority ?? '—',
  weight: props.channel?.weight ?? '—'
}))

/** Unix 秒 → 分钟精度本地时间（全站时间列同一口径）。 */
const formatTime = (sec?: number) => (sec ? fmtMinute(sec * 1000) : '—')
</script>

<style lang="scss" scoped>
.detail-status { margin-bottom: 8px; }

.muted { color: var(--el-text-color-secondary); font-size: 12px; }

.model-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.model-tag { margin: 0; }
</style>
