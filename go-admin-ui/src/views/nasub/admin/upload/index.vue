<template>
  <PageContainer>
    <!-- 上号：共享面板 UploadPanel 的后台入口（供货管理），供应商侧入口
         见 /portal/upload -->
    <UploadPanel admin />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import UploadPanel from '@/components/nasub/UploadPanel.vue'

// The backend entry of the shared upload panel: same form and push-result
// card as the workspace page, proof enforced server-side for admins
// (suppliers stay exempt). Its name matches the seeded menu, so keep-alive
// holds it apart from the workspace entry.
defineOptions({ name: 'NaSubAdminUpload' })
</script>
