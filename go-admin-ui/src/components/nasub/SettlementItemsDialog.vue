<template>
  <!-- 一张账单的逐模型明细：模型 / 用量 / 加权有效折扣。账单只承载消耗
       （折扣是出账时冻结的事实），折后的钱要等结算时输入汇率才出现
       （结算金额 = 用量 × 折扣 × 汇率，只存结算单上）。打开即拉、按账单
       缓存，关窗不清缓存（同账单再看免请求）。 -->
  <el-dialog
    v-model="visible"
    :title="detailTitle"
    width="720px"
    top="10vh"
    append-to-body
    class="ga-dlg"
  >
    <el-table v-loading="loading" :data="items" row-key="modelName" size="small">
      <!-- 展开下钻：该模型在此账单日里「站点 × 渠道」的用量明细（请求日志
           聚合；日志保留 30 天，更早的账单展开即提示） -->
      <el-table-column type="expand" width="36">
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
      <el-table-column :label="$t('nasub.settlements.colModel')" prop="modelName" min-width="200" show-overflow-tooltip />
      <el-table-column :label="$t('nasub.settlements.colUsage')" min-width="120" align="right">
        <template #default="{ row }">${{ money(row.usageUsd) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.settlements.colRate')" min-width="90" align="right">
        <template #default="{ row }">
          <span :class="{ 'muted': row.rate === 1 }">{{ rateFmt(row.rate) }}</span>
        </template>
      </el-table-column>
      <template #empty>
        <div class="muted">{{ loading ? '' : $t('nasub.settlements.emptyItems') }}</div>
      </template>
    </el-table>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

import { money } from '@/utils/format'
import {
  listBillUsages, listSettlementItems, listPortalSettlementItems,
  type SettlementBillUsage, type SettlementRow, type SettlementItem
} from '@/api/nasub'

/**
 * 结算账单明细弹窗（共享组件）：总览页、供应商行弹窗与工作台页都拿它看
 * 一张账单的逐模型明细。明细是出账时冻结的账面（Σ明细 = 账单），金额降
 * 序。portal 模式走工作台端点（只能看自己的账单）。
 */
const props = defineProps<{ bill: SettlementRow | null; portal?: boolean }>()

const visible = defineModel<boolean>('visible')

const { t } = useI18n()

const detailTitle = computed(() => {
  if (!props.bill) return t('nasub.settlements.itemsTitle')
  const who = props.bill.username || ''
  const suffix = who && !props.portal ? ` · ${who}` : ''
  return `${t('nasub.settlements.itemsTitle')} · ${props.bill.billDate}${suffix}`
})

const items = ref<SettlementItem[]>([])
const loading = ref(false)
/** 已拉过的账单缓存：billId → 明细（关窗不清，同账单再看免请求）。 */
const cache = new Map<number, SettlementItem[]>()

// ---- 用量下钻：该账单日的「站点 × 渠道 × 模型」明细（随明细同拉、按账
//      单缓存；展开某模型行即看到该模型的渠道构成）----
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
  void loadUsages()
})

// 折扣展示：0.1 = 一折的口径直接给小数（与折扣分组页一致）；面值弱化显示
const rateFmt = (rate: number) => (rate > 0 ? rate.toFixed(4).replace(/0+$/, '').replace(/\.$/, '') : '0')
</script>

<style lang="scss" scoped>
.muted { color: var(--el-text-color-secondary); }

.label-cell { font-family: var(--el-font-family-mono, monospace); }

// 下钻子表在展开行里再缩一级：左右让开主表的展开箭头列
.usage-wrap {
  padding: 4px 12px 8px 36px;

  .usage-table { width: 100%; }

  .usage-empty { padding: 8px 0 4px; font-size: 12px; }
}
</style>
