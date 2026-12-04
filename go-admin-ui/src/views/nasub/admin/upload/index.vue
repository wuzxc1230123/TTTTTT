<template>
  <PageContainer>
    <!-- 上号：供货管理的后台入口。工作台 /portal/upload 直接复用本页组件
         （上传送面板 UploadPanel 按当前路由推导入口侧，结果卡随之回各自的
         渠道管理页） -->
    <UploadPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import UploadPanel from '@/components/nasub/UploadPanel.vue'

// The backend entry of the shared upload panel: same form and push-result
// card as the workspace page. Its name matches the seeded menu (9534), so
// keep-alive holds it apart from the workspace entry, which reuses this very
// component under the portal menu's name.
defineOptions({ name: 'NaSubAdminUpload' })
</script>
