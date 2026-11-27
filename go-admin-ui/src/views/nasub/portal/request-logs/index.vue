<template>
  <RequestLogsPanel />
</template>

<script setup lang="ts">
// 实时账单（工作台侧）：与后台共用面板（RequestLogsPanel）；供应商只能
// 选到自己的活动渠道（后端按 Caller 授权，下拉接口同样按范围返回）。
import RequestLogsPanel from '@/views/nasub/request-logs/RequestLogsPanel.vue'

defineOptions({ name: 'NaSubPortalRequestLogs' })
</script>
