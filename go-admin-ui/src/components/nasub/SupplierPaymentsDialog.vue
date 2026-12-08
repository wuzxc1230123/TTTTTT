<template>
  <!-- All recorded payments of one supplier, newest first, with a date
       filter and paging; the total follows the filter. 布局与「渠道模板」弹窗
       同款 ProTable：搜索卡片（时间范围 + 重置/搜索右对齐）+ 表格卡片。 -->
  <el-dialog v-model="visible" :title="paymentsTitle" width="960px" top="6vh" append-to-body class="ga-dlg">
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="paymentsTable" row-key="id">
          <template #search>
            <el-form-item :label="$t('nasub.settlementLog.time')" class="is-wide">
              <el-date-picker v-model="range" type="datetimerange" value-format="X" :clearable="false" />
            </el-form-item>
          </template>

          <!-- 消耗/面额/汇率随行冻结（面额 = 面额×折扣之和；支付金额 = 面额 ÷ 汇率，
               两位小数）；列宽全部 min-width 弹性分配，避免失衡；旧数据未记则显示 — -->
          <el-table-column :label="$t('nasub.users.time')" min-width="150">
            <template #default="{ row }">
              <el-link type="primary" :underline="false" class="time-link" @click="openDetail(row)">
                {{ fmtMinute((row.paidAt || row.createdAt) * 1000) }}
              </el-link>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.usedQuota')" min-width="110">
            <template #default="{ row }">{{ row.usedUsd > 0 ? Number(row.usedUsd).toFixed(5) : '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.face')" min-width="110">
            <template #default="{ row }">{{ row.settleUsd > 0 ? Number(row.settleUsd).toFixed(5) : '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.exchangeRate')" min-width="90">
            <template #default="{ row }">{{ row.exchangeRate > 0 ? row.exchangeRate : '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.payAmount')" min-width="120">
            <template #default="{ row }">
              <div class="amt-stack">
                <span :class="{ 'amt-reversal': row.reversesId > 0 }">{{ netOf(row).toFixed(2) }}</span>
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

          <!-- 窗口合计：当前筛选（全部行）的净结额。放 footer 槽里，跟分页
               同一张数据卡片（settlement-log 页同款） -->
          <template #footer>
            <div v-if="paymentsTable.total > 0" class="payments-total">
              {{ $t('nasub.users.paymentsTotal') }}: {{ paymentsSumUsd.toFixed(5) }}
              <span class="form-hint">（{{ $t('nasub.settlementLog.windowSumHint') }}）</span>
            </div>
          </template>
        </ProTable>
      </el-col>
    </el-row>
  </el-dialog>

  <!-- 结账明细弹窗（流水行的时间点击打开）：共享组件
       SettlementDetailDialog——这笔结账覆盖了哪些批次账单；批次行的账单日
       可再展开渠道消耗明细 -->
  <SettlementDetailDialog v-model:visible="detail.visible" :payment="detail.row" enable-bill-detail @bill-open="openDetailItem" />

  <!-- 账单渠道消耗明细弹窗（结账明细的批次行账单日点击打开） -->
  <SettleBillChannelsDialog v-model:visible="billDetail.visible" :user-id="supplier?.userId ?? 0" :bill="billDetail.bill" />
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

import ProTable from '@/components/ProTable/index.vue'
import SettlementDetailDialog from '@/components/nasub/SettlementDetailDialog.vue'
import SettleBillChannelsDialog from '@/components/nasub/SettleBillChannelsDialog.vue'
import { useTable } from '@/composables'
import { fmtMinute } from '@/utils/format'
import {
  listSettlements, type SettlementRow, type SettlementItemRow,
  type SettleBillRow, type SupplierView
} from '@/api/nasub'

/**
 * 「结账记录」弹窗（供应商管理页）：该供应商的全部流水，最近 30 天起看，
 * 时间过滤 + 服务端分页，窗口合计随筛选。流水行点时间开结账明细（共享的
 * SettlementDetailDialog），明细里的批次行可再展开渠道消耗明细——两张明细
 * 弹窗都归本弹窗自持，页面只管开关。
 */
const props = defineProps<{ supplier: SupplierView | null }>()

const { t } = useI18n()

const visible = defineModel<boolean>('visible')

const paymentsTitle = computed(() => {
  const who = props.supplier?.username ?? ''
  return who ? `${t('nasub.users.payments')} · ${who}` : t('nasub.users.payments')
})

// ── 流水列表（时间过滤 + 服务端分页） ────────────────────────────────
const day = 86400
const range = ref<[string, string]>(['0', '0'])
const paymentsSumUsd = ref(0)

// ProTable 驱动（服务端分页）：userId 与时间范围在打开时定，api 闭包读取
const paymentsTable = useTable<SettlementRow, Record<string, never>>({
  api: async q => {
    const res = await listSettlements(props.supplier?.userId ?? 0, {
      start: range.value[0], end: range.value[1],
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    paymentsSumUsd.value = Number(res.data?.sumUsd ?? 0)
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({}),
  immediate: false
})

// 打开（页面置 visible = true）：时间范围落到最近 30 天，从第一页拉。
// 放在列表状态之后：immediate 让「挂载时已打开」也走同一条路。
watch(visible, v => {
  if (!v) return
  range.value = [String(Math.floor(Date.now() / 1000 - 30 * day)), String(Math.floor(Date.now() / 1000))]
  void paymentsTable.search()
}, { immediate: true })

// 净额 = 金额 − 已冲销合计；补记 = 期间时间 ≠ 录入时间
const netOf = (row: SettlementRow) => Number(row.amountUsd || 0) - Number(row.reversed || 0)
const isBackfilled = (row: SettlementRow) =>
  Number(row.paidAt || 0) > 0 && Math.abs(Number(row.paidAt) - Number(row.createdAt)) >= 60

// ── 结账明细弹窗（点击流水时间打开）：这笔结账覆盖了哪些批次账单 ────────
const detail = reactive<{ visible: boolean; row: SettlementRow | null }>({ visible: false, row: null })

// 结账明细的明细表、分页与口径说明都在共享组件 SettlementDetailDialog 里
const openDetail = (row: SettlementRow) => {
  detail.row = row
  detail.visible = true
}

// ── 账单渠道消耗明细弹窗：结账明细里的批次行（bill-open 事件）展开，
//    userId 取该供应商 ──
const billDetail = reactive<{ visible: boolean; bill: SettleBillRow | null }>(
  { visible: false, bill: null }
)

const openDetailItem = (item: SettlementItemRow) => {
  if (!item.billId) return
  billDetail.bill = {
    billId: item.billId, billDate: item.billDate || '', supplyId: item.supplyId || 0,
    label: item.name || '', type: item.type || 0, groupId: 0, group: item.group || '',
    faceUsd: item.faceUsd, rate: item.rate, payableUsd: item.payableUsd
  }
  billDetail.visible = true
}
</script>

<style lang="scss" scoped>

// 金额两行小栈（净额 + 标记）：与 settlement-log 同款，flex 子项不吃
// td 的 text-align 居中，必须自己 justify
.amt-stack {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-wrap: wrap;
  gap: 4px;
}

// 冲销行金额与标签
.amt-reversal { color: var(--el-color-danger); }

.rev-tag { margin-left: 6px; }

// 窗口合计（footer 槽，与分页同卡片；settlement-log 同款右对齐）
.payments-total {
  padding: 2px 0;
  font-size: 13px;
  text-align: right;
}
</style>
