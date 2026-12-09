<template>
  <PageContainer>
    <ChannelsAdminPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import ChannelsAdminPanel from '@/components/nasub/ChannelsAdminPanel.vue'

// 渠道管理（菜单 9593，NaSubAdminChannels）：配置与运维目录下，跨提交
// 跨站点的全局渠道清单——每行带所属提交指回密钥管理页；只读 + 渠道测试
// （真实模型调用），下线/重推是密钥级操作，留在密钥管理页按提交下发。
defineOptions({ name: 'NaSubAdminChannels' })
</script>
