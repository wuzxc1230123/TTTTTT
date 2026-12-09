<template>
  <PageContainer>
    <ChannelTypePanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import ChannelTypePanel from '@/components/nasub/ChannelTypePanel.vue'

// 渠道分类管理（菜单 9576，NaSubAdminChannelTypes）：配置与运维目录下，
// nasub 内部分类学的唯一维护面——模型配置页左侧菜单、批量添加校验、站点
// 推送规则的行序与默认行都以这里的目录为准。
defineOptions({ name: 'NaSubAdminChannelTypes' })
</script>
