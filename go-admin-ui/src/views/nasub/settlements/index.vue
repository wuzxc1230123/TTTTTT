<template>
  <PageContainer>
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

          <!-- 展开明细：这笔结账覆盖了哪些渠道（面额/折扣/应付/窗口），可回溯 -->
          <el-table-column type="expand">
            <template #default="{ row }">
              <div v-if="row.items?.length" class="items-detail">
                <div class="items-detail-title">{{ $t('nasub.users.itemsTitle') }}</div>
                <el-table :data="row.items" size="small" border>
                  <el-table-column label="#" prop="channelId" width="70" />
                  <el-table-column prop="name" min-width="150" show-overflow-tooltip />
                  <el-table-column :label="$t('nasub.channels.template')" prop="template" min-width="120" show-overflow-tooltip />
                  <el-table-column :label="$t('nasub.channels.pool')" prop="pool" min-width="100" show-overflow-tooltip />
                  <el-table-column :label="$t('nasub.users.face')" width="95">
                    <template #default="{ r }">{{ r.faceUsd.toFixed(4) }}</template>
                  </el-table-column>
                  <el-table-column :label="$t('nasub.channels.rateCol')" width="75">
                    <template #default="{ r }">{{ r.rate }}</template>
                  </el-table-column>
                  <el-table-column :label="$t('nasub.users.payable')" width="100">
                    <template #default="{ r }">{{ r.payableUsd.toFixed(4) }}</template>
                  </el-table-column>
                  <el-table-column :label="$t('nasub.settlementLog.window')" min-width="200">
                    <template #default="{ r }">
                      {{ fmtMinute(r.windowStart * 1000) }} ~ {{ fmtMinute(r.windowEnd * 1000) }}
                    </template>
                  </el-table-column>
                </el-table>
              </div>
              <div v-else class="form-hint items-detail">
                {{ $t('nasub.users.noItems') }}
              </div>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.time')" min-width="140">
            <template #default="{ row }">{{ fmtMinute(row.madeAt * 1000) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.amount')" min-width="150">
            <template #default="{ row }">
              <div class="amt-stack">
                <span :class="{ 'amt-reversal': row.reversesId > 0 }">
                  {{ netOf(row).toFixed(4) }}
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
          <el-table-column :label="$t('nasub.users.note')" prop="note" min-width="200" show-overflow-tooltip />
        </ProTable>
      </el-col>
    </el-row>
  </PageContainer>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import {
  getOwnSettlements, listAllSettlements,
  type OwnSettlements, type SettlementLogRow
} from '@/api/nasub'

// 结账记录（工作台）：结账日志的精简版——只看自己的流水（后端按 user_id
// 固定），时间过滤 + 服务端分页；顶部对账汇总。金额列净额口径（冲销已抵扣）。
defineOptions({ name: 'NaSubSettlements' })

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
</script>

<style lang="scss" scoped>
.settle-cards { margin-bottom: 12px; }
.negative { color: var(--el-color-warning); }

.amt-reversal { color: var(--el-color-danger); }

.rev-tag { margin-left: 6px; }

.items-detail { padding: 6px 12px 10px 24px; }

.items-detail-title {
  margin-bottom: 6px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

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
