<template>
  <div class="settlements-panel">
    <!-- 说明条：出账口径（按天按模型、折扣取推送规则）与「账单=消耗、钱在
         结算单上」的口径 -->
    <el-alert type="info" :closable="false" class="hint">
      {{ $t('nasub.settlements.hint') }}
    </el-alert>

    <!-- 上次结算（最近一张结算单摘要）：结算到哪天、结了多少、谁结的。行
         内已带各次的结算金额，看全部明细走后台（工作台只读） -->
    <div v-if="lastOrder" class="mark-line">
      <span class="label">{{ $t('nasub.settlements.lastSettled') }}:</span>
      <span class="date">{{ lastOrder.settledThrough }}</span>
      <span class="amount">¥{{ formatCny(lastOrder.amount) }}</span>
      <span class="hint">{{ lastOrder.createdByName }} · <DateCell :value="lastOrder.createdAt * 1000" /></span>
    </div>

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id">
          <template #search>
            <el-form-item :label="$t('nasub.settlements.billDate')" class="is-wide">
              <el-date-picker
                v-model="range"
                type="daterange"
                value-format="YYYY-MM-DD"
                clearable
                @change="table.search()"
              />
            </el-form-item>
          </template>

          <el-table-column :label="$t('nasub.settlements.colBillDate')" prop="billDate" min-width="110" />
          <el-table-column :label="$t('nasub.settlements.colUsage')" min-width="120" align="right">
            <template #default="{ row }">${{ money(row.usageUsd) }}</template>
          </el-table-column>
          <!-- 状态：未结算（worker 天天出的消耗账）/ 已结算（挂在某次结算
               单上；金额与汇率见后两列，工作台只读） -->
          <el-table-column :label="$t('nasub.settlements.colStatus')" min-width="90">
            <template #default="{ row }">
              <el-tag v-if="row.settled" size="small" type="success">{{ $t('nasub.settlements.statusSettled') }}</el-tag>
              <el-tag v-else size="small" type="info">{{ $t('nasub.settlements.statusUnsettled') }}</el-tag>
            </template>
          </el-table-column>
          <!-- 结算金额与汇率：该账单被结进哪次结算单的母表口径（未结行无
               此事实，占位 —） -->
          <el-table-column :label="$t('nasub.settlements.colSettleAmount')" min-width="130" align="right">
            <template #default="{ row }">
              <span v-if="row.settled" class="settled-amount">¥{{ formatCny(row.settlementAmount) }}</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.colExchangeRate')" min-width="90" align="right">
            <template #default="{ row }">
              <span v-if="row.settled">{{ row.exchangeRate }}</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.colUpdatedAt')" min-width="150">
            <template #default="{ row }">
              <DateCell :value="row.updatedAt ? row.updatedAt * 1000 : null" />
            </template>
          </el-table-column>
          <template #actions="{ row }">
            <el-button link type="primary" @click="openDetail(row)">{{ $t('nasub.settlements.detail') }}</el-button>
          </template>
          <template #empty>
            <div class="muted">{{ $t('nasub.settlements.emptyPortal') }}</div>
          </template>
          <!-- 窗口合计：当前筛选（全部行）的消耗 -->
          <template #footer>
            <div v-if="table.total > 0" class="sums">
              <span>{{ $t('nasub.settlements.usageTotal') }}: ${{ money(usageTotal) }}</span>
              <span class="hint">{{ $t('nasub.settlements.sumsHint') }}</span>
            </div>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 逐模型明细（共享组件）：点行上「明细」打开；走工作台端点 -->
    <SettlementItemsDialog v-model:visible="detail.visible" :bill="detail.bill" portal />
  </div>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'

import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import SettlementItemsDialog from '@/components/nasub/SettlementItemsDialog.vue'
import { useTable } from '@/composables'
import { money, formatCny } from '@/utils/format'
import {
  listPortalSettlements,
  type SettlementRow, type SettlementOrderView
} from '@/api/nasub'

/**
 * 工作台「结算记录」页（/nasub/portal/settlements，渠道目录）：调用者自己
 * 的账单——供应商与子代理同一入口，各自一本账，可见面由服务端写死。账单
 * 由 worker 每天按出账主体 × 自然日 × 模型聚合（折扣取站点推送规则），只
 * 承载消耗：账单日 / 用量 / 生成时间；已结行带该次结算的金额（结算动作在
 * 供应商管理页行上的「结算」弹窗，工作台只读），页头带「上次结算」摘要。
 */
defineOptions({ name: 'NaSubSettlementsPanel' })

// ---- 筛选：账单日范围（含端点，清空 = 全部）----
const range = ref<[string, string] | null>(null)

const usageTotal = ref(0)
// 最近一张结算单（「上次结算」摘要）
const lastOrder = ref<SettlementOrderView | null>(null)

const table = useTable<SettlementRow, Record<string, never>>({
  api: async q => {
    const res = await listPortalSettlements({
      start: range.value?.[0],
      end: range.value?.[1],
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    usageTotal.value = Number(res.data?.usageTotal ?? 0)
    lastOrder.value = res.data?.lastOrder ?? null
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({})
})

// ---- 明细弹窗（共享组件，本面板自持）----
const detail = reactive<{ visible: boolean; bill: SettlementRow | null }>({ visible: false, bill: null })
function openDetail(row: SettlementRow) {
  detail.bill = row
  detail.visible = true
}

// 结算金额展示走 utils/format 的 formatCny（六位小数量化、去尾零，至少两位）
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

.muted { color: var(--el-text-color-secondary); }

.name-cell { font-weight: 600; }

.mark-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  font-size: 13px;
  margin: -2px 0 12px;

  .label { color: var(--el-text-color-secondary); }

  .date { font-weight: 600; }

  .amount {
    font-weight: 600;
    color: var(--el-color-primary);
  }

  .hint {
    color: var(--el-text-color-secondary);
    font-size: 12px;
  }
}

.settled-amount {
  margin-left: 8px;
  font-weight: 600;
  color: var(--el-color-primary);
}

.sums {
  display: flex;
  flex-wrap: wrap;
  gap: 16px;
  font-size: 13px;
  padding: 6px 2px;

  .hint {
    color: var(--el-text-color-secondary);
    font-size: 12px;
  }
}
</style>
