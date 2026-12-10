<template>
  <!-- 供应商行上的「结算记录」弹窗：该供应商的日账单清单（供应商 × 自然
       日），口径同后台「结算记录」页（AdminSettlementBillsPanel 承载）——
       账单日/状态筛选，供应商列家族口径带归属（该供应商与名下子供应商），
       已结行带结算单口径（金额/汇率）可改。结算动作（勾账单落单）在「结
       算」弹窗（SupplierSettleDialog）。 -->
  <el-dialog
    v-model="visible"
    :title="dialogTitle"
    width="960px"
    top="6vh"
    append-to-body
    class="ga-dlg"
  >
    <AdminSettlementBillsPanel :key="supplierKey" :supplier-id="supplier?.id" />
  </el-dialog>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import AdminSettlementBillsPanel from '@/components/nasub/AdminSettlementBillsPanel.vue'
import type { SupplierItem } from '@/api/nasub'

/**
 * 「结算记录」弹窗（供应商管理页行上）：该供应商的日账单清单——口径与后
 * 台「结算记录」页同源（账单日/状态筛选、消耗、结算状态、已结行带该次结
 * 算的金额/汇率），家族口径（该供应商与名下子供应商的账单一起列，行上带
 * 归属），由 AdminSettlementBillsPanel 承载（supplierId 固定）。行上「明
 * 细」看逐模型消耗、「修改」改覆盖该账单的结算单。与「结算」弹窗
 * （SupplierSettleDialog，勾未结账单落单）各自独立、互不嵌套。
 */
const props = defineProps<{
  supplier: SupplierItem | null
}>()

const visible = defineModel<boolean>('visible')

const { t } = useI18n()

// key 随供应商重建（换行重开不串数据）
const supplierKey = computed(() => props.supplier?.id ?? 0)

const dialogTitle = computed(() => {
  const who = props.supplier?.username ?? ''
  return who ? `${t('nasub.settlements.recordsTitle')} · ${who}` : t('nasub.settlements.recordsTitle')
})
</script>
