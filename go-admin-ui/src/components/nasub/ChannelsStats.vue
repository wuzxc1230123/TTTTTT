<template>
  <el-row v-loading="loading" :gutter="16" class="stats-row">
    <el-col :span="settleSpan" :xs="settleSpan">
      <div class="stat-card">
        <div class="stat-label">{{ $t('nasub.portal.statsCount') }}</div>
        <div class="stat-value">{{ count }}</div>
      </div>
    </el-col>
    <el-col :span="settleSpan" :xs="settleSpan">
      <div class="stat-card">
        <div class="stat-label">{{ $t('nasub.portal.statsUsed') }}</div>
        <!-- 5 位小数（与结算页金额口径一致）：测试/小额环境下累计消耗也常在分以下 -->
        <div class="stat-value stat-money">${{ usedDollar.toFixed(5) }}</div>
        <div v-if="stale" class="stat-note">{{ $t('nasub.portal.statsStale') }}</div>
      </div>
    </el-col>
    <el-col v-if="hasSettle" :span="8" :xs="8">
      <div class="stat-card">
        <div class="stat-label">{{ $t('nasub.portal.statsSettle') }}</div>
        <div class="stat-value stat-money">
          ${{ pendingUsd?.toFixed(4) }} <span class="stat-sep">/</span> ${{ settledUsd?.toFixed(4) }}
        </div>
      </div>
    </el-col>
  </el-row>
</template>

<script setup lang="ts">
/**
 * 「我的渠道」与后台渠道管理顶部的统计卡：渠道总数与累计消耗随当前筛选
 * （列表接口的 usage 汇总，快照口径）；待结 / 已结名下全部渠道
 * （GET /nasub/settlements，不随筛选）仅工作台传入——后台没有「名下
 * 结算」概念，不传即不渲染第三张卡，前两张平分整行。口径规范：消耗
 * 2 位、结算 4 位；SUM 失败（stale）显示「暂不可用」而不是 0——那是
 * 结算读的数。
 */
import { computed } from 'vue'

const props = withDefaults(defineProps<{
  count: number
  usedDollar: number
  /** 消耗汇总读失败：数字未知而非 0 */
  stale?: boolean
  /** 待结/已结（工作台专属）：不传则只渲染前两张卡 */
  pendingUsd?: number
  settledUsd?: number
  loading?: boolean
}>(), { stale: false, loading: false, pendingUsd: undefined, settledUsd: undefined })

const hasSettle = computed(() => props.pendingUsd != null && props.settledUsd != null)
const settleSpan = computed(() => (hasSettle.value ? 8 : 12))
</script>

<style lang="scss" scoped>
.stats-row { margin-bottom: 12px; }

.stat-card {
  height: 100%;
  padding: 12px 16px;
  background: var(--ga-bg-container);
  border: 1px solid var(--ga-border-light);
  border-radius: var(--ga-radius);
  box-shadow: var(--ga-shadow-sm);
}

.stat-label {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.6;
}

.stat-value {
  margin-top: 2px;
  font-size: 20px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  color: var(--el-text-color-primary);
}

.stat-money { color: var(--el-color-primary); }

.stat-sep {
  margin: 0 2px;
  color: var(--el-text-color-secondary);
  font-weight: 400;
}

.stat-note {
  margin-top: 2px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.5;
}
</style>
