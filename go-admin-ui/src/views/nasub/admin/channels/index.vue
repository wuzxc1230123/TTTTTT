<template>
  <PageContainer>
    <SuppliesPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import SuppliesPanel from '@/components/nasub/SuppliesPanel.vue'

// 管理端「上号」页改主表视图：一次上号提交一行（上传主表 + 子表渠道汇总），
// 点标识在弹窗里看并管理该批次的渠道。工作台 /portal/channels 仍是渠道
// 平铺列表（ChannelsPanel），两侧语义不同。组件 name 与种子菜单一致
// （keep-alive 依赖）。
defineOptions({ name: 'NaSubAdminChannels' })
</script>
