<template>
  <PageContainer>
    <DiscountGroupPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import DiscountGroupPanel from '@/components/nasub/DiscountGroupPanel.vue'

// 折扣分组（菜单 9572，NaSubAdminDiscountGroups）：配置与运维目录下，
// 命名的逐模型折扣目录——添加/改名/启停，行内「明细」看渠道类型 × 模型 ×
// 折扣并整批编辑（后保存者为准）。
defineOptions({ name: 'NaSubAdminDiscountGroups' })
</script>
