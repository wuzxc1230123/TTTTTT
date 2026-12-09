<template>
  <PageContainer>
    <RequestLogsPanel portal />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import RequestLogsPanel from '@/components/nasub/RequestLogsPanel.vue'

// 请求日志（菜单 9587，NaSubPortalRequestLogs）：工作台「渠道」目录下的
// 家族消费明细——供应商看自己 + 名下子供应商，子供应商只看自己。name
// 与播种菜单一致，keep-alive 的 include 按路由名匹配组件名。
defineOptions({ name: 'NaSubPortalRequestLogs' })
</script>
