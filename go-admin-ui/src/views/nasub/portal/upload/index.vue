<template>
  <!-- 添加供货：整页复用后台「上号」页（/nasub/admin/upload）的实现——
       面板的入口侧按当前路由推导，供应商侧结果卡回工作台「我的渠道」。 -->
  <AdminUploadPage />
</template>

<script setup lang="ts">
import AdminUploadPage from '@/views/nasub/admin/upload/index.vue'

// The workspace entry reuses the admin upload page component verbatim; only
// this shell differs — its name must match the seeded menu (9610), so
// keep-alive holds it apart from the admin entry it wraps.
defineOptions({ name: 'NaSubPortalUpload' })
</script>
