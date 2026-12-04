<template>
  <el-dialog
    v-model="visible"
    :title="bill ? `${$t('nasub.users.billDetailTitle')} · ${bill.billDate} ${bill.label}` : $t('nasub.users.billDetailTitle')"
    width="860px"
    destroy-on-close
    class="bill-channels-dialog"
  >
    <!-- 账单冻结值条：明细行在这里只读展开（出账时点冻结的读数与面额） -->
    <div v-if="bill" class="sum-line">
      <span class="sum-item">{{ $t('nasub.bills.date') }}: <b>{{ bill.billDate }}</b></span>
      <span class="sum-item">{{ $t('nasub.users.face') }}: <b>${{ Number(bill.faceUsd ?? 0).toFixed(5) }}</b></span>
      <span class="sum-item">{{ $t('nasub.channels.rateCol') }}: <b>{{ bill.rate }}</b></span>
      <span class="sum-item">{{ $t('nasub.users.payable') }}: <b>${{ Number(bill.payableUsd ?? 0).toFixed(5) }}</b></span>
    </div>

    <el-table v-loading="loading" :data="rows" row-key="channelId" size="small">
      <el-table-column :label="$t('nasub.users.billChannel')" min-width="240" show-overflow-tooltip>
        <template #default="{ row }">
          <div>{{ row.channelName }}</div>
          <div v-if="row.label" class="label-line">{{ row.label }} · #{{ row.channelId }}</div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.users.face')" min-width="110">
        <template #default="{ row }">${{ Number(row.faceUsd ?? 0).toFixed(5) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.rateCol')" min-width="90">
        <template #default="{ row }">{{ row.rate }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.users.remaining')" min-width="120">
        <template #default="{ row }">${{ Number(row.payableUsd ?? 0).toFixed(5) }}</template>
      </el-table-column>
      <template #empty>
        <el-empty :description="$t('nasub.users.noDetails')" />
      </template>
    </el-table>
  </el-dialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'

import { listSettleBillChannels, type SettleBillChannelRow, type SettleBillRow } from '@/api/nasub'

/**
 * 账单渠道消耗明细弹窗（登记结账弹窗点账单日展开）：一张批次账单出账时
 * 冻结的逐渠道面额与结算金额（nasub_settle_bill_channel，折扣随账单冻结，
 * 行合计 = 账单应付）。行数 = 批次内当期有消耗的渠道，量小，不做分页；
 * 空态 = 该账单早于明细口径（无回填）。
 */
const props = defineProps<{ visible: boolean; userId: number; bill: SettleBillRow | null }>()
const emit = defineEmits<{ 'update:visible': [value: boolean] }>()

const visible = ref(props.visible)
watch(() => props.visible, v => { visible.value = v })
watch(visible, v => {
  emit('update:visible', v)
  if (v && props.bill) void load()
})

const rows = ref<SettleBillChannelRow[]>([])
const loading = ref(false)

async function load() {
  if (!props.bill) return
  loading.value = true
  try {
    const res = await listSettleBillChannels(props.userId, props.bill.billId)
    rows.value = (res.data as unknown as SettleBillChannelRow[]) ?? []
  } catch { /* 拦截器已报错，弹窗内留空态 */ } finally {
    loading.value = false
  }
}
</script>

<style lang="scss" scoped>
.sum-line {
  display: flex;
  flex-wrap: wrap;
  gap: 18px;
  margin-bottom: 14px;
  padding: 10px 14px;
  background: var(--el-fill-color-light);
  border-radius: 6px;
  font-size: 13px;
  color: var(--el-text-color-secondary);

  b {
    color: var(--el-text-color-primary);
    font-weight: 600;
    margin-left: 4px;
  }
}

.label-line {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
</style>
