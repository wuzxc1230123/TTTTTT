<template>
  <!-- 一张账单的逐模型明细：模型 / 用量 / 加权有效折扣 / 结算金额。
       打开即拉、按账单缓存，关窗不清缓存（同账单再看免请求）。 -->
  <el-dialog
    v-model="visible"
    :title="detailTitle"
    width="720px"
    top="10vh"
    append-to-body
    class="ga-dlg"
  >
    <el-table v-loading="loading" :data="items" row-key="modelName" size="small">
      <el-table-column :label="$t('nasub.settlements.colModel')" prop="modelName" min-width="200" show-overflow-tooltip />
      <el-table-column :label="$t('nasub.settlements.colUsage')" min-width="120" align="right">
        <template #default="{ row }">${{ money(row.usageUsd) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.settlements.colRate')" min-width="90" align="right">
        <template #default="{ row }">
          <span :class="{ 'muted': row.rate === 1 }">{{ rateFmt(row.rate) }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.settlements.colAmount')" min-width="120" align="right">
        <template #default="{ row }">${{ money(row.amountUsd) }}</template>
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
  listSettlementItems, listPortalSettlementItems, type SettlementRow, type SettlementItem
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

watch(visible, async open => {
  if (!open || !props.bill) return
  const cached = cache.get(props.bill.id)
  if (cached) {
    items.value = cached
    return
  }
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
})

// 折扣展示：0.1 = 一折的口径直接给小数（与折扣分组页一致）；面值弱化显示
const rateFmt = (rate: number) => (rate > 0 ? rate.toFixed(4).replace(/0+$/, '').replace(/\.$/, '') : '0')
</script>

<style lang="scss" scoped>
.muted { color: var(--el-text-color-secondary); }
</style>
