<template>
  <el-drawer
    :model-value="visible"
    size="440px"
    :title="channel?.name || channel?.label || ''"
    @update:model-value="emit('update:visible', $event)"
  >
    <template v-if="channel">
      <div class="drawer-status">
        <ChannelStatusCell :row="channel" :disable-failed="disableFailed" />
      </div>
      <div class="drawer-actions">
        <el-button v-if="channel.push_state === 'failed'" link type="warning" @click="emit('retry')">
          {{ $t('nasub.channels.retry') }}
        </el-button>
        <el-button link type="primary" @click="emit('test')">{{ $t('nasub.channels.test') }}</el-button>
        <el-button link type="primary" @click="emit('edit')">{{ $t('nasub.channels.keyAction') }}</el-button>
        <el-button link :type="channel.status === 1 ? 'danger' : 'success'" @click="emit('toggle')">
          {{ $t(channel.status === 1 ? 'nasub.channels.disableOk' : 'nasub.channels.enableOk') }}
        </el-button>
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
      <el-input v-model="term" :placeholder="$t('nasub.typeModels.filterPh')" clearable size="small" class="model-search" />
      <div class="model-tags">
        <el-tag
          v-for="m in filteredModels"
          :key="m"
          size="small"
          type="info"
          disable-transitions
          class="model-tag"
        >
          {{ m }}
          <el-tag v-if="m === testModel" type="primary" size="small" disable-transitions class="model-default">
            {{ $t('nasub.channels.testDefault') }}
          </el-tag>
        </el-tag>
        <span v-if="modelList.length === 0" class="muted">—</span>
      </div>

      <el-divider content-position="left">{{ $t('nasub.portal.detailHealth') }}</el-divider>
      <el-descriptions :column="1" border size="small">
        <el-descriptions-item :label="$t('nasub.portal.lastTest')">
          {{ channel.test_time ? formatTime(channel.test_time) : '—' }}
        </el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.portal.responseTime')">
          {{ channel.response_time ? `${channel.response_time} ms` : '—' }}
        </el-descriptions-item>
        <el-descriptions-item v-if="multiKeySize > 0" :label="$t('nasub.portal.keyCount')">
          {{ $t('nasub.portal.keyCountValue', { count: multiKeySize }) }}
        </el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.channels.usedQuota')">
          ${{ Number(channel.used_dollar ?? 0).toFixed(2) }}
        </el-descriptions-item>
      </el-descriptions>
    </template>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'

import ChannelStatusCell from '@/components/nasub/ChannelStatusCell.vue'
import { channelTypeOf } from '@/constants/nasubChannelTypes'
import type { ChannelItem } from '@/api/nasub'

/**
 * 渠道详情抽屉（只读）：把列表行放不下的信息收进来——远端 id、优先级 /
 * 权重、全量模型（可搜索、标记测试模型）、上次测试与响应时间、多密钥
 * 数量。不展示：上游地址、模板基线（映射/覆盖/标签）、密钥及其片段
 * （密文不回显红线）。行内四个动作由父级接弹窗。
 */
const props = withDefaults(defineProps<{
  visible: boolean
  channel: ChannelItem | null
  /** 该渠道最近一次禁用被远端拒绝（页面记忆态，透传给状态列） */
  disableFailed?: boolean
}>(), { disableFailed: false })

const emit = defineEmits<{
  'update:visible': [value: boolean]
  test: []
  edit: []
  toggle: []
  retry: []
}>()

const term = ref('')

const typeName = (id: number) => channelTypeOf(id).name

const modelList = computed(() =>
  (props.channel?.models || '').split(',').map(s => s.trim()).filter(Boolean))

const filteredModels = computed(() => {
  const q = term.value.trim().toLowerCase()
  return q ? modelList.value.filter(m => m.toLowerCase().includes(q)) : modelList.value
})

const testModel = computed(() => props.channel?.test_model || props.channel?.spec_test_model || '')

const priorityWeight = computed(() => ({
  priority: props.channel?.priority ?? '—',
  weight: props.channel?.weight ?? '—'
}))

const multiKeySize = computed(() => props.channel?.channel_info?.multi_key_size ?? 0)

/** Unix 秒 → 本地时间（列表口径一致）。 */
const formatTime = (sec?: number) => {
  if (!sec) return '—'
  return new Date(sec * 1000).toLocaleString()
}
</script>

<style lang="scss" scoped>
.drawer-status { margin-bottom: 8px; }

.drawer-actions {
  display: flex;
  gap: 4px;
  margin-bottom: 4px;
}

.muted { color: var(--el-text-color-secondary); font-size: 12px; }

.model-search { margin-bottom: 8px; }

.model-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.model-tag { margin: 0; }

.model-default { margin-left: 6px; }
</style>
