<template>
  <!-- 供应商行上的「结算」弹窗（两段式，家族口径）：先勾未结账单（该供
       应商与名下子供应商的账单一起出，行上带归属；一次结算只收一家归属，
       子供应商的账落它自己的结算单），再弹「确认结算」——汇率 + 逐模型子
       表预览（结算金额 = 汇率 × 用量 × 折扣，随汇率联动）+ 可手改的结算
       金额 + 备注，确认落结算单（母表 + 子表）。已结行禁勾、可点开结算单
       详情。「结算日志」页签按家族列双方的单，行上可改汇率/金额/备注。 -->
  <el-dialog
    v-model="visible"
    :title="dialogTitle"
    width="860px"
    top="6vh"
    append-to-body
    class="ga-dlg"
  >
    <!-- 上次结算（最近一张结算单摘要）：结算到哪天、结了多少、谁结的；点开
         看母表 + 关联账单 + 子表 -->
    <div v-if="lastOrder" class="mark-line">
      <span class="label">{{ $t('nasub.settlements.lastSettled') }}:</span>
      <span class="date">{{ lastOrder.settledThrough }}</span>
      <span class="amount">¥{{ formatCny(lastOrder.amount) }}</span>
      <span class="hint">{{ lastOrder.createdByName }} · <DateCell :value="lastOrder.createdAt * 1000" /></span>
      <el-button link type="primary" @click="openOrder(lastOrder.id)">
        {{ $t('nasub.settlements.viewOrder') }}
      </el-button>
    </div>

    <el-tabs v-model="activeTab" class="settle-tabs">
      <!-- 账单页签：勾未结账单做结算（card 关掉：勾选列只在表格形态里有，
           移动卡片形态没有 selection 列的概念，结算入口也就不在手机上开） -->
      <el-tab-pane :label="$t('nasub.settlements.tabBills')" name="bills">
        <el-row :gutter="16">
          <el-col :span="24" :xs="24">
            <ProTable :table="table" row-key="id" :card="false">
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

              <!-- 勾选列：只有未结行可勾（已结行禁用——别把结过的账再结一遍）；
                   归属列家族口径随行（该供应商与名下子供应商的账单一起出） -->
              <el-table-column type="selection" :selectable="canSelect" width="45" />
              <el-table-column :label="$t('nasub.settlements.colSupplier')" min-width="110" show-overflow-tooltip>
                <template #default="{ row }">
                  <span>{{ row.username || '—' }}</span>
                </template>
              </el-table-column>
              <el-table-column :label="$t('nasub.settlements.colBillDate')" prop="billDate" min-width="110" />
              <el-table-column :label="$t('nasub.settlements.colUsage')" min-width="120" align="right">
                <template #default="{ row }">${{ money(row.usageUsd) }}</template>
              </el-table-column>
              <el-table-column :label="$t('nasub.settlements.colStatus')" min-width="150">
                <template #default="{ row }">
                  <template v-if="row.settled">
                    <el-tag size="small" type="success">{{ $t('nasub.settlements.statusSettled') }}</el-tag>
                    <span class="settled-amount">¥{{ formatCny(row.settlementAmount) }}</span>
                  </template>
                  <el-tag v-else size="small" type="info">{{ $t('nasub.settlements.statusUnsettled') }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column :label="$t('nasub.settlements.colUpdatedAt')" min-width="150">
                <template #default="{ row }">
                  <DateCell :value="row.updatedAt ? row.updatedAt * 1000 : null" />
                </template>
              </el-table-column>
              <template #actions="{ row }">
                <el-button v-if="row.settled" link type="primary" @click="openOrder(row.settlementId)">
                  {{ $t('nasub.settlements.viewOrder') }}
                </el-button>
                <el-button link type="primary" @click="openDetail(row)">{{ $t('nasub.settlements.detail') }}</el-button>
              </template>
              <template #empty>
                <div class="muted">{{ $t('nasub.settlements.emptySupplier') }}</div>
              </template>
              <!-- 窗口合计 + 勾选合计与「结算选中」入口 -->
              <template #footer>
                <div v-if="table.total > 0" class="sums">
                  <span>{{ $t('nasub.settlements.usageTotal') }}: ${{ money(usageTotal) }}</span>
                  <span class="hint">{{ $t('nasub.settlements.sumsHint') }}</span>
                  <span class="spacer" />
                  <span v-if="selection.length" class="picked">
                    {{ $t('nasub.settlements.pickedSummary', {
                      n: selection.length,
                      usage: money(selection.reduce((s, r) => s + r.usageUsd, 0))
                    }) }}
                  </span>
                  <el-button
                    type="primary"
                    size="small"
                    :disabled="!selection.length"
                    @click="openSettleForm"
                  >{{ $t('nasub.settlements.settleAction') }}</el-button>
                </div>
              </template>
            </ProTable>
          </el-col>
        </el-row>
      </el-tab-pane>

      <!-- 结算日志页签：家族口径（该供应商 + 名下子供应商的单一起列，行上
           带归属），行上「明细」弹窗看母表 + 关联账单 + 子表并可修改备注/
           汇率/结算金额。lazy：首次切到才挂载拉数；key 随供应商重建（换行
           重开不串数据） -->
      <el-tab-pane :label="$t('nasub.settlements.tabOrders')" name="orders" lazy>
        <SettlementOrdersPanel :key="supplierKey" :supplier-id="supplier?.id" include-subs />
      </el-tab-pane>
    </el-tabs>

    <!-- 确认结算（第二段）：汇率 + 逐模型子表预览（结算金额 = 汇率 × 用量 ×
         折扣，随汇率联动）+ 可手改的结算金额 + 备注 -->
    <el-dialog
      v-model="settleForm.visible"
      :title="$t('nasub.settlements.settleFormTitle')"
      width="720px"
      top="8vh"
      append-to-body
      :close-on-click-modal="false"
      class="ga-dlg"
    >
      <div v-loading="itemsLoading">
        <div class="picked-line">
          {{ $t('nasub.settlements.pickedLine', {
            n: picked.length,
            usage: money(picked.reduce((s, r) => s + r.usageUsd, 0))
          }) }}
        </div>
        <el-form ref="settleFormRef" :model="settleForm" :rules="settleRules" label-width="auto">
          <el-form-item :label="$t('nasub.settlements.rateLabel')" prop="exchangeRate">
            <el-input-number
              v-model="settleForm.exchangeRate"
              :min="0.0001"
              :precision="4"
              :step="0.1"
              :controls="false"
              class="rate-input"
              :placeholder="$t('nasub.settlements.ratePh')"
            />
            <span class="form-hint">{{ $t('nasub.settlements.rateHint') }}</span>
          </el-form-item>
          <el-form-item :label="$t('nasub.settlements.amountLabel')" prop="amount">
            <!-- @change 只在用户动输入时触发：手改过就不再跟随汇率联动（金
                 额可改是口径的一部分），预填不受影响 -->
            <el-input-number
              v-model="settleForm.amount"
              :min="0"
              :precision="6"
              :controls="false"
              class="rate-input"
              @change="amountTouched = true"
            />
            <span class="form-hint">{{ $t('nasub.settlements.computedHint', { v: formatCny(computedTotal) }) }}</span>
          </el-form-item>
          <el-form-item :label="$t('nasub.settlements.remarkLabel')" prop="remark">
            <el-input
              v-model="settleForm.remark"
              type="textarea"
              :rows="2"
              :maxlength="512"
              show-word-limit
              :placeholder="$t('nasub.settlements.remarkPh')"
            />
          </el-form-item>
        </el-form>

        <!-- 逐模型子表预览：模型 / 用量 / 折扣 / 汇率 / 结算金额（汇率改时
             联动重算）；合计 = Σ ——结算金额预填的来源 -->
        <div class="section-title">{{ $t('nasub.settlements.orderItems') }}</div>
        <el-table :data="previewRows" row-key="modelName" size="small">
          <el-table-column :label="$t('nasub.settlements.colModel')" prop="modelName" min-width="200" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.settlements.colUsage')" min-width="110" align="right">
            <template #default="{ row }">${{ money(row.usageUsd) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.colRate')" min-width="90" align="right">
            <template #default="{ row }">
              <span :class="{ 'muted': row.rate === 1 }">{{ rateFmt(row.rate) }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.rateLabel')" min-width="90" align="right">
            <template #default>{{ settleForm.exchangeRate || '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.amountLabel')" min-width="120" align="right">
            <template #default="{ row }">¥{{ formatCny(row.usageUsd * row.rate * (settleForm.exchangeRate || 0)) }}</template>
          </el-table-column>
        </el-table>
      </div>
      <template #footer>
        <el-button @click="settleForm.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button
          type="primary"
          :loading="settling"
          :disabled="!selection.length || itemsLoading"
          @click="submitSettle"
        >{{ $t('nasub.settlements.settleConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- 逐模型明细（共享组件）：点行上「明细」打开 -->
    <SettlementItemsDialog v-model:visible="detail.visible" :bill="detail.bill" />

    <!-- 结算单详情（母表 + 关联账单 + 子表，后台可修改汇率/金额/备注）：
         上次结算行与已结行都指过来 -->
    <SettlementOrderDialog
      v-model:visible="orderDlg.visible"
      :order-id="orderDlg.id"
      editable
      @updated="refresh"
    />
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { FormInstance, FormRules } from 'element-plus'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import SettlementItemsDialog from '@/components/nasub/SettlementItemsDialog.vue'
import SettlementOrderDialog from '@/components/nasub/SettlementOrderDialog.vue'
import SettlementOrdersPanel from '@/components/nasub/SettlementOrdersPanel.vue'
import { useTable } from '@/composables'
import { money, formatCny } from '@/utils/format'
import {
  listSupplierSettlements, listSettlementItems, createSettlement,
  type SupplierItem, type SettlementRow, type SettlementOrderView, type SettlementItem
} from '@/api/nasub'

/**
 * 「结算」弹窗（供应商管理页行上）：该供应商的结算工作台，两个页签——
 * 「账单」（勾未结账单做结算）与「结算日志」（只显示已结算的数据：该供
 * 应商的结算单清单，行上「明细」弹窗查看全部明细并修改备注/汇率/结算金
 * 额）。账单由 worker 按天按模型自动出账（折扣当场取站点推送规则），只承
 * 载消耗；「结算」两段式——第一段勾选未结账单（已结行禁勾、可点开结算
 * 单），第二段「确认结算」：输入汇率，逐模型子表预览结算金额（= 汇率 ×
 * 用量 × 折扣，随汇率联动），结算金额预填计算合计、可手改（人工调整与计
 * 算值的差只体现为母表金额与子表 Σ 的差），带备注；确认落一张结算单（母
 * 表 + 子表），覆盖账单回填 settlement_id（重算不动）。顶部「上次结算」是
 * 最近一张结算单的摘要。弹窗自持结算单详情弹窗（后台可修改汇率/金额/
 * 备注）。
 */
const props = defineProps<{
  supplier: SupplierItem | null
  /** 打开时落的页签：供应商行上「结算单」入口直落订单页签（默认账单页） */
  initialTab?: 'bills' | 'orders'
}>()

const visible = defineModel<boolean>('visible')

const { t } = useI18n()

// ---- 页签：打开回到指定页签（供应商行上「结算单」入口直落订单页签，
//      默认账单页；结算日志懒加载、随供应商重建）----
const activeTab = ref<'bills' | 'orders'>('bills')
const supplierKey = computed(() => props.supplier?.id ?? 0)

const dialogTitle = computed(() => {
  const who = props.supplier?.username ?? ''
  return who ? `${t('nasub.settlements.supplierTitle')} · ${who}` : t('nasub.settlements.supplierTitle')
})

// ---- 账单日范围（YYYY-MM-DD，含端点；清空 = 全部）----
const range = ref<[string, string] | null>(null)

const usageTotal = ref(0)
// 最近一张结算单（「上次结算」摘要 + 结算表单的汇率预填）
const lastOrder = ref<SettlementOrderView | null>(null)

const table = useTable<SettlementRow, Record<string, never>>({
  api: async q => {
    const res = await listSupplierSettlements(props.supplier?.id ?? 0, {
      start: range.value?.[0],
      end: range.value?.[1],
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    usageTotal.value = Number(res.data?.usageTotal ?? 0)
    lastOrder.value = res.data?.lastOrder ?? null
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({}),
  // 首拉等弹窗真正打开（supplier 就位）再发
  immediate: false
})

// 勾选：只有未结行可勾（el-table 的 selection 状态由 ProTable 内层表格
// 接进 useTable；换页/刷新时自动清空）
const selection = computed(() => table.selection)
const canSelect = (row: SettlementRow) => !row.settled

// 打开时（含换行重开）重拉：范围重置、回第一页、页签回到入口指定的页签
watch(visible, open => {
  if (open) {
    range.value = null
    activeTab.value = props.initialTab ?? 'bills'
    void table.search()
  }
})

async function refresh() {
  await table.getList()
}

// ---- 明细弹窗（共享组件，本弹窗自持）----
const detail = reactive<{ visible: boolean; bill: SettlementRow | null }>({ visible: false, bill: null })
function openDetail(row: SettlementRow) {
  detail.bill = row
  detail.visible = true
}

// ---- 结算单详情弹窗（上次结算行 / 已结行指过来；改完刷新账单面）----
const orderDlg = reactive<{ visible: boolean; id: number | null }>({ visible: false, id: null })
function openOrder(id: number) {
  orderDlg.id = id
  orderDlg.visible = true
}

// ---- 第二段：确认结算（汇率 + 子表预览 + 可改金额 + 备注）----
interface PreviewRow {
  modelName: string
  usageUsd: number
  rate: number
}

const settleFormRef = ref<FormInstance>()
const settleForm = reactive<{
  visible: boolean; exchangeRate: number | undefined; amount: number | undefined; remark: string
}>({ visible: false, exchangeRate: undefined, amount: undefined, remark: '' })
// 本次结算的归属人（勾选账单的 supplierUserId——家族清单里可能是名下子
// 供应商，各自的账落各自的结算单）
const settleSupplierId = ref<number>(0)
// 勾选的账单快照：结算表单打开期间以它为准（第二段里表格刷新/换页清空
// selection 不影响已开的表单；提交也按它发）
const picked = ref<SettlementRow[]>([])
const previewRows = ref<PreviewRow[]>([])
const itemsLoading = ref(false)
const settling = ref(false)
// 金额是否被手改：没改前跟着汇率联动重算的合计走，改过就尊重手改值
const amountTouched = ref(false)

const settleRules: FormRules = {
  exchangeRate: [
    { required: true, message: () => t('nasub.settlements.rules.rateRequired'), trigger: 'blur' },
    { validator: (_rule, value: number, callback) => {
      if (!value || value <= 0) callback(new Error(t('nasub.settlements.rules.ratePositive')))
      else callback()
    }, trigger: 'blur' }
  ],
  amount: [
    { validator: (_rule, value: number, callback) => {
      if (value === undefined || value === null || value < 0) callback(new Error(t('nasub.settlements.rules.amountNotNegative')))
      else callback()
    }, trigger: 'blur' }
  ]
}

// 计算合计（Σ 汇率 × 用量 × 折扣）：金额预填的来源，也是「手改 vs 计算」
// 的对照口径
const computedTotal = computed(() =>
  previewRows.value.reduce((sum, it) => sum + it.usageUsd * it.rate * (settleForm.exchangeRate || 0), 0)
)

// 没手改金额前，合计随汇率联动刷新预填（六位小数量化，与后端落库同口径）
watch(computedTotal, v => {
  if (!amountTouched.value) settleForm.amount = Number(v.toFixed(6))
})

async function openSettleForm() {
  if (!selection.value.length) return
  // 家族口径的清单里跨归属勾选会结出混账单：一次结算只收一家归属（子供
  // 应商各有自己的账本与结算单，按归属各自落单）
  const owners = new Set(selection.value.map(r => r.supplierUserId))
  if (owners.size > 1) {
    ElMessage.warning(t('nasub.settlements.settleOwnerMix'))
    return
  }
  picked.value = [...selection.value]
  // 结算以归属人名义落单（子供应商的账落子供应商自己的结算单）
  settleSupplierId.value = picked.value[0].supplierUserId
  // 汇率预填上次结算的（没有就空着等手输）
  settleForm.exchangeRate = lastOrder.value?.exchangeRate || undefined
  settleForm.amount = undefined
  settleForm.remark = ''
  amountTouched.value = false
  settleForm.visible = true
  settleFormRef.value?.clearValidate()
  await loadPreview()
}

// 拉所选账单的逐模型明细并聚合（模型 → Σ用量、加权折扣）；同一批账单重
// 开表单只拉一次
async function loadPreview() {
  itemsLoading.value = true
  previewRows.value = []
  try {
    const itemsPerBill = await Promise.all(picked.value.map(bill => listSettlementItems(bill.id)))
    type agg = { usage: number, weighted: number }
    const aggOf = new Map<string, agg>()
    for (const items of itemsPerBill) {
      for (const it of (items.data ?? []) as SettlementItem[]) {
        const a = aggOf.get(it.modelName) ?? { usage: 0, weighted: 0 }
        a.usage += it.usageUsd
        a.weighted += it.usageUsd * it.rate
        aggOf.set(it.modelName, a)
      }
    }
    // 折后基数降序（结多少钱的模型排前面），次序模型名稳定
    previewRows.value = [...aggOf.entries()]
      .map(([modelName, a]) => ({
        modelName,
        usageUsd: a.usage,
        rate: a.usage > 0 ? a.weighted / a.usage : 0
      }))
      .sort((x, y) => (y.usageUsd * y.rate) - (x.usageUsd * x.rate) ||
        x.modelName.localeCompare(y.modelName))
  } catch {
    // 拦截器已上报；空预览照旧展示，确认按钮可用（后端按账单事实构建子表）
  } finally {
    itemsLoading.value = false
  }
}

async function submitSettle() {
  if (!props.supplier || !picked.value.length) return
  // 先进 loading 再校验：validate 是异步的，等它回来才亮 loading 的话，
  // 连点两下会发出两笔结算——第一笔落单、第二笔撞上后端的并发守卫报
  // 「抢先结掉」。按钮从点击这一刻起就不可再点。
  settling.value = true
  try {
    const valid = await settleFormRef.value?.validate().catch(() => false)
    if (!valid || !settleForm.exchangeRate) return
    await createSettlement(settleSupplierId.value || props.supplier!.id, {
      billIds: picked.value.map(r => r.id),
      exchangeRate: settleForm.exchangeRate,
      amount: settleForm.amount ?? 0,
      remark: settleForm.remark.trim() || undefined
    })
    ElMessage.success(t('nasub.settlements.settleOk'))
    settleForm.visible = false
    await refresh()
  } finally {
    settling.value = false
  }
}

// 折扣展示：0.1 = 一折的口径直接给小数（与折扣分组页一致）；面值弱化显示
const rateFmt = (rate: number) => (rate > 0 ? rate.toFixed(4).replace(/0+$/, '').replace(/\.$/, '') : '0')
</script>

<style lang="scss" scoped>
.muted { color: var(--el-text-color-secondary); }

// 页签占掉一行高度，遮掉弹窗默认的上下留白让表格顶上来
.settle-tabs {
  :deep(.el-tabs__header) { margin-bottom: 8px; }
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
  align-items: center;
  gap: 16px;
  font-size: 13px;
  padding: 6px 2px;

  .hint {
    color: var(--el-text-color-secondary);
    font-size: 12px;
  }

  .spacer { flex: 1; }

  .picked { color: var(--el-color-primary); }
}

.picked-line {
  font-size: 13px;
  margin-bottom: 12px;
}

.section-title {
  font-weight: 600;
  font-size: 13px;
  margin: 12px 0 8px;
}

.rate-input { width: 200px; }

.form-hint {
  margin-left: 12px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
</style>
