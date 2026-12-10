<template>
  <!-- 一张账单的明细：**子母表**。母表一行一个消耗发生者（供应商 / 子供应
       商）——谁的量谁认，用量与折后金额是各自账号的合计；展开子表是「模
       型 → 用量（美元） → 折扣」的逐模型构成。合并口径下子供应商的消耗已
       并进持账供应商的账单，这里按消耗者署名拆回各自成组，对账才看得出
       每个账号的构成。账面是出账时冻结的事实（Σ明细 = 账单）；折后的钱要
       等结算时输入汇率才出现（结算金额 = 用量 × 折扣 × 汇率，只存结算单
       上）。打开即拉、按账单缓存。管理端子表另有「站点 × 渠道」展开下钻；
       日志超出保留期（聚合为空）回落平铺明细。 -->
  <el-dialog
    v-model="visible"
    :title="detailTitle"
    width="720px"
    top="10vh"
    append-to-body
    class="ga-dlg"
  >
    <!-- 已结行带覆盖结算单的母表口径：这次结算落了多少、按什么汇率、
         留了什么话（明细本身是账单事实，钱与备注只存结算单上） -->
    <el-descriptions v-if="props.bill?.settled" :column="2" :label-width="100" size="small" border class="settle-info">
      <el-descriptions-item :label="$t('nasub.settlements.colSettleAmount')">
        <span class="amount">¥{{ formatCny(props.bill.settlementAmount) }}</span>
      </el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.settlements.colExchangeRate')">
        {{ props.bill.exchangeRate }}
      </el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.settlements.remarkLabel')" :span="2">
        <span v-if="props.bill.remark" class="remark">{{ props.bill.remark }}</span>
        <span v-else class="muted">—</span>
      </el-descriptions-item>
    </el-descriptions>

    <!-- ---- 子母表：有署名拆行（工作台合并账单）---- -->
    <template v-if="masterRows.length">
      <el-table
        v-loading="loading"
        :data="masterRows"
        row-key="key"
        size="small"
      >
        <el-table-column type="expand" width="36">
          <template #default="{ row }">
            <div class="usage-wrap">
              <el-table :data="row.items" size="small" class="usage-table">
                <el-table-column :label="$t('nasub.settlements.colModel')" prop="modelName" min-width="180" show-overflow-tooltip />
                <el-table-column :label="$t('nasub.settlements.colUsage')" min-width="130" align="right">
                  <template #default="{ row: it }">${{ money(it.usageUsd) }}</template>
                </el-table-column>
                <el-table-column :label="$t('nasub.settlements.colRate')" min-width="90" align="right">
                  <template #default="{ row: it }">
                    <span :class="{ muted: it.rate === 1 }">{{ rateFmt(it.rate) }}</span>
                  </template>
                </el-table-column>
              </el-table>
            </div>
          </template>
        </el-table-column>
        <el-table-column :label="$t('nasub.settlements.colSupplier')" min-width="200">
          <template #default="{ row }">
            <span class="label-cell">{{ row.name }}</span>
            <el-tag v-if="!row.isHolder" size="small" type="warning" class="sub-tag">
              {{ $t('nasub.settlements.subTag') }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="$t('nasub.settlements.colUsage')" min-width="130" align="right">
          <template #default="{ row }">${{ money(row.usageUsd) }}</template>
        </el-table-column>
        <template #empty>
          <div class="muted">{{ loading ? '' : $t('nasub.settlements.emptyItems') }}</div>
        </template>
      </el-table>
      <div class="group-foot">
        <span class="label">{{ $t('nasub.settlements.itemsSum') }}:</span>
        <span>{{ $t('nasub.settlements.colUsage') }} ${{ money(props.bill?.usageUsd ?? 0) }}</span>
        <span class="muted">·</span>
        <span>{{ $t('nasub.settlements.itemsSumAmount') }} ${{ money(props.bill?.amountUsd ?? 0) }}</span>
      </div>
    </template>

    <!-- ---- 平铺（后台面 / 日志超保留期的回落）：模型明细 + 站点×渠道展开下钻 ---- -->
    <template v-else>
      <el-table v-loading="loading" :data="items" row-key="modelName" size="small">
        <el-table-column v-if="!portal" type="expand" width="36">
          <template #default="{ row }">
            <div v-loading="usageLoading" class="usage-wrap">
              <el-table :data="usagesOf(row.modelName)" size="small" class="usage-table">
                <el-table-column :label="$t('nasub.uploadKeys.colSite')" prop="siteName" min-width="110" show-overflow-tooltip />
                <el-table-column :label="$t('nasub.uploadKeys.colChannelName')" min-width="160" show-overflow-tooltip>
                  <template #default="{ row: u }">
                    <span v-if="u.channelName" class="label-cell">{{ u.channelName }}</span>
                    <span v-else class="muted">—</span>
                  </template>
                </el-table-column>
                <el-table-column :label="$t('nasub.settlements.colModel')" prop="modelName" min-width="130" show-overflow-tooltip />
                <el-table-column :label="$t('nasub.settlements.colReqCount')" prop="requests" width="90" />
                <el-table-column :label="$t('nasub.settlements.colUsage')" min-width="110" align="right">
                  <template #default="{ row: u }">${{ money(u.usageUsd) }}</template>
                </el-table-column>
              </el-table>
              <div v-if="!usageLoading && !usagesOf(row.modelName).length" class="muted usage-empty">
                {{ $t('nasub.settlements.usageEmpty') }}
              </div>
            </div>
          </template>
        </el-table-column>
        <el-table-column :label="$t('nasub.settlements.colModel')" prop="modelName" min-width="220" show-overflow-tooltip />
        <el-table-column :label="$t('nasub.settlements.colUsage')" min-width="140" align="right">
          <template #default="{ row }">${{ money(row.usageUsd) }}</template>
        </el-table-column>
        <el-table-column :label="$t('nasub.settlements.colRate')" min-width="110" align="right">
          <template #default="{ row }">
            <span :class="{ 'muted': row.rate === 1 }">{{ rateFmt(row.rate) }}</span>
          </template>
        </el-table-column>
        <template #empty>
          <div class="muted">{{ loading ? '' : $t('nasub.settlements.emptyItems') }}</div>
        </template>
      </el-table>
    </template>

    <div v-if="masterRows.length" class="space-none">&nbsp;</div>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

import { money, formatCny } from '@/utils/format'
import {
  listBillUsages, listSettlementItems, listPortalSettlementItems,
  type SettlementBillUsage, type SettlementRow, type SettlementItem
} from '@/api/nasub'

/**
 * 结算账单明细弹窗（共享组件）：总览页、供应商行弹窗与工作台页都拿它看
 * 一张账单的明细。portal 模式走工作台端点（只能看自己的账单），明细按消
 * 耗发生者拆行 → 前端渲染成子母表（母行 = 供应商合计，子行 = 逐模型）。
 */
const props = defineProps<{ bill: SettlementRow | null; portal?: boolean }>()

const visible = defineModel<boolean>('visible')

const { t } = useI18n()

const detailTitle = computed(() => {
  if (!props.bill) return t('nasub.settlements.itemsTitle')
  return `${t('nasub.settlements.itemsTitle')} · ${props.bill.billDate}`
})

const items = ref<SettlementItem[]>([])
const loading = ref(false)
/** 已拉过的账单缓存：billId → 明细（关窗不清，同账单再看免请求）。 */
const cache = new Map<number, SettlementItem[]>()

// ---- 子母表：母行 = 消耗发生者（供应商在前），子行 = 逐模型。合并口径
//      下子供应商的消耗在账单里并进了供应商，这里按署名拆回各自成组——
//      每个账号的量各自可见，合计仍等账单。----
interface MasterRow {
  key: string
  name: string
  isHolder: boolean
  usageUsd: number
  items: SettlementItem[]
}

const masterRows = computed<MasterRow[]>(() => {
  const rows = items.value
  if (!rows.some(it => (it.ownerUserId ?? 0) > 0)) return []
  const holder = props.bill?.supplierUserId ?? 0
  const map = new Map<number, MasterRow>()
  const order: number[] = []
  for (const it of rows) {
    const oid = it.ownerUserId ?? 0
    let g = map.get(oid)
    if (!g) {
      g = {
        key: String(oid), name: it.ownerName || String(oid), isHolder: oid === holder,
        usageUsd: 0, items: []
      }
      map.set(oid, g)
      order.push(oid)
    }
    g.items.push(it)
    g.usageUsd += it.usageUsd
  }
  const out = order.map(oid => map.get(oid)!)
  for (const g of out) {
    g.usageUsd = Number(g.usageUsd.toFixed(6))
  }
  return out
})

// ---- 用量下钻（仅管理端拉取）：该账单日的「站点 × 渠道 × 模型」明细
//      （随明细同拉、按账单缓存；展开某模型行即看到该模型的渠道构成）----
const showUsage = computed(() => !props.portal)
const usages = ref<SettlementBillUsage[]>([])
const usageLoadedFor = ref<number | null>(null)
const usageLoading = ref(false)
const usageCache = new Map<number, SettlementBillUsage[]>()

const usagesOf = (modelName: string) => usages.value.filter(u => u.modelName === modelName)

async function loadUsages() {
  if (!props.bill || usageLoadedFor.value === props.bill.id) return
  const cached = usageCache.get(props.bill.id)
  if (cached) {
    usages.value = cached
    usageLoadedFor.value = props.bill.id
    return
  }
  usageLoading.value = true
  try {
    const res = await listBillUsages(props.bill.id, !!props.portal)
    usages.value = res.data ?? []
    usageCache.set(props.bill.id, usages.value)
    usageLoadedFor.value = props.bill.id
  } catch {
    // 拦截器已上报；下钻空表照旧（旧账单超出日志保留期属正常）
  } finally {
    usageLoading.value = false
  }
}

watch(visible, async open => {
  if (!open || !props.bill) return
  const cached = cache.get(props.bill.id)
  if (cached) {
    items.value = cached
  } else {
    loading.value = true
    items.value = []
    try {
      const api = props.portal ? listPortalSettlementItems : listSettlementItems
      const res = await api(props.bill.id)
      items.value = res.data ?? []
      cache.set(props.bill.id, items.value)
    } catch {
      // 拦截器已上报；空表照旧展示，用户可关窗重开重试
    } finally {
      loading.value = false
    }
  }
  if (showUsage.value) void loadUsages()
})

// 折扣展示：0.1 = 一折的口径直接给小数（与折扣分组页一致）；面值弱化显示
const rateFmt = (rate: number) => (rate > 0 ? rate.toFixed(4).replace(/0+$/, '').replace(/\.$/, '') : '0')
</script>

<style lang="scss" scoped>
.muted { color: var(--el-text-color-secondary); }

.settle-info {
  margin-bottom: 12px;

  :deep(.el-descriptions__table) { table-layout: fixed; }
  .amount { font-weight: 600; color: var(--el-color-primary); }
  .remark { white-space: pre-wrap; overflow-wrap: anywhere; }
}

.label-cell { font-family: var(--el-font-family-mono, monospace); }

.sub-tag { margin-left: 8px; }

.group-foot {
  display: flex;
  align-items: baseline;
  justify-content: flex-end;
  gap: 8px;
  padding: 10px 2px 2px;
  font-size: 13px;

  .label { color: var(--el-text-color-secondary); }
}

.space-none { line-height: 0; font-size: 0; }

// 下钻子表在展开行里再缩一级：左右让开主表的展开箭头列（仅管理端）
.usage-wrap {
  padding: 4px 12px 8px 36px;

  .usage-table { width: 100%; }

  .usage-empty { padding: 8px 0 4px; font-size: 12px; }
}
</style>
