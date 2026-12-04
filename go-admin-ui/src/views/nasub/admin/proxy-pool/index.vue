<template>
  <PageContainer>
    <ProxyPoolPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import ProxyPoolPanel from '@/components/nasub/ProxyPoolPanel.vue'

// 代理池（菜单 9540，NaSubAdminProxyPool）：出口代理集中管理 + 后台心跳
// 保状态（可用/不可用/延迟）。
defineOptions({ name: 'NaSubAdminProxyPool' })
</script>
