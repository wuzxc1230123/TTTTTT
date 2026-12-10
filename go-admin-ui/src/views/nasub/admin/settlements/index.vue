<template>
  <PageContainer>
    <AdminSettlementBillsPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import AdminSettlementBillsPanel from '@/components/nasub/AdminSettlementBillsPanel.vue'

// 结算记录（菜单 9651，NaSubAdminSettlements）：管理端查看所有人的日账单。
defineOptions({ name: 'NaSubAdminSettlements' })
</script>
