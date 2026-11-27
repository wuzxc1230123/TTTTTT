<template>
  <PageContainer>
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <!-- 汇总条：窗口合计（消耗/次数）+ 渠道信息行，查询后落数 -->
        <el-card shadow="never" class="bill-summary">
          <div class="bill-summary-stats">
            <div class="bill-stat">
              <span class="bill-stat-label">
                {{ $t('nasub.requestLogs.sum') }}
                <el-tooltip :content="$t('nasub.requestLogs.sumHint')" placement="top">
                  <el-icon class="bill-stat-help"><QuestionFilled /></el-icon>
                </el-tooltip>
              </span>
              <div class="bill-stat-num">{{ sumUsd.toFixed(6) }}</div>
            </div>
            <div class="bill-stat">
              <span class="bill-stat-label">{{ $t('nasub.requestLogs.count') }}</span>
              <div class="bill-stat-num">{{ table.total }}</div>
            </div>
            <div class="bill-summary-meta">
              <template v-if="selectedChannel">
                <span>{{ $t('nasub.requestLogs.vendor') }}: {{ vendorName }}</span>
                <el-tag size="small" :type="selectedChannel.status === 1 ? 'success' : 'info'" disable-transitions>
                  {{ selectedChannel.status === 1 ? $t('nasub.channels.enabled') : $t('nasub.channels.disabled') }}
                </el-tag>
                <span v-if="poolName">{{ $t('nasub.channels.pool') }}: {{ poolName }}</span>
              </template>
            </div>
          </div>
          <div class="form-hint">{{ $t('nasub.requestLogs.desc') }}</div>
        </el-card>

        <ProTable :table="table" row-key="id">
          <template #search>
            <el-form-item :label="$t('nasub.requestLogs.channel')">
              <el-select
                v-model="channelId"
                clearable
                filterable
                :placeholder="$t('nasub.requestLogs.channelPlaceholder')"
                @change="onChannelChange"
              >
                <el-option v-for="ch in channels" :key="ch.id" :value="ch.id" :label="channelLabel(ch)">
                  <span class="channel-option">
                    <span class="channel-option-name">{{ channelLabel(ch) }}</span>
                    <el-tag size="small" :type="ch.status === 1 ? 'success' : 'info'" disable-transitions>
                      {{ ch.status === 1 ? $t('nasub.channels.enabled') : $t('nasub.channels.disabled') }}
                    </el-tag>
                  </span>
                </el-option>
              </el-select>
            </el-form-item>
            <el-form-item :label="$t('nasub.requestLogs.range')">
              <el-radio-group v-model="rangeKind">
                <el-radio-button value="1h">{{ $t('nasub.requestLogs.last1h') }}</el-radio-button>
                <el-radio-button value="6h">{{ $t('nasub.requestLogs.last6h') }}</el-radio-button>
                <el-radio-button value="custom">{{ $t('nasub.requestLogs.custom') }}</el-radio-button>
              </el-radio-group>
            </el-form-item>
            <el-form-item v-if="rangeKind === 'custom'" :label="$t('nasub.requestLogs.customRange')" class="is-wide">
              <el-date-picker
                v-model="customRange"
                type="datetimerange"
                value-format="X"
                :clearable="false"
                :disabled-date="disabledDate"
              />
            </el-form-item>
            <el-form-item :label="$t('nasub.requestLogs.model')">
              <el-select v-model="modelName" clearable :disabled="!channelId" :placeholder="$t('nasub.requestLogs.allModels')">
                <el-option v-for="m in modelOptions" :key="m" :value="m" :label="m" />
              </el-select>
            </el-form-item>
            <el-form-item v-if="poolOptions.length > 1" :label="$t('nasub.requestLogs.pool')">
              <el-select v-model="poolId">
                <el-option
                  v-for="p in poolOptions"
                  :key="p.pool_id"
                  :value="p.pool_id ?? 0"
                  :label="p.pool_name || p.pool_id"
                />
              </el-select>
            </el-form-item>
          </template>

          <el-table-column :label="$t('nasub.requestLogs.colTime')" min-width="150">
            <template #default="{ row }">{{ fmtSecond(row.created_at * 1000) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.requestLogs.colModel')" min-width="160">
            <template #default="{ row }">
              <div>{{ row.model_name }}</div>
              <div class="cell-sub">
                {{ row.is_stream
                  ? $t('nasub.requestLogs.stream', { speed: row.stream_speed ?? 0 })
                  : $t('nasub.requestLogs.nonStream') }}
              </div>
            </template>
          </el-table-column>
          <el-table-column min-width="130" align="right">
            <template #header>
              <span class="tokens-header">
                {{ $t('nasub.requestLogs.colTokens') }}
                <el-tooltip :content="$t('nasub.requestLogs.tokensHint')" placement="top">
                  <el-icon class="bill-stat-help"><QuestionFilled /></el-icon>
                </el-tooltip>
              </span>
            </template>
            <template #default="{ row }">
              <div>{{ row.prompt_tokens }} / {{ row.completion_tokens }}</div>
              <div v-if="row.cache_tokens > 0 || row.cache_creation_tokens > 0" class="cell-sub">
                {{ $t('nasub.requestLogs.cacheLine', { read: row.cache_tokens ?? 0, write: row.cache_creation_tokens ?? 0 }) }}
              </div>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.requestLogs.colLatency')" width="90" align="right">
            <template #default="{ row }">{{ Number(row.use_time || 0).toFixed(1) }}s</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.requestLogs.colCost')" min-width="110" align="right">
            <template #default="{ row }">${{ Number(row.usd || 0).toFixed(6) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.requestLogs.colResult')" min-width="180">
            <template #default="{ row }">
              <el-tag v-if="row.type === 2" type="success" size="small" disable-transitions>
                {{ $t('nasub.requestLogs.success') }}
              </el-tag>
              <template v-else>
                <el-tooltip v-if="row.content" :content="row.content" placement="top">
                  <span class="result-error">{{ row.content }}</span>
                </el-tooltip>
                <el-tag v-else type="info" size="small" disable-transitions>{{ resultLabel(row.type) }}</el-tag>
              </template>
            </template>
          </el-table-column>

          <template #empty>
            <el-empty
              :image-size="80"
              :description="channelId ? $t('common.empty') : $t('nasub.requestLogs.selectFirst')"
            />
          </template>
        </ProTable>
        <!-- 查询完成时刻：数据是实时代理读的，读者需要知道它有多新 -->
        <div v-if="queriedAt > 0" class="queried-at">
          {{ $t('nasub.requestLogs.queriedAt', { time: fmtSecond(queriedAt * 1000) }) }}
        </div>
      </el-col>
    </el-row>
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import {
  listChannels, listChannelRequestLogs,
  type ChannelItem, type ChannelPlacementView, type RequestLogRow
} from '@/api/nasub'
import { channelTypeOf } from '@/constants/nasubChannelTypes'

/**
 * 实时账单（渠道请求日志）：后台与工作台共用的面板，props.admin 分叉与
 * ChannelsPanel 一致。数据不落库——每次查询由后端实时代理渠道所在站点的
 * 日志接口（窗口 ≤24 小时、回溯 ≤7 天由服务层钳制），交互对齐上游门户：
 * 选账号 → 选时间 → 查明细，顶部为窗口消耗与次数汇总。
 */
const props = defineProps<{ admin?: boolean }>()

const { t } = useI18n()

const day = 86400
const hour = 3600

const channelId = ref<number>()
const poolId = ref(0)
const modelName = ref<string>()
const rangeKind = ref<'1h' | '6h' | 'custom'>('1h')
const customRange = ref<[string, string]>([
  String(Math.floor(Date.now() / 1000 - hour)),
  String(Math.floor(Date.now() / 1000))
])

// 汇总与元信息：查询响应下发（消耗为消费口径的全窗口估算）
const sumUsd = ref(0)
const poolName = ref('')
const queriedAt = ref(0)

const fmtSecond = (v: number) => {
  const d = new Date(v)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

// ── 查询窗口：radio 预设取查询时刻往前；自定义用选择器 ──────────────
const windowRange = () => {
  const end = Math.floor(Date.now() / 1000)
  if (rangeKind.value === '6h') return [end - 6 * hour, end] as const
  return [end - hour, end] as const
}
const effectiveRange = () =>
  rangeKind.value === 'custom' ? customRange.value : (windowRange().map(String) as [string, string])

// 只能回溯 7 天：日历里更早的日期直接禁用，与页面说明文案一致
const disabledDate = (d: Date) => d.getTime() < Date.now() - 7 * day * 1000

// ── 渠道下拉（活动渠道一页；与渠道列表同一接口，后端按 Caller 授权） ──
const channels = ref<ChannelItem[]>([])
onMounted(async() => {
  try {
    const res = await listChannels({ pageIndex: 1, pageSize: 100 })
    channels.value = res.data?.list ?? []
  } catch {
    // interceptor 已提示；下拉留空（与结账日志页的账号下拉同策略）
  }
})

const channelLabel = (ch: ChannelItem) => {
  const base = ch.label && ch.label !== ch.name ? `${ch.label}（${ch.name}）` : (ch.label || ch.name)
  if (props.admin && ch.owner) return `${base} · ${ch.owner.username}`
  return base
}

const selectedChannel = computed(() => channels.value.find(ch => ch.id === channelId.value))
const vendorName = computed(() =>
  selectedChannel.value ? channelTypeOf(selectedChannel.value.type).name : '')

// 多投放渠道才出现站点下拉；默认主投放（后端 pool_id=0 即取 lead）
const poolOptions = computed<ChannelPlacementView[]>(() =>
  (selectedChannel.value?.placements ?? []).filter(p => p.state === 'created'))

const modelOptions = computed<string[]>(() =>
  (selectedChannel.value?.models || '').split(',').map(s => s.trim()).filter(Boolean))

const onChannelChange = () => {
  // 换渠道后旧模型/站点选择多半不再有意义：清掉，让「刷新」语义保持干净
  modelName.value = undefined
  poolId.value = 0
  poolName.value = ''
  sumUsd.value = 0
  queriedAt.value = 0
}

// 切到自定义时终点刷新到当前时刻：选择器里的旧「现在」已经是过去，
// 后端虽会把未来/超窗钳回，页面给出的窗口也不该一打开就是陈旧的
watch(rangeKind, kind => {
  if (kind === 'custom') {
    const now = Math.floor(Date.now() / 1000)
    const start = customRange.value?.[0] ?? String(now - hour)
    customRange.value = [start, String(now)]
  }
})

// ── 明细表（服务端分页；未选渠道时短路返回空页，不发起请求） ──────────
const table = useTable<RequestLogRow, Record<string, never>>({
  api: async q => {
    if (!channelId.value) {
      sumUsd.value = 0
      poolName.value = ''
      queriedAt.value = 0
      return { code: 200, msg: 'ok', data: { list: [], count: 0 }}
    }
    const [start, end] = effectiveRange()
    const res = await listChannelRequestLogs(channelId.value, {
      pool_id: poolId.value || undefined,
      start: Number(start), end: Number(end),
      model_name: modelName.value || undefined,
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    sumUsd.value = Number(res.data?.sum_usd ?? 0)
    poolName.value = res.data?.pool_name || ''
    queriedAt.value = Number(res.data?.queried_at ?? 0)
    return res
  },
  idKey: 'id',
  pageSize: 20,
  immediate: false
})

// 系统类日志（充值/管理/退款等）少见于单渠道，给个兜底标签即可
const resultLabel = (type: number) => {
  const map: Record<number, string> = {
    1: 'nasub.requestLogs.typeTopup',
    3: 'nasub.requestLogs.typeManage',
    4: 'nasub.requestLogs.typeSystem',
    6: 'nasub.requestLogs.typeRefund'
  }
  const key = map[type]
  return key ? t(key) : t('nasub.requestLogs.typeSystem')
}
</script>

<style lang="scss" scoped>
// 汇总条：大数字 + 渠道信息行 + 口径说明，查询后落数
.bill-summary {
  margin-bottom: 16px;
}

.bill-summary-stats {
  display: flex;
  align-items: flex-end;
  gap: 48px;
  flex-wrap: wrap;
}

.bill-stat-label {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--el-text-color-secondary);
  font-size: 13px;
}

.bill-stat-help {
  font-size: 13px;
  color: var(--el-text-color-placeholder);
  cursor: help;
}

.bill-stat-num {
  margin-top: 4px;
  font-size: 24px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  color: var(--el-color-primary);
}

.bill-summary-meta {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-left: auto;
  padding-bottom: 6px;
  color: var(--el-text-color-regular);
  font-size: 13px;
}

.form-hint {
  margin-top: 8px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

// 表格副行（流式速度/缓存 tokens）小字
.cell-sub {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.4;
}

.tokens-header {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.result-error {
  color: var(--el-color-danger);
  cursor: help;
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.queried-at {
  margin-top: 8px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.channel-option {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.channel-option-name {
  overflow: hidden;
  text-overflow: ellipsis;
}
</style>
