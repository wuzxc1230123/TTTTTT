<template>
  <PageContainer>
    <UploadKeysPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import UploadKeysPanel from '@/components/nasub/UploadKeysPanel.vue'

// 组件名必须与菜单种子的 menu_name（NaSubPortalUploadKeys）一致——
// 前端路由按它挂 keep-alive。
defineOptions({ name: 'NaSubPortalUploadKeys' })
</script>
