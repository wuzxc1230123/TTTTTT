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

    <!-- 结账明细弹窗：这笔结账覆盖了哪些渠道——哪个渠道、哪一天、按什么
         折扣结算了多少（账单口径行带账单日期；旧冻结明细无日期，退回窗口）。
         由流水行的时间点击打开（替代原下拉展开）。 -->
    <el-dialog v-model="detail.visible" :title="detailTitle" width="1020px" top="8vh">
      <div v-if="detail.row">
        <el-descriptions :column="2" border size="small" class="detail-desc">
          <el-descriptions-item :label="$t('nasub.users.time')">
            {{ fmtMinute(detail.row.madeAt * 1000) }}
          </el-descriptions-item>
          <el-descriptions-item :label="$t('nasub.users.payAmount')" :span="2">
            {{ netOf(detail.row).toFixed(2) }}
          </el-descriptions-item>
          <el-descriptions-item v-if="detail.row.usedUsd > 0" :label="$t('nasub.channels.usedQuota')">
            {{ Number(detail.row.usedUsd || 0).toFixed(5) }}
          </el-descriptions-item>
          <el-descriptions-item v-if="detail.row.settleUsd > 0" :label="$t('nasub.users.face')">
            {{ Number(detail.row.settleUsd || 0).toFixed(5) }}
          </el-descriptions-item>
          <el-descriptions-item v-if="detail.row.exchangeRate > 0" :label="$t('nasub.users.exchangeRate')">
            {{ detail.row.exchangeRate }}
          </el-descriptions-item>
          <el-descriptions-item :label="$t('nasub.users.note')" :span="2">
            {{ detail.row.note || '—' }}
          </el-descriptions-item>
        </el-descriptions>
        <div v-if="detail.row.items?.length" class="items-detail">
          <el-table :data="detailPaged" size="small" border>
            <el-table-column v-if="detailHasBillDate" :label="$t('nasub.bills.date')" prop="billDate" width="110" />
            <el-table-column label="#" prop="channelId" width="70" />
            <el-table-column :label="$t('nasub.users.channelName')" prop="name" min-width="150" show-overflow-tooltip />
            <el-table-column :label="$t('nasub.channels.template')" prop="template" min-width="120" show-overflow-tooltip />
            <el-table-column :label="$t('nasub.channels.pool')" prop="pool" min-width="100" show-overflow-tooltip />
            <el-table-column :label="$t('nasub.users.face')" width="95">
              <template #default="{ row: r }">{{ Number(r.faceUsd ?? 0).toFixed(5) }}</template>
            </el-table-column>
            <el-table-column :label="$t('nasub.channels.rateCol')" width="75">
              <template #default="{ row: r }">{{ r.rate }}</template>
            </el-table-column>
            <el-table-column :label="$t('nasub.users.remaining')" width="110">
              <template #default="{ row: r }">{{ Number(r.payableUsd ?? 0).toFixed(5) }}</template>
            </el-table-column>
            <el-table-column v-if="!detailHasBillDate" :label="$t('nasub.settlementLog.window')" min-width="180">
              <template #default="{ row: r }">
                {{ r.windowStart ? fmtMinute(r.windowStart * 1000) : '—' }} ~ {{ fmtMinute(r.windowEnd * 1000) }}
              </template>
            </el-table-column>
          </el-table>
          <!-- items 是随行冻结的快照（前端分页）：渠道多时几十条，不分页会把弹窗撑出屏幕 -->
          <el-pagination
            v-model:current-page="detailPage"
            v-model:page-size="detailPageSize"
            :page-sizes="[10, 20, 50]"
            :total="detailItems.length"
            layout="total, sizes, prev, pager, next"
            class="detail-pager"
          />
        </div>
        <div v-else class="form-hint items-detail">
          {{ $t('nasub.users.noItems') }}
        </div>
      </div>
    </el-dialog>
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import { useUserStore } from '@/stores/user'
import {
  getOwnSettlements, listAllSettlements,
  type OwnSettlements, type SettlementItemRow, type SettlementLogRow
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

// ── 结账明细弹窗（点击流水时间打开）：这笔结账覆盖了哪些渠道 ──────────
const detail = reactive<{ visible: boolean; row: SettlementLogRow | null }>({ visible: false, row: null })

// 明细渠道表前端分页：items 随流水冻结，量大时控制弹窗高度
const detailPage = ref(1)
const detailPageSize = ref(10)
const detailItems = computed<SettlementItemRow[]>(() => detail.row?.items ?? [])
const detailPaged = computed(() =>
  detailItems.value.slice((detailPage.value - 1) * detailPageSize.value, detailPage.value * detailPageSize.value)
)

const detailTitle = computed(() => {
  const row = detail.row
  const when = row ? fmtMinute(row.madeAt * 1000) : ''
  return `${t('nasub.users.itemsTitle')} · ${when}`
})

const openDetail = (row: SettlementLogRow) => {
  detail.row = row
  detailPage.value = 1
  detail.visible = true
}

// 明细行的口径标记：任一行带账单日期 = 账单口径（列头展示账单日期+结算
// 金额）；否则是旧冻结明细（无日期，退回结算窗口）。
const detailHasBillDate = computed(() =>
  (detail.row?.items ?? []).some(it => !!it.billDate))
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

.items-detail { padding: 6px 12px 10px 8px; }

.detail-pager {
  justify-content: flex-end;
  margin-top: 10px;
}

.time-link { font-weight: 500; }

.detail-desc { margin-bottom: 12px; }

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
