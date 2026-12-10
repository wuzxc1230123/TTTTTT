<template>
  <PageContainer>
    <AdminRequestLogsPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import AdminRequestLogsPanel from '@/components/nasub/AdminRequestLogsPanel.vue'

// 请求日志（菜单 9595，NaSubAdminLogs）：配置与运维目录下的全局
// 消费明细——一行一条有归属的请求日志。name 与播种菜单一致，
// keep-alive 的 include 按路由名匹配组件名。
defineOptions({ name: 'NaSubAdminLogs' })
</script>
