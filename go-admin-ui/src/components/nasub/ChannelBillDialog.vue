<template>
  <el-dialog
    :model-value="visible"
    width="1000px"
    top="6vh"
    @update:model-value="emit('update:visible', $event)"
    @open="onOpen"
  >
    <template #header>
      <span class="bill-title">
        {{ $t('nasub.portal.bill') }}:
        <span class="bill-channel">{{ channelLabel }}</span>
      </span>
    </template>

    <!-- 汇总条：窗口合计（消耗/次数）+ 渠道信息行，查询后落数 -->
    <div class="bill-summary">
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
          <span>{{ $t('nasub.requestLogs.pool') }}: {{ channel?.pool_name || '—' }}</span>
          <span>{{ $t('nasub.requestLogs.vendor') }}: {{ vendorName }}</span>
          <el-tag size="small" :type="channel?.status === 1 ? 'success' : 'info'" disable-transitions>
            {{ channel?.status === 1 ? $t('nasub.channels.enabled') : $t('nasub.channels.disabled') }}
          </el-tag>
        </div>
      </div>
      <div class="form-hint">{{ $t('nasub.requestLogs.desc') }}</div>
    </div>

    <!-- 筛选：渠道与站点由所在行带入，只留时间档与模型 -->
    <div class="bill-filters">
      <el-radio-group v-model="rangeKind">
        <el-radio-button value="1d">{{ $t('nasub.requestLogs.last1d') }}</el-radio-button>
        <el-radio-button value="3d">{{ $t('nasub.requestLogs.last3d') }}</el-radio-button>
        <el-radio-button value="7d">{{ $t('nasub.requestLogs.last7d') }}</el-radio-button>
      </el-radio-group>
      <el-select
        v-model="modelName"
        clearable
        filterable
        :placeholder="$t('nasub.requestLogs.allModels')"
        class="bill-model"
      >
        <el-option v-for="m in modelOptions" :key="m" :value="m" :label="m" />
      </el-select>
      <el-button type="primary" :loading="table.loading" @click="table.search">
        {{ $t('common.search') }}
      </el-button>
    </div>

    <el-table v-loading="table.loading" :data="table.rows" row-key="id">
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
        <el-empty :image-size="80" :description="$t('common.empty')" />
      </template>
    </el-table>
    <Pagination
      v-show="table.total > 0"
      :total="table.total"
      :page="table.query.pageIndex"
      :limit="table.query.pageSize"
      @pagination="table.handlePagination"
    />
    <!-- 查询完成时刻：数据是实时代理读的，读者需要知道它有多新 -->
    <div v-if="queriedAt > 0" class="queried-at">
      {{ $t('nasub.requestLogs.queriedAt', { time: fmtSecond(queriedAt * 1000) }) }}
    </div>

    <template #footer>
      <el-button @click="emit('update:visible', false)">{{ $t('common.close') }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { QuestionFilled } from '@element-plus/icons-vue'

import Pagination from '@/components/Pagination/index.vue'
import { useTable } from '@/composables'
import { listChannelRequestLogs, type ChannelItem, type RequestLogRow } from '@/api/nasub'
import { channelTypeOf } from '@/constants/nasubChannelTypes'

/**
 * 渠道「实时账单」弹窗（我的渠道行操作入口）：即 RequestLogsPanel 的
 * 单渠道形态——渠道与站点由所在行带入，不再选，只留时间档与模型筛选；
 * 汇总条/明细列/口径说明与面板一致，数据同样是实时代理站点读取（不落库）。
 */
const props = defineProps<{ visible: boolean; channel: ChannelItem | null }>()
const emit = defineEmits<{ (e: 'update:visible', v: boolean): void }>()

const { t } = useI18n()

const day = 86400

const modelName = ref<string>()
// 查询窗口只用预设档（近一天/三天/一周）：终点恒为查询时刻，与账单面板同一口径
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
  return [end - RANGE_DAYS[rangeKind.value] * day, end]
}

const channelLabel = computed(() => {
  const ch = props.channel
  if (!ch) return ''
  return ch.label && ch.label !== ch.name ? `${ch.label}（${ch.name}）` : (ch.label || ch.name)
})

const vendorName = computed(() =>
  props.channel ? channelTypeOf(props.channel.type).name : '')

const modelOptions = computed<string[]>(() =>
  (props.channel?.models || '').split(',').map(s => s.trim()).filter(Boolean))

// ── 明细表（服务端分页）：渠道固定，打开即查；换时间档/模型后点搜索重查 ──
const table = useTable<RequestLogRow, Record<string, never>>({
  api: async q => {
    const ch = props.channel
    if (!ch) {
      return { code: 200, msg: 'ok', data: { list: [], count: 0 }}
    }
    const [start, end] = effectiveRange()
    const res = await listChannelRequestLogs(ch.id, {
      pool_id: ch.pool_id,
      start, end,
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

// 每次打开按新渠道重置：旧渠道的模型选择与汇总不再有意义
const onOpen = () => {
  modelName.value = undefined
  rangeKind.value = '1d'
  sumUsd.value = 0
  queriedAt.value = 0
  void table.search()
}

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
.bill-title {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.bill-channel { font-weight: 600; }

// 汇总条：大数字 + 渠道信息行 + 口径说明，查询后落数
.bill-summary { margin-bottom: 12px; }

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

.bill-filters {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 12px;
}

.bill-model { width: 220px; }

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

@media (max-width: 767px) {
  .bill-model { width: 100%; }

  .bill-summary-meta {
    justify-content: flex-start;
    margin-left: 0;
  }
}
</style>
