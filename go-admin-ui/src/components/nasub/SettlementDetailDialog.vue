<template>
  <el-dialog v-model="visible" :title="title" width="1020px" top="8vh">
    <!-- 结账明细：这笔结账覆盖了哪些账单——哪个批次、哪一天、按什么折扣
         结算了多少（金额全部是记账/登记时点的冻结值）。三种口径同一张表：
         批次账单（当前口径）带账单日、分类、分组与渠道数；批次口径之前的
         渠道账单带模板与站点；更早的冻结明细没有账单日，退回结算窗口列。 -->
    <div v-if="payment">
      <el-descriptions :column="2" border size="small" class="detail-desc">
        <el-descriptions-item :label="$t('nasub.users.time')">
          {{ fmtMinute(when * 1000) }}
        </el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.users.payAmount')" :span="2">
          {{ netOf(payment).toFixed(2) }}
        </el-descriptions-item>
        <el-descriptions-item v-if="payment.usedUsd > 0" :label="$t('nasub.channels.usedQuota')">
          {{ Number(payment.usedUsd || 0).toFixed(5) }}
        </el-descriptions-item>
        <el-descriptions-item v-if="payment.settleUsd > 0" :label="$t('nasub.users.face')">
          {{ Number(payment.settleUsd || 0).toFixed(5) }}
        </el-descriptions-item>
        <el-descriptions-item v-if="payment.exchangeRate > 0" :label="$t('nasub.users.exchangeRate')">
          {{ payment.exchangeRate }}
        </el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.users.note')" :span="2">
          {{ payment.note || '—' }}
        </el-descriptions-item>
      </el-descriptions>

      <div v-if="items.length" class="items-detail">
        <el-table :data="paged" size="small" border>
          <el-table-column :label="$t('nasub.bills.date')" width="105">
            <template #default="{ row: r }">
              <!-- enableBillDetail：批次账单的账单日可点开渠道消耗明细（事件交
                   页面自持的明细弹窗；portal 页不开启——那里没有该接口） -->
              <el-link
                v-if="enableBillDetail && r.kind === 'supply' && r.billId"
                type="primary"
                :underline="false"
                class="time-link"
                @click="emit('bill-open', r)"
              >{{ r.billDate || '—' }}</el-link>
              <template v-else>{{ r.billDate || '—' }}</template>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.itemObject')" min-width="160" show-overflow-tooltip>
            <template #default="{ row: r }">
              <span>{{ r.name || '—' }}</span>
              <span v-if="r.supplyId || r.channelId" class="sub-id">#{{ r.supplyId || r.channelId }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.itemTypeGroup')" min-width="130" show-overflow-tooltip>
            <template #default="{ row: r }">
              <template v-if="r.kind === 'supply'">
                {{ channelTypeOf(r.type || 0).name }}<span v-if="r.group"> · {{ r.group }}</span>
              </template>
              <template v-else>{{ r.template || '—' }}</template>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.pool')" min-width="90" show-overflow-tooltip>
            <template #default="{ row: r }">{{ r.kind === 'supply' ? '—' : (r.pool || '—') }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.supplyChannels')" width="70">
            <template #default="{ row: r }">{{ r.kind === 'supply' ? r.channelCount : '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.face')" width="95">
            <template #default="{ row: r }">{{ Number(r.faceUsd ?? 0).toFixed(5) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.rateCol')" width="70">
            <template #default="{ row: r }">{{ r.rate }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.remaining')" width="105">
            <template #default="{ row: r }">{{ Number(r.payableUsd ?? 0).toFixed(5) }}</template>
          </el-table-column>
          <el-table-column v-if="hasLegacy" :label="$t('nasub.settlementLog.window')" min-width="180">
            <template #default="{ row: r }">
              {{ r.windowStart ? fmtMinute(r.windowStart * 1000) : '—' }} ~ {{ fmtMinute(r.windowEnd * 1000) }}
            </template>
          </el-table-column>
        </el-table>
        <!-- items 是随流水冻结的快照（前端分页）：账单多时几十条，不分页会把弹窗撑出屏幕 -->
        <el-pagination
          v-model:current-page="page"
          v-model:page-size="pageSize"
          :page-sizes="[10, 20, 50]"
          :total="items.length"
          layout="total, sizes, prev, pager, next"
          class="detail-pager"
        />
      </div>
      <div v-else class="form-hint items-detail">
        {{ $t('nasub.users.noItems') }}
      </div>
    </div>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

import { channelTypeOf } from '@/constants/nasubChannelTypes'
import type { SettlementDetailLike, SettlementItemRow } from '@/api/nasub'

/**
 * 结账明细弹窗：一笔结账流水覆盖了哪些账单。结账日志、工作台的结账记录与
 * 供应商管理的「结账记录」共用——同一张表、同一套口径说明，不各留一份。
 * payment 是流水行本身（SettlementRow / SettlementLogRow 的公共字段），
 * 明细随行下发；每次打开回到第一页。
 */
const props = withDefaults(defineProps<{ visible: boolean; payment: SettlementDetailLike | null; enableBillDetail?: boolean }>(), {
  enableBillDetail: false
})
const emit = defineEmits<{ 'update:visible': [value: boolean]; 'bill-open': [item: SettlementItemRow] }>()

const visible = ref(props.visible)
watch(() => props.visible, v => { visible.value = v })
watch(visible, v => {
  emit('update:visible', v)
})

const { t } = useI18n()

const page = ref(1)
const pageSize = ref(10)
watch(() => props.payment, () => { page.value = 1 })

const items = computed<SettlementItemRow[]>(() => props.payment?.items ?? [])
const paged = computed(() =>
  items.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value))

// 期间时间：日志行带 madeAt（期间口径），供应商流水行退回 paidAt / 录入时间
const when = computed(() => {
  const p = props.payment
  return p ? (p.madeAt || p.paidAt || p.createdAt || 0) : 0
})

const title = computed(() => `${t('nasub.users.itemsTitle')} · ${fmtMinute(when.value * 1000)}`)

// 净额 = 金额 − 已冲销合计
const netOf = (p: SettlementDetailLike) => Number(p.amountUsd || 0) - Number(p.reversed || 0)

// 更早的冻结明细没有账单日：结算窗口列只在混着这类行时出现
const hasLegacy = computed(() => items.value.some(it => !it.billDate))

/** Timestamp to the minute -- settlement times are recorded to the minute. */
const fmtMinute = (v: number | string) => {
  if (!v) return ''
  const d = new Date(v)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}
</script>

<style lang="scss" scoped>
.detail-desc { margin-bottom: 12px; }

.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.5; }

.items-detail { margin-top: 12px; padding: 6px 12px 10px 8px; }

.sub-id {
  margin-left: 4px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.time-link {
  font-weight: 500;
}

.detail-pager {
  justify-content: flex-end;
  margin-top: 10px;
}
</style>
