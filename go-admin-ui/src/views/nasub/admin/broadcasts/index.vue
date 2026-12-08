<template>
  <PageContainer>
    <BroadcastPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import BroadcastPanel from '@/components/nasub/BroadcastPanel.vue'

// 播报管理（菜单 9544，NaSubAdminBroadcasts）：配置与运维目录下，全站
// 公告的发布/修改/启停；前台以每日播报弹窗（BroadcastDialog）送达。
defineOptions({ name: 'NaSubAdminBroadcasts' })
</script>
