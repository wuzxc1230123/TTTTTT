<template>
  <PageContainer>
    <!-- 添加供货：共享面板 UploadPanel 的供应商侧入口（后台复刻入口见
         /nasub/admin/upload） -->
    <UploadPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import UploadPanel from '@/components/nasub/UploadPanel.vue'

// The shared upload panel's workspace entry. Its name matches the seeded
// menu (9610), so keep-alive holds it apart from the admin entry, which
// renders the same panel with admin routing.
defineOptions({ name: 'NaSubPortalUpload' })
</script>
