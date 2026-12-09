<template>
  <!-- 供应商行上的「结算」弹窗：该供应商的日账单（最近优先），账单日范围
       过滤 + 服务端分页，窗口合计随筛选。行上「明细」开逐模型明细。 -->
  <el-dialog
    v-model="visible"
    :title="dialogTitle"
    width="860px"
    top="6vh"
    append-to-body
    class="ga-dlg"
  >
    <!-- 上次结算（结算锚点）：结算到哪天、结了多少、谁标的 -->
    <div v-if="mark" class="mark-line">
      <span class="label">{{ $t('nasub.settlements.lastSettled') }}:</span>
      <span class="date">{{ mark.settledThrough }}</span>
      <span>${{ money(mark.settledAmount) }}</span>
      <span class="hint">{{ mark.markedByName }} · <DateCell :value="mark.markedAt * 1000" /></span>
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
          <el-table-column :label="$t('nasub.settlements.colAmount')" min-width="120" align="right">
            <template #default="{ row }">${{ money(row.amountUsd) }}</template>
          </el-table-column>
          <!-- 距上次结算：结算锚点之后的未结金额（从未结算 = 与累计相同） -->
          <el-table-column :label="$t('nasub.settlements.colSinceSettle')" min-width="130" align="right">
            <template #default="{ row }">
              <div :class="{ muted: !row.sinceSettleAmount }">${{ money(row.sinceSettleAmount) }}</div>
              <div class="sub-line">${{ money(row.sinceSettleUsage) }}</div>
            </template>
          </el-table-column>
          <!-- 累计消耗：到本行账单日为止的全部金额（金额为主行、用量次行） -->
          <el-table-column :label="$t('nasub.settlements.colCumulative')" min-width="130" align="right">
            <template #default="{ row }">
              <div>${{ money(row.cumulativeAmount) }}</div>
              <div class="sub-line">${{ money(row.cumulativeUsage) }}</div>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.colLogRows')" prop="logRows" min-width="90" align="right" />
          <!-- 对账读数：本地合计 vs 站点合计（差 > 错 > 让路 > 一致） -->
          <el-table-column :label="$t('nasub.settlements.colReconcile')" min-width="100">
            <template #default="{ row }">
              <el-tag v-if="row.reconcileState === 'ok'" size="small" type="success">
                {{ $t('nasub.settlements.recOk') }}
              </el-tag>
              <el-tag v-else-if="row.reconcileState === 'diff'" size="small" type="danger">
                {{ $t('nasub.settlements.recDiff') }}
              </el-tag>
              <el-tag v-else-if="row.reconcileState === 'error'" size="small" type="warning">
                {{ $t('nasub.settlements.recError') }}
              </el-tag>
              <el-tag v-else-if="row.reconcileState === 'deferred'" size="small" type="info">
                {{ $t('nasub.settlements.recDeferred') }}
              </el-tag>
              <span v-else class="muted">{{ $t('nasub.settlements.recNone') }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.colGenerated')" prop="generatedName" min-width="90" />
          <el-table-column :label="$t('nasub.settlements.colUpdatedAt')" min-width="150">
            <template #default="{ row }">
              <DateCell :value="row.updatedAt ? row.updatedAt * 1000 : null" />
            </template>
          </el-table-column>
          <template #actions="{ row }">
            <el-button link type="primary" @click="openDetail(row)">{{ $t('nasub.settlements.detail') }}</el-button>
          </template>
          <template #empty>
            <div class="muted">{{ $t('nasub.settlements.emptySupplier') }}</div>
          </template>
          <!-- 窗口合计：当前筛选（全部行）的用量与结算金额 -->
          <template #footer>
            <div v-if="table.total > 0" class="sums">
              <span>{{ $t('nasub.settlements.usageTotal') }}: ${{ money(usageTotal) }}</span>
              <span>{{ $t('nasub.settlements.amountTotal') }}: ${{ money(amountTotal) }}</span>
              <span class="hint">{{ $t('nasub.settlements.sumsHint') }}</span>
            </div>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 逐模型明细（共享组件）：点行上「明细」打开 -->
    <SettlementItemsDialog v-model:visible="detail.visible" :bill="detail.bill" />
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import SettlementItemsDialog from '@/components/nasub/SettlementItemsDialog.vue'
import { useTable } from '@/composables'
import { money } from '@/utils/format'
import {
  listSupplierSettlements, type SupplierItem, type SettlementRow, type SettlementMarkView
} from '@/api/nasub'

/**
 * 「结算」弹窗（供应商管理页行上）：该供应商的日账单——worker 按天按模
 * 型自动出账（折扣取站点推送规则），这里只读：账单日范围过滤、服务端分
 * 页、窗口合计、行上明细展开。每行三口径（本次 / 距上次结算 / 累计总，
 * 服务端实时聚合），弹窗顶部带「上次结算」锚点（结算到哪天、结了多少、
 * 谁标的——结算动作本身在「结算记录」页的行上）。布局沿用旧「结账记录」
 * 弹窗的 ProTable 卡片形态。
 */
const props = defineProps<{ supplier: SupplierItem | null }>()

const visible = defineModel<boolean>('visible')

const { t } = useI18n()

const dialogTitle = computed(() => {
  const who = props.supplier?.username ?? ''
  return who ? `${t('nasub.settlements.supplierTitle')} · ${who}` : t('nasub.settlements.supplierTitle')
})

// ---- 账单日范围（YYYY-MM-DD，含端点；清空 = 全部）----
const range = ref<[string, string] | null>(null)

const usageTotal = ref(0)
const amountTotal = ref(0)
// 结算锚点（上次结算到哪天、结了多少、谁标的）
const mark = ref<SettlementMarkView | null>(null)

const table = useTable<SettlementRow, Record<string, never>>({
  api: async q => {
    const res = await listSupplierSettlements(props.supplier?.id ?? 0, {
      start: range.value?.[0],
      end: range.value?.[1],
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    usageTotal.value = Number(res.data?.usageTotal ?? 0)
    amountTotal.value = Number(res.data?.amountTotal ?? 0)
    mark.value = res.data?.mark ?? null
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({}),
  // 首拉等弹窗真正打开（supplier 就位）再发
  immediate: false
})

// 打开时（含换行重开）重拉：范围重置、回第一页
watch(visible, open => {
  if (open) {
    range.value = null
    void table.search()
  }
})

// ---- 明细弹窗（共享组件，本弹窗自持）----
const detail = reactive<{ visible: boolean; bill: SettlementRow | null }>({ visible: false, bill: null })
function openDetail(row: SettlementRow) {
  detail.bill = row
  detail.visible = true
}
</script>

<style lang="scss" scoped>
.muted { color: var(--el-text-color-secondary); }

.sub-line {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  margin-top: 2px;
}

.mark-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  font-size: 13px;
  margin-bottom: 12px;

  .label { color: var(--el-text-color-secondary); }

  .date { font-weight: 600; }

  .hint {
    color: var(--el-text-color-secondary);
    font-size: 12px;
  }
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
