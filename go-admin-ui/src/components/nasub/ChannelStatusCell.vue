<template>
  <div class="status-cell">
    <StatusTag :label-key="main.labelKey" :tag="main.tag" />
    <!-- 自动禁用的「!」：悬浮看远端回填的原因（缺省走自动禁用通用文案） -->
    <el-tooltip v-if="reason" :content="reason" placement="top">
      <el-tag type="warning" size="small" disable-transitions class="status-mark">!</el-tag>
    </el-tooltip>
    <!-- 平台管控：登录凭据接入的站点，禁用/删除会被远端拒绝 -->
    <el-tooltip
      v-if="row.platform_managed"
      :content="$t('nasub.channels.platformManagedHint')"
      placement="top"
    >
      <el-tag size="small" type="warning" disable-transitions class="status-mark">
        {{ $t('nasub.channels.platformManaged') }}
      </el-tag>
    </el-tooltip>
    <!-- 禁用失败：远端拒绝，渠道仍在运行——跨刷新记忆直至成功 -->
    <el-tooltip
      v-if="disableFailed"
      :content="$t('nasub.channels.disableFailedHint')"
      placement="top"
    >
      <el-tag size="small" type="danger" disable-transitions class="status-mark">
        {{ $t('nasub.channels.disableFailed') }}
      </el-tag>
    </el-tooltip>
  </div>
</template>

<script setup lang="ts">
/**
 * 复合状态列：一枚主状态标签 + 两个叠加小标记（平台管控 / 禁用失败），
 * 替代旧列表里状态、推送、警示三处分散的信息通道（后台/工作台同用）。
 * 主状态的优先级映射见 constants/channelStatus.ts。
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import StatusTag from '@/components/nasub/StatusTag.vue'
import { channelStatusView, statusReasonOf } from '@/constants/channelStatus'
import type { ChannelItem } from '@/api/nasub'

const props = withDefaults(defineProps<{
  row: ChannelItem
  /** 该渠道最近一次禁用被远端拒绝（页面记忆态） */
  disableFailed?: boolean
}>(), { disableFailed: false })

const { t } = useI18n()

const main = computed(() => channelStatusView(props.row))

// 自动禁用才带「!」：远端的 status_reason 优先，没有走通用文案
const reason = computed(() => {
  if (props.row.status !== 3) return ''
  return statusReasonOf(props.row) || t('nasub.channels.autoDisabled')
})
</script>

<style lang="scss" scoped>
.status-cell {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
}

.status-mark {
  cursor: help;
}
</style>
