<template>
  <div class="settlements-panel">
    <!-- 说明条：出账口径（按天按模型、折扣取推送规则）与冻结语义；两个入口
         各说各话（后台全库 / 工作台自己的） -->
    <el-alert type="info" :closable="false" class="hint">
      {{ $t(props.portal ? 'nasub.settlements.hintPortal' : 'nasub.settlements.hint') }}
    </el-alert>

    <!-- 上次结算（结算锚点）：工作台面显示调用者自己的——结算到哪天、结
         了多少、谁标的；后台面每行各自带「结算到」列，不在此处汇总 -->
    <div v-if="props.portal && mark" class="mark-line">
      <span class="label">{{ $t('nasub.settlements.lastSettled') }}:</span>
      <span class="date">{{ mark.settledThrough }}</span>
      <span>${{ money(mark.settledAmount) }}</span>
      <span class="hint">{{ mark.markedByName }} · <DateCell :value="mark.markedAt * 1000" /></span>
    </div>

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id">
          <template #search>
            <!-- 供应商关键字只在后台面有（工作台只有自己的账单，无从收窄） -->
            <el-form-item v-if="!props.portal" :label="$t('nasub.settlements.searchKeyword')">
              <el-input
                v-model="table.query.keyword"
                clearable
                :placeholder="$t('nasub.settlements.keywordPh')"
                @keyup.enter="table.search()"
                @clear="table.search()"
              />
            </el-form-item>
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

          <!-- 供应商列只在后台面有（用户名加粗、昵称作次行） -->
          <el-table-column v-if="!props.portal" :label="$t('nasub.settlements.colSupplier')" min-width="150">
            <template #default="{ row }">
              <div class="name-cell">{{ row.username }}</div>
              <div v-if="row.nickName" class="sub-line">{{ row.nickName }}</div>
            </template>
          </el-table-column>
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
          <!-- 结算到哪天（锚点日）：后台面专列——行日期 ≤ 锚点即已结清 -->
          <el-table-column v-if="!props.portal" :label="$t('nasub.settlements.colSettledThrough')" min-width="100">
            <template #default="{ row }">
              <span v-if="row.settledThrough">{{ row.settledThrough }}</span>
              <span v-else class="muted">{{ $t('nasub.settlements.neverSettled') }}</span>
            </template>
          </el-table-column>
          <!-- 对账读数：本地合计 vs 站点合计（差 > 错 > 让路 > 一致；未核对
               = 对账上线前/冻结已久的旧日子） -->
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
          <el-table-column :label="$t('nasub.settlements.colLogRows')" prop="logRows" min-width="90" align="right" />
          <el-table-column :label="$t('nasub.settlements.colGenerated')" prop="generatedName" min-width="90" />
          <el-table-column :label="$t('nasub.settlements.colUpdatedAt')" min-width="150">
            <template #default="{ row }">
              <DateCell :value="row.updatedAt ? row.updatedAt * 1000 : null" />
            </template>
          </el-table-column>
          <template #actions="{ row }">
            <el-button link type="primary" @click="openDetail(row)">{{ $t('nasub.settlements.detail') }}</el-button>
            <!-- 标记结算（后台面）：结算到本行日期（含）——行已在锚点内则无
                 可结 -->
            <el-button
              v-if="!props.portal"
              link
              type="warning"
              :disabled="!canMark(row)"
              @click="markRow(row)"
            >{{ $t('nasub.settlements.markAction') }}</el-button>
            <!-- 重算该日（后台面）：幂等全量重算，沿用折扣快照——修复扳手 -->
            <el-button
              v-if="!props.portal"
              link
              type="primary"
              @click="recomputeRow(row)"
            >{{ $t('nasub.settlements.recomputeAction') }}</el-button>
          </template>
          <template #empty>
            <div class="muted">{{ $t(props.portal ? 'nasub.settlements.emptyPortal' : 'nasub.settlements.empty') }}</div>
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

    <!-- 逐模型明细（共享组件）：点行上「明细」打开；portal 模式走工作台端点 -->
    <SettlementItemsDialog v-model:visible="detail.visible" :bill="detail.bill" :portal="props.portal" />
  </div>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import SettlementItemsDialog from '@/components/nasub/SettlementItemsDialog.vue'
import { useTable } from '@/composables'
import { money } from '@/utils/format'
import {
  listSettlements, listPortalSettlements, markSettled, recomputeSettlements,
  type SettlementRow, type SettlementMarkView
} from '@/api/nasub'

/**
 * 「结算记录」面板，两个入口共用：后台「结算记录」（/nasub/admin/
 * settlements，配置与运维目录，全库账单）与工作台「结算记录」（/nasub/
 * portal/settlements，渠道目录，调用者自己的账单——供应商与子代理同一
 * 入口，各自一本账，可见面由服务端写死）。账单由 worker 每天按出账主
 * 体 × 自然日 × 模型聚合（折扣取站点推送规则）。每行三口径：本次（本
 * 行）、距上次结算（结算锚点之后的未结合计）、累计总（到本行日为止）
 * ——后两者服务端实时聚合，账单重算改写后跟着对。后台面可「标记结算」：
 * 结算到某行日期（含），锚点行快照该次结算的合计（工作台与供应商弹窗
 * 显示「上次结算」从此而来）；工作台只读。
 */
defineOptions({ name: 'NaSubSettlementsPanel' })

/** portal 模式走 /nasub/portal/…：服务端把可见集写死为调用者。 */
const props = defineProps<{ portal?: boolean }>()

const { t } = useI18n()

// ---- 筛选：账单日范围（含端点，清空 = 全部）；后台面另有供应商关键字 ----
const range = ref<[string, string] | null>(null)

const usageTotal = ref(0)
const amountTotal = ref(0)
// 结算锚点（工作台面显示；后台面每行自带 settledThrough，不在此处）
const mark = ref<SettlementMarkView | null>(null)

const table = useTable<SettlementRow, { keyword?: string }>({
  api: async q => {
    const res = await (props.portal ? listPortalSettlements({
      start: range.value?.[0],
      end: range.value?.[1],
      pageIndex: q.pageIndex, pageSize: q.pageSize
    }) : listSettlements({
      keyword: (q.keyword || '').trim() || undefined,
      start: range.value?.[0],
      end: range.value?.[1],
      pageIndex: q.pageIndex, pageSize: q.pageSize
    }))
    usageTotal.value = Number(res.data?.usageTotal ?? 0)
    amountTotal.value = Number(res.data?.amountTotal ?? 0)
    mark.value = res.data?.mark ?? null
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({ keyword: undefined })
})

// ---- 标记结算（后台面）：结算到本行日期（含）----
function canMark(row: SettlementRow): boolean {
  // 行日期已 ≤ 锚点 = 已结清，无可结
  return !!row.billDate && (!row.settledThrough || row.billDate > row.settledThrough)
}

async function markRow(row: SettlementRow) {
  try {
    await ElMessageBox.confirm(
      t('nasub.settlements.markConfirm', {
        name: row.username || String(row.supplierUserId),
        date: row.billDate,
        amount: `$${money(row.sinceSettleAmount)}`
      }),
      t('nasub.settlements.markTitle'),
      { type: 'warning' }
    )
  } catch {
    // 确认框取消/关闭：不落锚（拒绝要接住，否则 unhandled rejection）
    return
  }
  await markSettled(row.supplierUserId, row.billDate)
  ElMessage.success(t('nasub.settlements.markDone'))
  void table.getList()
}

// ---- 重算该日（后台面）：幂等全量重算，沿用折扣快照（迟到日志只增金
// 额不改单价）；按当前折扣重算是 API 级 reprice 参数，页面上不给——纠正
// 折扣配错是显式动作，走接口/运维面 ----
async function recomputeRow(row: SettlementRow) {
  try {
    await ElMessageBox.confirm(
      t('nasub.settlements.recomputeConfirm', { date: row.billDate }),
      t('nasub.settlements.recomputeTitle'),
      { type: 'warning' }
    )
  } catch {
    // 取消/关闭：不重算（同 markRow 的理由，接住拒绝）
    return
  }
  const res = await recomputeSettlements(row.billDate, false)
  ElMessage.success(t('nasub.settlements.recomputeDone', { n: res.data?.written ?? 0 }))
  void table.getList()
}

// ---- 明细弹窗（共享组件，本面板自持）----
const detail = reactive<{ visible: boolean; bill: SettlementRow | null }>({ visible: false, bill: null })
function openDetail(row: SettlementRow) {
  detail.bill = row
  detail.visible = true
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

.mark-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  font-size: 13px;
  margin: -2px 0 12px;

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
