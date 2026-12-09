<template>
  <PageContainer>
    <KeysAdminPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import KeysAdminPanel from '@/components/nasub/KeysAdminPanel.vue'

// 密钥管理（菜单 9588，NaSubAdminKeys）：配置与运维目录下，全部供应商的
// 提交清单——归属人随行的推进计数与用量，渠道任务明细与请求日志可查，
// 运维（停启/撤下/重推/测试）语义与工作台一致，对账轮异步下发站点。
defineOptions({ name: 'NaSubAdminKeys' })
</script>
