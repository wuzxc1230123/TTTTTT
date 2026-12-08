<template>
  <div class="status-cell">
    <!-- 开关模式（工作台参考后台面板）：启停直接在状态列切换；
         开关只表达启/停，非常态（推送未落定 / 停用中 / 自动禁用）另叠标签说明 -->
    <template v-if="withSwitch">
      <el-switch
        :model-value="row.status === 1"
        :disabled="switchDisabled"
        @change="emit('toggle', $event as boolean)"
      />
      <StatusTag v-if="extraTag" :label-key="main.labelKey" :tag="main.tag" />
    </template>
    <StatusTag v-else :label-key="main.labelKey" :tag="main.tag" />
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
    <!-- 旧钥未换：换密钥那天这一站没收到，补推不带密钥字段、补不上，只有
         重新提交才收口（悬浮看站点数、已持续多久与处置） -->
    <el-tooltip v-if="staleLine" :content="staleHint" placement="top">
      <el-tag size="small" type="danger" disable-transitions class="status-mark">
        {{ $t('nasub.channels.staleKey') }}
      </el-tag>
    </el-tooltip>
    <!-- 远端上架状态：供应商版站点的上架管线回填（同步透传 other_info.supplier_publication） -->
    <el-tooltip v-if="pubView" :content="pubHint" placement="top">
      <el-tag size="small" :type="pubView.tag" disable-transitions class="status-mark">
        {{ $t(pubView.labelKey) }}
      </el-tag>
    </el-tooltip>
  </div>
</template>

<script setup lang="ts">
/**
 * 复合状态列：一枚主状态标签（或可选的启停开关）+ 叠加小标记（平台管控 /
 * 禁用失败 / 旧钥未换 / 上架状态），替代旧列表里状态、推送、警示三处分散的
 * 信息通道（后台/工作台同用）。主状态的优先级映射见 constants/channelStatus.ts。
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import StatusTag from '@/components/nasub/StatusTag.vue'
import {
  channelStatusView, isPushing, autoDisabledReasonOf,
  publicationOf, publicationView, publicationHint, staleKeyLine
} from '@/constants/channelStatus'
import type { ChannelItem } from '@/api/nasub'

const props = withDefaults(defineProps<{
  row: ChannelItem
  /** 该渠道最近一次禁用被远端拒绝（页面记忆态） */
  disableFailed?: boolean
  /** 开关模式：el-switch 表达启停（可切换方传入并监听 toggle） */
  withSwitch?: boolean
  /** 开关置灰：行内/批量启停进行中 */
  switchDisabled?: boolean
}>(), { disableFailed: false, withSwitch: false, switchDisabled: false })

const emit = defineEmits<{ toggle: [enable: boolean] }>()

const { t } = useI18n()

const main = computed(() => channelStatusView(props.row))

// 开关之外要叠状态标签的行：推送未落定 / 停用中 / 自动禁用——这些不是开关能表达的状态
const extraTag = computed(() =>
  isPushing(props.row) || (props.row.status === 2 && !!props.row.status_pending) || props.row.status === 3)

// 自动禁用才带「!」：远端报错优先（status_reason → 多密钥按 key 报错），
// 都没有走通用文案
const reason = computed(() => {
  if (props.row.status !== 3) return ''
  return autoDisabledReasonOf(props.row) || t('nasub.channels.autoDisabled')
})

// 远端上架状态标签：published（成功）不渲染，其余状态常驻 + 悬浮看原因
const pubView = computed(() => {
  const pub = publicationOf(props.row)
  return pub ? publicationView(pub) : null
})
const pubHint = computed(() => {
  const pub = publicationOf(props.row)
  return pub ? publicationHint(pub, (key, params) => t(key, params ?? {})) : ''
})

// 旧钥未换：仍有站点在跑上一把密钥（换钥那天没送到、事后补不上）才渲染，
// 悬浮看那一行（站点数 + 已持续多久）与处置
const staleLine = computed(() =>
  props.row.stale_keys
    ? staleKeyLine(props.row.stale_keys, props.row.stale_keys_since, (key, params) => t(key, params ?? {}), Date.now(), props.row.stale_stopped ?? 0)
    : ''
)
const staleHint = computed(() =>
  staleLine.value
    ? t('nasub.channels.staleKeyTip', { line: staleLine.value, hint: t('nasub.channels.staleKeyHint') })
    : ''
)
</script>

<style lang="scss" scoped>
.status-cell {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-wrap: wrap;
  gap: 4px;
}

.status-mark {
  cursor: help;
}
</style>
