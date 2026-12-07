<template>
  <el-dialog
    v-model="visible"
    :title="supply ? $t('nasub.supplies.viewTitle', { label: supply.label }) : $t('nasub.supplies.viewTitle', { label: '' })"
    width="960px"
    top="6vh"
    append-to-body
    destroy-on-close
    class="ga-dlg supply-view-dialog"
  >
    <!-- 只读面：批次（上传主表）提交时的配置原样展示。密钥不落库，这里只有
         密钥数量；extra 对供应商剥过 base_url，展示即所见。 -->
    <el-descriptions v-if="supply" :column="2" border size="small">
      <el-descriptions-item :label="$t('nasub.upload.label')" :span="2">{{ supply.label }}</el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.portal.colType')">{{ typeName }}</el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.upload.groupPicker')">{{ groupName }}</el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.upload.modelsPicker')" :span="2">{{ supply.models || '—' }}</el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.channels.mode')">{{ modeLabel }}</el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.upload.strategy')">{{ strategyLabel }}</el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.supplies.viewKeys')">{{ supply.key_count ?? 0 }}</el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.upload.rpmEnable')">{{ rpmLabel }}</el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.upload.proxyLabel')" :span="2">{{ supply.proxy || '—' }}</el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.upload.modelMapping')" :span="2">
        <!-- 只读展示也走编辑器同款排版：缩进 2 格 + 语法着色，等宽由
             --ga-font-mono 保证（原来挂在 --el-font-family 上，等宽从未生效） -->
        <pre v-if="modelMapping" class="mm" v-html="mappingHtml" />
        <span v-else>—</span>
      </el-descriptions-item>
      <el-descriptions-item
        v-for="f in extraFields"
        :key="f.key"
        :label="f.label"
        :span="2"
      >{{ f.value }}</el-descriptions-item>

      <el-descriptions-item :label="$t('nasub.portal.colStatus')">
        <StatusTag
          :label-key="supply.status === 1 ? 'nasub.channels.enabled' : 'nasub.channels.disabled'"
          :tag="supply.status === 1 ? 'success' : 'info'"
        />
      </el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.supplies.viewChannels')">{{ supply.channels ?? 0 }}</el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.channels.supplyUsed')">${{ Number(supply.used ?? 0).toFixed(5) }}</el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.channels.supplySettled')">${{ Number(supply.settlement ?? 0).toFixed(5) }}</el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.channels.supplyPending')">${{ Number(supply.pending ?? 0).toFixed(5) }}</el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.portal.createdAt')">{{ created }}</el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.channels.owner')" :span="2">{{ owner }}</el-descriptions-item>
    </el-descriptions>

    <template #footer>
      <el-button type="primary" @click="visible = false">{{ $t('common.dialogConfirm') }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

import StatusTag from '@/components/nasub/StatusTag.vue'
import { channelTypeOf } from '@/constants/nasubChannelTypes'
import type { ProviderField } from '@/constants/nasubChannelTypes'
import { highlightJson } from '@/utils/jsonHighlight'
import { fmtMinute } from '@/utils/format'
import { listChannelTypes, type ChannelTypeView, type SupplyRow } from '@/api/nasub'

/**
 * 批次查看弹窗（主表页「查看」，只读）：把该批次提交时的配置原样摆出来——
 * 分类/分组/模型/密钥模式与策略/密钥数量/出口代理/RPM/模型映射/类型附加
 * 字段，外加状态与消耗汇总。没有操作，只有关闭。分组名称按类型目录解析
 * （listChannelTypes 的 group_id→group_name），目录拉不到时退 `#id`。
 */
const props = defineProps<{ visible: boolean; supply: SupplyRow | null }>()
const emit = defineEmits<{ 'update:visible': [value: boolean] }>()

const { t } = useI18n()

const visible = ref(props.visible)
watch(() => props.visible, v => { visible.value = v })
watch(visible, v => emit('update:visible', v))

// ---- 类型目录（分组名称解析用；失败退 #id，不挡弹窗） ----
const types = ref<ChannelTypeView[]>([])

watch(() => props.visible, v => {
  if (v && types.value.length === 0) {
    void listChannelTypes().then(res => {
      types.value = (res as unknown as { data?: ChannelTypeView[] }).data ?? []
    }).catch(() => { /* 拦截器已报错：分组名退 #id */ })
  }
})

const typeName = computed(() => (props.supply ? channelTypeOf(props.supply.type).name : '—'))

const groupName = computed(() => {
  const s = props.supply
  if (!s || !s.group_id) return '—'
  const row = types.value.find(r => r.type === s.type && r.group_id === s.group_id)
  return row?.group_name || `#${s.group_id}`
})

const modeLabel = computed(() => {
  switch (props.supply?.mode) {
    case 'single': return t('nasub.upload.modeSingle')
    case 'batch': return t('nasub.upload.modeBatch')
    case 'multi_to_single': return t('nasub.upload.modeMulti')
    default: return '—'
  }
})

const strategyLabel = computed(() => {
  if (props.supply?.mode !== 'multi_to_single') return '—'
  // 后端缺省 random
  return props.supply.multi_key_mode === 'polling'
    ? t('nasub.upload.strategyPolling')
    : t('nasub.upload.strategyRandom')
})

const rpmLabel = computed(() => {
  const s = props.supply
  const limit = s?.rpm_limit ?? 0
  if (limit <= 0) return '—'
  return `${limit} / ${s?.rpm_ramp_minutes ?? 0} min`
})

const modelMapping = computed(() => {
  const ex = (props.supply?.extra || {}) as Record<string, unknown>
  const mm = ex.model_mapping
  return typeof mm === 'string' && mm.trim() ? mm : ''
})

/** 展示文本：能解析就缩进 2 格；着色层会先转义用户文本，v-html 安全。 */
const mappingHtml = computed(() => highlightJson(prettyOrRaw(modelMapping.value)))

function prettyOrRaw(text: string): string {
  try {
    return JSON.stringify(JSON.parse(text), null, 2)
  } catch {
    return text
  }
}

// ---- 类型附加配置（extra 与类型字段目录的交集，出现即展示） ----
const extraFields = computed(() => {
  const s = props.supply
  if (!s) return []
  const ex = (s.extra || {}) as Record<string, unknown>
  return channelTypeOf(s.type).fields
    .filter(f => ex[f.key] !== undefined && ex[f.key] !== '')
    .map(f => ({ key: f.key, label: t(f.labelKey), value: fieldValue(f, ex[f.key]) }))
})

function fieldValue(f: ProviderField, v: unknown): string {
  if (f.options) {
    const opt = f.options.find(o => o.value === String(v))
    if (opt) return opt.labelKey ? t(opt.labelKey) : (opt.label ?? String(v))
  }
  if (typeof v === 'boolean') return v ? '✓' : '—'
  return String(v)
}

const created = computed(() => {
  const sec = props.supply?.created_time
  return sec ? fmtMinute(sec * 1000) : '—'
})

const owner = computed(() => props.supply?.owner?.username || props.supply?.owner?.admin_username || '—')
</script>

<style lang="scss" scoped>
/* 着色语义与 JsonCodeArea 同一套：浅色两套色相，暗色下换成深底可读的 */
.mm {
  --mm-str: #16833a;
  --mm-num: #b35c00;
  --mm-lit: #953800;

  margin: 0;
  padding: 6px 8px;
  border-radius: var(--ga-radius-sm);
  background: var(--ga-bg-subtle);
  color: var(--ga-text-2);
  font-family: var(--ga-font-mono);
  font-size: 12px;
  line-height: 1.6;
  white-space: pre-wrap;
  word-break: break-all;
}

:global(html.dark) .mm {
  --mm-str: #7ee787;
  --mm-num: #f2cc60;
  --mm-lit: #ff7b72;
}

:deep(.tok-key) { color: var(--el-color-primary); }
:deep(.tok-str) { color: var(--mm-str); }
:deep(.tok-num) { color: var(--mm-num); }
:deep(.tok-bool),
:deep(.tok-null) { color: var(--mm-lit); }
:deep(.tok-punct) { color: var(--ga-text-2); }
</style>
