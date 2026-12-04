<template>
  <PageContainer>
    <!-- 结算说明：给供应商交代结算时间与结算逻辑（口径与后端一致，
         文案全部走语言包；家族一条仅总代可见） -->
    <el-alert type="info" :closable="false" class="explain">
      <template #title>{{ $t('nasub.settlements.explainTitle') }}</template>
      <div v-for="line in explainLines" :key="line" class="explain-line">{{ line }}</div>
    </el-alert>

    <el-descriptions v-loading="loading" :column="4" border class="settle-cards">
      <el-descriptions-item :label="$t('nasub.settlements.used')">{{ summary.usedUsd.toFixed(4) }}</el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.settlements.settled')">{{ summary.settledUsd.toFixed(4) }}</el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.settlements.pending')">
        <span :class="{ negative: summary.pendingUsd < 0 }">{{ summary.pendingUsd.toFixed(4) }}</span>
      </el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.settlements.asOf')">
        {{ summary.asOf ? fmtMinute(summary.asOf * 1000) : '—' }}
      </el-descriptions-item>
    </el-descriptions>

    <!-- The settlement log's own simplified view: my payments, paged, filtered
         by time; the backend pins the rows to this caller. -->
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id">
          <template #search>
            <el-form-item :label="$t('nasub.settlements.time')" class="is-wide">
              <el-date-picker v-model="range" type="datetimerange" value-format="X" :clearable="false" @change="search" />
            </el-form-item>
          </template>

          <!-- 时间为期间口径：补记的款显示它自己的期间时间；点击时间弹窗看明细
               （这笔结账覆盖了哪些渠道：面额/折扣/应付/窗口，可回溯） -->
          <!-- 消耗/面额/汇率随行冻结（面额 = 面额×折扣之和；支付金额 = 面额 ÷ 汇率，
               两位小数）；列宽全部 min-width 弹性分配——固定宽的金额列在宽屏
               上会与时间/备注列宽失衡；旧数据未记则显示 — -->
          <el-table-column :label="$t('nasub.settlements.time')" min-width="160">
            <template #default="{ row }">
              <el-link type="primary" :underline="false" class="time-link" @click="openDetail(row)">
                {{ fmtMinute(row.madeAt * 1000) }}
              </el-link>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.usedQuota')" min-width="110">
            <template #default="{ row }">{{ row.usedUsd > 0 ? Number(row.usedUsd).toFixed(4) : '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.face')" min-width="110">
            <template #default="{ row }">{{ row.settleUsd > 0 ? Number(row.settleUsd).toFixed(4) : '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.exchangeRate')" min-width="90">
            <template #default="{ row }">{{ row.exchangeRate > 0 ? row.exchangeRate : '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.payAmount')" min-width="130">
            <template #default="{ row }">
              <div class="amt-stack">
                <span :class="{ 'amt-reversal': row.reversesId > 0 }">
                  {{ netOf(row).toFixed(2) }}
                </span>
                <el-tag v-if="row.reversesId > 0" size="small" type="danger" disable-transitions class="rev-tag">
                  {{ $t('nasub.users.reversedTag') }}#{{ row.reversesId }}
                </el-tag>
                <el-tag v-else-if="row.reversed > 0" size="small" type="warning" disable-transitions class="rev-tag">
                  {{ $t('nasub.settlementLog.reversedMark') }} {{ (-row.reversed).toFixed(2) }}
                </el-tag>
                <el-tag v-if="isBackfilled(row)" size="small" type="info" disable-transitions class="rev-tag">
                  {{ $t('nasub.settlementLog.backfillMark') }}
                </el-tag>
              </div>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.note')" prop="note" min-width="160" show-overflow-tooltip />
        </ProTable>
      </el-col>
    </el-row>

    <!-- 结账明细弹窗（流水行的时间点击打开）：共享组件 SettlementDetailDialog
         ——这笔结账覆盖了哪些批次账单，面额/折扣/应付都是冻结值 -->
    <SettlementDetailDialog v-model:visible="detail.visible" :payment="detail.row" />
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import SettlementDetailDialog from '@/components/nasub/SettlementDetailDialog.vue'
import { useTable } from '@/composables'
import { useUserStore } from '@/stores/user'
import {
  getOwnSettlements, listAllSettlements,
  type OwnSettlements, type SettlementLogRow
} from '@/api/nasub'

// 结账记录（工作台）：结账日志的精简版——只看自己的流水（后端按 user_id
// 固定），时间过滤 + 服务端分页；顶部对账汇总。金额列净额口径（冲销已抵扣）。
defineOptions({ name: 'NaSubSettlements' })

const { t } = useI18n()

// ── 结算说明：时间与逻辑的供应商口径（家族一条仅总代可见） ──────────
const isMaster = useUserStore().roles.includes('nasub_portal_master')
const explainLines = computed(() => {
  const lines = [
    t('nasub.settlements.explainSchedule'),
    t('nasub.settlements.explainLogic'),
    t('nasub.settlements.explainRate'),
    t('nasub.settlements.explainMath')
  ]
  if (isMaster) lines.push(t('nasub.settlements.explainFamily'))
  return lines
})

const day = 86400
const range = ref<[string, string]>([
  String(Math.floor(Date.now() / 1000 - 30 * day)),
  String(Math.floor(Date.now() / 1000))
])

const loading = ref(false)
const summary = reactive<OwnSettlements>({ usedUsd: 0, settledUsd: 0, pendingUsd: 0, payments: [] })

/** Timestamp to the minute -- settlement times are recorded to the minute. */
const fmtMinute = (v: number | string) => {
  if (!v) return ''
  const d = new Date(v)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

const search = () => table.search()

// 净额 = 金额 − 已冲销合计；补记 = 期间时间 ≠ 录入时间
const netOf = (row: SettlementLogRow) => Number(row.amountUsd || 0) - Number(row.reversed || 0)
const isBackfilled = (row: SettlementLogRow) =>
  Number(row.paidAt || 0) > 0 && Math.abs(Number(row.madeAt) - Number(row.createdAt)) >= 60

// ── The list（服务端分页；角色分流：供应商本人，管理员按 data_scope） ──
const table = useTable<SettlementLogRow, Record<string, never>>({
  api: q => listAllSettlements({
    start: range.value[0], end: range.value[1],
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id',
  defaultQuery: () => ({})
})

onMounted(async() => {
  loading.value = true
  try {
    const res = await getOwnSettlements()
    Object.assign(summary, res.data as unknown as OwnSettlements)
  } catch {
    // reported by the interceptor; the summary keeps its zeros
  } finally {
    loading.value = false
  }
  await table.getList()
})

// ── 结账明细弹窗（点击流水时间打开）：明细表与口径说明在共享组件里 ──────
const detail = reactive<{ visible: boolean; row: SettlementLogRow | null }>({ visible: false, row: null })

const openDetail = (row: SettlementLogRow) => {
  detail.row = row
  detail.visible = true
}
</script>

<style lang="scss" scoped>
.explain { margin-bottom: 12px; }

.explain-line {
  margin: 2px 0;
  font-size: 12px;
  line-height: 1.6;
}

.settle-cards { margin-bottom: 12px; }
.negative { color: var(--el-color-warning); }

.amt-reversal { color: var(--el-color-danger); }

.rev-tag { margin-left: 6px; }

.time-link { font-weight: 500; }

.amt-stack {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
}

.confirm-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 12px;
}

.confirm-label { color: var(--el-text-color-secondary); font-size: 13px; }

.confirm-range { width: 340px; }

.confirm-hint { color: var(--el-text-color-secondary); font-size: 12px; }

.confirm-period {
  margin-bottom: 12px;
  color: var(--el-text-color-regular);
  font-size: 13px;
}

.confirm-hint-alert { margin-bottom: 12px; }

</style>
