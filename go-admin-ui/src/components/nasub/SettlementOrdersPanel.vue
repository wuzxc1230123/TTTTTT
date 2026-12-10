<template>
  <div class="settlement-orders-panel">
    <!-- 说明条只在独立页形态有（弹窗页签里省地方） -->
    <el-alert v-if="!props.supplierId" type="info" :closable="false" class="hint">
      {{ $t('nasub.settlements.ordersHint') }}
    </el-alert>

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id">
          <template #search>
            <!-- 供应商关键字只在全库形态有（结算日志页签固定了供应商） -->
            <el-form-item v-if="!props.supplierId" :label="$t('nasub.settlements.searchKeyword')">
              <el-input
                v-model="table.query.keyword"
                clearable
                :placeholder="$t('nasub.settlements.keywordPh')"
                @keyup.enter="table.search()"
                @clear="table.search()"
              />
            </el-form-item>
            <el-form-item :label="$t('nasub.settlements.orderThrough')" class="is-wide">
              <el-date-picker
                v-model="range"
                type="daterange"
                value-format="YYYY-MM-DD"
                clearable
                @change="table.search()"
              />
            </el-form-item>
          </template>

          <!-- 供应商列：全库形态、或家族口径（结算日志页签带子供应商的单）
               都随行带归属；固定给单一供应商时省 -->
          <el-table-column
            v-if="!props.supplierId || props.includeSubs"
            :label="$t('nasub.settlements.colSupplier')"
            min-width="150"
          >
            <template #default="{ row }">
              <div class="name-cell">{{ row.username }}</div>
              <div v-if="row.nickName" class="sub-line">{{ row.nickName }}</div>
            </template>
          </el-table-column>
          <!-- 结算到哪天：主行日期，次行覆盖天数（这次结的哪几天的账） -->
          <el-table-column :label="$t('nasub.settlements.orderThrough')" min-width="120">
            <template #default="{ row }">
              <div class="name-cell">{{ row.settledThrough }}</div>
              <div class="sub-line">{{ $t('nasub.settlements.orderBillCount', { n: row.billCount }) }}</div>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.colUsage')" min-width="120" align="right">
            <template #default="{ row }">${{ money(row.settledUsage) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.rateLabel')" prop="exchangeRate" min-width="90" align="right" />
          <el-table-column :label="$t('nasub.settlements.amountLabel')" min-width="120" align="right">
            <template #default="{ row }">
              <span class="amount">¥{{ formatCny(row.amount) }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.remarkLabel')" min-width="140" show-overflow-tooltip>
            <template #default="{ row }">
              <span v-if="row.remark">{{ row.remark }}</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.orderAt')" min-width="160">
            <template #default="{ row }">
              <div>{{ row.createdByName }}</div>
              <div class="sub-line"><DateCell :value="row.createdAt ? row.createdAt * 1000 : null" /></div>
            </template>
          </el-table-column>
          <template #actions="{ row }">
            <el-button link type="primary" @click="openOrder(row.id)">{{ $t('nasub.settlements.detail') }}</el-button>
          </template>
          <template #empty>
            <div class="muted">{{ $t('nasub.settlements.emptyOrders') }}</div>
          </template>
          <!-- 窗口合计：当前筛选（全部行）的结算用量与结算金额 -->
          <template #footer>
            <div v-if="table.total > 0" class="sums">
              <span>{{ $t('nasub.settlements.usageTotal') }}: ${{ money(usageTotal) }}</span>
              <span>{{ $t('nasub.settlements.amountTotal') }}: ¥{{ formatCny(amountTotal) }}</span>
              <span class="hint">{{ $t('nasub.settlements.sumsHint') }}</span>
            </div>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 结算单详情（母表 + 关联账单 + 逐模型子表）：点行上「明细」打开，
         可修改备注/汇率/结算金额（汇率改时子表金额联动重算），改完刷新 -->
    <SettlementOrderDialog
      v-model:visible="orderDlg.visible"
      :order-id="orderDlg.id"
      editable
      @updated="refresh"
    />
  </div>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'

import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import SettlementOrderDialog from '@/components/nasub/SettlementOrderDialog.vue'
import { useTable } from '@/composables'
import { money, formatCny } from '@/utils/format'
import {
  listSettlementOrders, type SettlementOrderView
} from '@/api/nasub'

/**
 * 「结算单」面板（三个入口共用）：后台「结算记录」页（/nasub/admin/
 * settlements，全库）、供应商结算弹窗的「结算日志」页签（supplierId 固定
 * 该供应商；includeSubs = 家族口径，该供应商与名下子供应商的单一起列）。
 * 只显示已结算的数据——每行一次「结算」动作的母表口径；行上「明细」弹窗
 * 查看全部明细（母表 + 关联账单 + 逐模型子表），并可重新修改备注与汇率、
 * 结算金额（汇率改时子表金额按新汇率重算）。
 */
defineOptions({ name: 'NaSubSettlementOrdersPanel' })

/** supplierId 收窄到该供应商（结算日志）；includeSubs = 家族口径。 */
const props = defineProps<{ supplierId?: number; includeSubs?: boolean }>()

// ---- 筛选：结算到哪天范围（含端点，清空 = 全部）；全库形态另有供应商关键字 ----
const range = ref<[string, string] | null>(null)

const usageTotal = ref(0)
const amountTotal = ref(0)

const table = useTable<SettlementOrderView, { keyword?: string }>({
  api: async q => {
    const res = await listSettlementOrders({
      supplierUserId: props.supplierId,
      includeSubs: props.includeSubs || undefined,
      keyword: (q.keyword || '').trim() || undefined,
      start: range.value?.[0],
      end: range.value?.[1],
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    usageTotal.value = Number(res.data?.usageTotal ?? 0)
    amountTotal.value = Number(res.data?.amountTotal ?? 0)
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({ keyword: undefined })
})

async function refresh() {
  await table.getList()
}

// ---- 结算单详情弹窗（可改备注/汇率/结算金额，改完刷新本面板）----
const orderDlg = reactive<{ visible: boolean; id: number | null }>({ visible: false, id: null })
function openOrder(id: number) {
  orderDlg.id = id
  orderDlg.visible = true
}
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

.muted { color: var(--el-text-color-secondary); }

.name-cell { font-weight: 600; }

.sub-line {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  margin-top: 2px;
}

.amount {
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
