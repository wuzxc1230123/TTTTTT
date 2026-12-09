<template>
  <PageContainer>
    <SettlementsPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import SettlementsPanel from '@/components/nasub/SettlementsPanel.vue'

// 结算记录（菜单 9651，NaSubAdminSettlements）：配置与运维目录下，全库的
// 日账单——worker 每天按「供应商 × 自然日 × 模型」从请求日志出账，折扣取
// 站点推送规则；本页只读。
defineOptions({ name: 'NaSubAdminSettlements' })
</script>
