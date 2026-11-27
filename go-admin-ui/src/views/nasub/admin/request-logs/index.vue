<template>
  <RequestLogsPanel :admin="true" />
</template>

<script setup lang="ts">
// 实时账单（后台侧）：与工作台共用面板（RequestLogsPanel，props.admin
// 分叉），渠道下拉附归属人。菜单 MenuName 必须与本组件名一致（keep-alive）。
import RequestLogsPanel from '@/views/nasub/request-logs/RequestLogsPanel.vue'

defineOptions({ name: 'NaSubAdminRequestLogs' })
</script>
