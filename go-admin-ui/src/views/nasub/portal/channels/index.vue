<template>
  <PageContainer>
    <SuppliesPanel :allow-detail="false" />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import SuppliesPanel from '@/components/nasub/SuppliesPanel.vue'

// 工作台「我的渠道」与后台「上号」页（/nasub/admin/channels）同一个主表
// 面板（SuppliesPanel）：同一套筛选/列/批次启停/测试/修改。与后台的差异：
// allow-detail=false——渠道名称不可点、不能进子表明细，只看主表汇总。
// 数据面由后端按 Caller 可见集划定——供应商=自己/家族，与管理页互不越界。
// 组件 name 与种子菜单一致（keep-alive 依赖）。
defineOptions({ name: 'NaSubPortalChannels' })
</script>
