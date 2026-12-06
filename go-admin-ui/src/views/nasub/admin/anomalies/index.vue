<template>
  <PageContainer>
    <!-- 同步异常：供货管理的后台只读页。台账由 worker 的同步轮写入
         （消耗变少 / 站点模型超出配置，指纹去重），这里只看与筛。 -->
    <AnomaliesPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import AnomaliesPanel from '@/components/nasub/AnomaliesPanel.vue'

// Sync anomalies (supplier module, backend entry): the ledger the worker's
// sync rounds file — quota drops and models beyond the configured scope, one
// row per distinct issue with detection-time snapshots. Its name matches the
// seeded menu (9543), so keep-alive holds it apart from the other entries.
defineOptions({ name: 'NaSubAdminAnomalies' })
</script>
