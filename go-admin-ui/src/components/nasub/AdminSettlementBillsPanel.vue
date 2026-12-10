<template>
  <div class="settlements-panel">
    <!-- 说明条只在独立页形态有（供应商弹窗里省地方） -->
    <el-alert v-if="!props.supplierId" type="info" :closable="false" class="hint">{{ $t('nasub.settlements.adminBillsHint') }}</el-alert>
    <ProTable :table="table" row-key="id">
      <template #search>
        <!-- 供应商关键字只在全库形态有（供应商行上「结算记录」弹窗固定了供应商） -->
        <el-form-item v-if="!props.supplierId" :label="$t('nasub.settlements.colSupplier')">
          <el-input v-model="keyword" clearable @keyup.enter="table.search()" />
        </el-form-item>
        <el-form-item :label="$t('nasub.settlements.billDate')" class="is-wide">
          <el-date-picker v-model="range" type="daterange" value-format="YYYY-MM-DD" clearable @change="table.search()" />
        </el-form-item>
        <!-- 状态：挂没挂结算单；空 = 全部 -->
        <el-form-item :label="$t('nasub.settlements.colStatus')">
          <el-select v-model="settled" clearable :placeholder="$t('nasub.uploadKeys.stateAll')" @change="table.search()">
            <el-option :label="$t('nasub.settlements.statusSettled')" :value="true" />
            <el-option :label="$t('nasub.settlements.statusUnsettled')" :value="false" />
          </el-select>
        </el-form-item>
      </template>
      <el-table-column :label="$t('nasub.settlements.colSupplier')" min-width="180" show-overflow-tooltip>
        <template #default="{ row }">
          <span class="name-cell">{{ row.username || '—' }}</span>
          <span v-if="row.nickName && row.nickName !== row.username" class="muted"> · {{ row.nickName }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.settlements.colBillDate')" prop="billDate" min-width="110" />
      <el-table-column :label="$t('nasub.settlements.colUsage')" min-width="120" align="right">
        <template #default="{ row }">${{ money(row.usageUsd) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.settlements.colStatus')" min-width="100">
        <template #default="{ row }">
          <el-tag v-if="row.settled" size="small" type="success">{{ $t('nasub.settlements.statusSettled') }}</el-tag>
          <el-tag v-else size="small" type="info">{{ $t('nasub.settlements.statusUnsettled') }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.settlements.colSettleAmount')" min-width="130" align="right">
        <template #default="{ row }">
          <span v-if="row.settled" class="settled-amount">¥{{ formatCny(row.settlementAmount) }}</span>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.settlements.colExchangeRate')" min-width="90" align="right">
        <template #default="{ row }">
          <span v-if="row.settled">{{ row.exchangeRate }}</span><span v-else class="muted">—</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.settlements.colUpdatedAt')" min-width="160">
        <template #default="{ row }"><DateCell :value="row.updatedAt ? row.updatedAt * 1000 : null" pattern="{y}-{m}-{d} {h}:{i}:{s}" /></template>
      </el-table-column>
      <template #actions="{ row }">
        <el-button link type="primary" @click="openDetail(row)">{{ $t('nasub.settlements.detail') }}</el-button>
        <!-- 已结行可改：落到覆盖该账单的结算单上（金额/备注，汇率不动） -->
        <el-button v-if="row.settled && row.settlementId" link type="primary" @click="openEdit(row)">
          {{ $t('nasub.settlements.orderEdit') }}
        </el-button>
      </template>
      <template #empty><div class="muted">{{ $t('nasub.settlements.emptyAdminBills') }}</div></template>
      <template #footer>
        <div v-if="table.total > 0" class="sums">
          <span>{{ $t('nasub.settlements.usageTotal') }}: ${{ money(usageTotal) }}</span>
          <span class="hint">{{ $t('nasub.settlements.sumsHint') }}</span>
        </div>
      </template>
    </ProTable>
    <SettlementItemsDialog v-model:visible="detail.visible" :bill="detail.bill" />
    <SettlementBillEditDialog v-model:visible="edit.visible" :bill="edit.bill" @updated="table.getList()" />
  </div>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import SettlementItemsDialog from '@/components/nasub/SettlementItemsDialog.vue'
import SettlementBillEditDialog from '@/components/nasub/SettlementBillEditDialog.vue'
import { useTable } from '@/composables'
import { money, formatCny } from '@/utils/format'
import { listSettlements, listSupplierSettlements, type SettlementRow } from '@/api/nasub'

/**
 * 结算账单面板（两个入口共用）：后台「结算记录」页（/nasub/admin/
 * settlements，全库，供应商关键字可筛）与供应商行上「结算记录」弹窗
 * （supplierId 固定该供应商，家族口径=该供应商与名下子供应商的账单一起
 * 列，行上带归属）。显示日账单（供应商 × 自然日）——消耗、结算状态与挂
 * 的结算单口径（金额/汇率）；行上「明细」看逐模型消耗、「修改」改覆盖该
 * 账单的结算单。结算动作（勾账单落单）在「结算」弹窗，不在此面板。
 */
defineOptions({ name: 'NaSubAdminSettlementBillsPanel' })

/** supplierId 收窄到该供应商（家族口径，后台结算面）；缺省 = 全库。 */
const props = defineProps<{ supplierId?: number }>()

const keyword = ref('')
const range = ref<[string, string] | null>(null)
const settled = ref<boolean | null>(null)
const usageTotal = ref(0)
const table = useTable<SettlementRow, Record<string, never>>({
  api: async q => {
    const res = props.supplierId
      ? await listSupplierSettlements(props.supplierId, {
        start: range.value?.[0], end: range.value?.[1], settled: settled.value ?? undefined,
        pageIndex: q.pageIndex, pageSize: q.pageSize
      })
      : await listSettlements({
        keyword: keyword.value, start: range.value?.[0], end: range.value?.[1], settled: settled.value ?? undefined,
        pageIndex: q.pageIndex, pageSize: q.pageSize
      })
    usageTotal.value = Number(res.data?.usageTotal ?? 0)
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({})
})
const detail = reactive<{ visible: boolean; bill: SettlementRow | null }>({ visible: false, bill: null })
function openDetail(row: SettlementRow) {
  detail.bill = row
  detail.visible = true
}
// 已结行的「修改」：改覆盖该账单的结算单的金额/备注（弹窗自己拉母表口径的行值预填）
const edit = reactive<{ visible: boolean; bill: SettlementRow | null }>({ visible: false, bill: null })
function openEdit(row: SettlementRow) {
  edit.bill = row
  edit.visible = true
}
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }
.muted { color: var(--el-text-color-secondary); }
.name-cell { font-weight: 600; }
.settled-amount { font-weight: 600; color: var(--el-color-primary); }
.sums { display: flex; flex-wrap: wrap; gap: 16px; font-size: 13px; padding: 6px 2px; }
.sums .hint { color: var(--el-text-color-secondary); font-size: 12px; }
</style>
