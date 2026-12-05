<template>
  <PageContainer>
    <RequestLogsPanel portal />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import RequestLogsPanel from '@/components/nasub/RequestLogsPanel.vue'

// 请求日志（供应商工作台入口）：与后台同一份只读副本、同一个平铺明细页，
// 但可见集由服务端写死为调用者的整个家族——自己名下批次外加子供应商的。
// 组件名与种子菜单一致，keep-alive 才不会和别的入口串页。
defineOptions({ name: 'NaSubPortalRequestLogs' })
</script>
