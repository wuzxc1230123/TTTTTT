<template>
  <PageContainer>
    <RequestLogsPanel portal />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import RequestLogsPanel from '@/components/nasub/RequestLogsPanel.vue'

// 请求日志（供应商工作台入口）：与后台同一份只读副本，但归属由服务端写死
// 为调用者本人——这里只出现自己名下批次的消费日志。组件名与种子菜单一致，
// keep-alive 才不会和别的入口串页。
defineOptions({ name: 'NaSubPortalRequestLogs' })
</script>
