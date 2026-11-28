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
              <template v-if="poolId">
                <span>{{ $t('nasub.channels.pool') }}: {{ selectedPoolName }}</span>
                <template v-if="selectedChannel">
                  <span>{{ $t('nasub.requestLogs.vendor') }}: {{ vendorName }}</span>
                  <el-tag size="small" :type="selectedChannel.status === 1 ? 'success' : 'info'" disable-transitions>
                    {{ selectedChannel.status === 1 ? $t('nasub.channels.enabled') : $t('nasub.channels.disabled') }}
                  </el-tag>
                </template>
              </template>
            </div>
          </div>
          <div class="form-hint">{{ $t('nasub.requestLogs.desc') }}</div>
        </el-card>

        <ProTable :table="table" row-key="id">
          <template #search>
            <el-form-item :label="$t('nasub.requestLogs.pool')">
              <el-select
                v-model="poolId"
                clearable
                filterable
                :loading="poolsLoading"
                :placeholder="$t('nasub.requestLogs.poolPlaceholder')"
              >
                <el-option v-for="p in pools" :key="p.id" :value="p.id" :label="p.name" />
              </el-select>
            </el-form-item>
            <el-form-item :label="$t('nasub.requestLogs.channel')">
              <el-select
                v-model="channelId"
                clearable
                filterable
                :loading="channelsLoading"
                :disabled="!poolId"
                :placeholder="poolId ? $t('nasub.requestLogs.channelPlaceholder') : $t('nasub.requestLogs.poolFirst')"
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
                <el-radio-button value="1d">{{ $t('nasub.requestLogs.last1d') }}</el-radio-button>
                <el-radio-button value="3d">{{ $t('nasub.requestLogs.last3d') }}</el-radio-button>
                <el-radio-button value="7d">{{ $t('nasub.requestLogs.last7d') }}</el-radio-button>
              </el-radio-group>
            </el-form-item>
            <el-form-item :label="$t('nasub.requestLogs.model')">
              <el-select
                v-model="modelName"
                clearable
                filterable
                :disabled="!channelId"
                :placeholder="$t('nasub.requestLogs.allModels')"
              >
                <el-option v-for="m in modelOptions" :key="m" :value="m" :label="m" />
              </el-select>
            </el-form-item>
          </template>

          <el-table-column :label="$t('nasub.requestLogs.colTime')" min-width="150">
            <template #default="{ row }">{{ fmtSecond(row.created_at * 1000) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.requestLogs.colModel')" min-width="160">
            <template #default="{ row }">
              <div>{{ row.model_name }}</div>
              <div class="cell-sub">{{ modelSub(row) }}</div>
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
            <template #default="{ row }">{{ fmtLatency(row.use_time) }}</template>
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
              :description="!poolId
                ? $t('nasub.requestLogs.poolFirst')
                : (channelId ? $t('common.empty') : $t('nasub.requestLogs.selectFirst'))"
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
import { ElMessage } from 'element-plus'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import {
  listChannels, listChannelRequestLogs, listPoolNames,
  type ChannelItem, type PoolName, type RequestLogRow
} from '@/api/nasub'
import { channelTypeOf } from '@/constants/nasubChannelTypes'

/**
 * 实时账单（渠道请求日志）：后台与工作台共用的面板，props.admin 分叉与
 * ChannelsPanel 一致。数据不落库——每次查询由后端实时代理渠道所在站点的
 * 日志接口（窗口与回溯 ≤7 天由服务层钳制），交互对齐上游门户：选账号 →
 * 选时间 → 查明细，顶部为窗口消耗与次数汇总。渠道必选：查询条件不全时
 * 弹窗提示，不发请求。
 */
const props = defineProps<{ admin?: boolean }>()

const { t } = useI18n()

const day = 86400

const channelId = ref<number>()
const poolId = ref<number>()
const modelName = ref<string>()
// 查询窗口只用预设档（近一天/三天/一周）：终点恒为查询时刻，杜绝
// 「终点在未来被钳回、大范围被截断」这类选不出来数据的困惑。
const rangeKind = ref<'1d' | '3d' | '7d'>('1d')

// 汇总与元信息：查询响应下发（消耗为消费口径的全窗口估算）
const sumUsd = ref(0)
const queriedAt = ref(0)

const fmtSecond = (v: number) => {
  const d = new Date(v)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

// 站点把耗时记成整数秒，不足 1 秒一律是 0：按「<1秒」呈现而不是误导性的 0.0s
const fmtLatency = (v?: number) =>
  !v || v <= 0 ? t('nasub.requestLogs.under1s') : `${Number(v).toFixed(1)}s`

// 模型副行：流式带吐字速度；速度缺失（耗时被截断成 0）只说流式，不出 0 t/s
const modelSub = (row: RequestLogRow) =>
  !row.is_stream
    ? t('nasub.requestLogs.nonStream')
    : (row.stream_speed
      ? t('nasub.requestLogs.stream', { speed: row.stream_speed })
      : t('nasub.requestLogs.streamOnly'))

// ── 查询窗口：预设档取点击搜索那一刻往前 ────────────────────────────
const RANGE_DAYS: Record<typeof rangeKind.value, number> = { '1d': 1, '3d': 3, '7d': 7 }
const effectiveRange = () => {
  const end = Math.floor(Date.now() / 1000)
  return [String(end - RANGE_DAYS[rangeKind.value] * day), String(end)]
}

// ── 站点 → 渠道 两级联动：先选站点，渠道只列在该站点有投放的活动渠道 ──
const pools = ref<PoolName[]>([])
const poolsLoading = ref(false)
const channels = ref<ChannelItem[]>([])
const channelsLoading = ref(false)

onMounted(async() => {
  poolsLoading.value = true
  try {
    const res = await listPoolNames()
    pools.value = res.data ?? []
  } catch {
    // interceptor 已提示；下拉留空
  } finally {
    poolsLoading.value = false
  }
})

const loadChannels = async() => {
  channelsLoading.value = true
  try {
    const res = await listChannels({ pageIndex: 1, pageSize: 100, pool_id: poolId.value })
    channels.value = res.data?.list ?? []
  } catch {
    // interceptor 已提示；下拉留空
  } finally {
    channelsLoading.value = false
  }
}

const channelLabel = (ch: ChannelItem) => {
  const base = ch.label && ch.label !== ch.name ? `${ch.label}（${ch.name}）` : (ch.label || ch.name)
  if (props.admin && ch.owner) return `${base} · ${ch.owner.username}`
  return base
}

const selectedPoolName = computed(() =>
  pools.value.find(p => p.id === poolId.value)?.name || String(poolId.value ?? ''))
const selectedChannel = computed(() => channels.value.find(ch => ch.id === channelId.value))
const vendorName = computed(() =>
  selectedChannel.value ? channelTypeOf(selectedChannel.value.type).name : '')

const modelOptions = computed<string[]>(() =>
  (selectedChannel.value?.models || '').split(',').map(s => s.trim()).filter(Boolean))

const onChannelChange = () => {
  // 换渠道后旧模型选择多半不再有意义：清掉，让「刷新」语义保持干净
  modelName.value = undefined
  sumUsd.value = 0
  queriedAt.value = 0
}

// ── 明细表（服务端分页；渠道必选）：站点变化引发的自动重查只清屏不弹窗
// （用户还没点搜索），用户主动搜索条件不全时弹窗提示并不发请求。 ──────────
let autoSearch = false
const table = useTable<RequestLogRow, Record<string, never>>({
  api: async q => {
    if (!poolId.value || !channelId.value) {
      sumUsd.value = 0
      queriedAt.value = 0
      if (!autoSearch) {
        ElMessage.warning(t(!poolId.value ? 'nasub.requestLogs.poolFirst' : 'nasub.requestLogs.selectFirst'))
      }
      autoSearch = false
      return { code: 200, msg: 'ok', data: { list: [], count: 0 }}
    }
    const [start, end] = effectiveRange()
    const res = await listChannelRequestLogs(channelId.value, {
      pool_id: poolId.value,
      start: Number(start), end: Number(end),
      model_name: modelName.value || undefined,
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    sumUsd.value = Number(res.data?.sum_usd ?? 0)
    queriedAt.value = Number(res.data?.queried_at ?? 0)
    return res
  },
  idKey: 'id',
  pageSize: 20,
  immediate: false
})

// 站点变化：已选渠道/模型/汇总随之失效，渠道按新站点重取（服务端按投放
// 过滤），并重查一次清空旧渠道的明细——留在屏上只会误导；此时未选渠道，
// 自动查询静默清屏（autoSearch 抑制弹窗）。渠道→渠道切换不自动重查，
// 保持「选好条件点搜索/刷新」的语义。
watch(poolId, () => {
  channelId.value = undefined
  modelName.value = undefined
  channels.value = []
  autoSearch = true
  if (poolId.value) void loadChannels()
  void table.search()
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
