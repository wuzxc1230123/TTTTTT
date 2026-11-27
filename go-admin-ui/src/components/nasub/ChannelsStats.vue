<template>
  <el-row v-loading="loading" :gutter="16" class="stats-row">
    <el-col :span="8" :xs="8">
      <div class="stat-card">
        <div class="stat-label">{{ $t('nasub.portal.statsCount') }}</div>
        <div class="stat-value">{{ count }}</div>
      </div>
    </el-col>
    <el-col :span="8" :xs="8">
      <div class="stat-card">
        <div class="stat-label">{{ $t('nasub.portal.statsUsed') }}</div>
        <div class="stat-value stat-money">${{ usedDollar.toFixed(2) }}</div>
        <div v-if="stale" class="stat-note">{{ $t('nasub.portal.statsStale') }}</div>
      </div>
    </el-col>
    <el-col :span="8" :xs="8">
      <div class="stat-card">
        <div class="stat-label">{{ $t('nasub.portal.statsSettle') }}</div>
        <div class="stat-value stat-money">
          ${{ pendingUsd.toFixed(4) }} <span class="stat-sep">/</span> ${{ settledUsd.toFixed(4) }}
        </div>
        <div class="stat-note">{{ $t('nasub.portal.statsSettleNote') }}</div>
      </div>
    </el-col>
  </el-row>
</template>

<script setup lang="ts">
/**
 * 工作台「我的渠道」顶部的三枚统计卡：渠道总数与累计消耗随当前筛选
 * （列表接口的 usage 汇总，快照口径），待结 / 已结名下全部渠道
 * （GET /nasub/settlements，不随筛选）。口径规范：消耗 2 位、结算 4 位；
 * SUM 失败（stale）显示「暂不可用」而不是 0——那是结算读的数。
 */
withDefaults(defineProps<{
  count: number
  usedDollar: number
  /** 消耗汇总读失败：数字未知而非 0 */
  stale?: boolean
  pendingUsd: number
  settledUsd: number
  loading?: boolean
}>(), { stale: false, loading: false })
</script>

<style lang="scss" scoped>
.stats-row { margin-bottom: 12px; }

.stat-card {
  padding: 12px 16px;
  background: var(--el-fill-color-light);
  border-radius: 4px;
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
