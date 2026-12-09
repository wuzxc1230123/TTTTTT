<template>
  <PageContainer>
    <SitePanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import SitePanel from '@/components/nasub/SitePanel.vue'

// 站点管理（菜单 9546，NaSubAdminSites）：配置与运维目录下，待对接的
// New API 站点登记簿——添加/编辑/启停/测试连接，禁用的站点不再被推送。
defineOptions({ name: 'NaSubAdminSites' })
</script>
