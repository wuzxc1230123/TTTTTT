<template>
  <PageContainer>
    <SuppliesPanel family-filter :allow-detail="false" />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import SuppliesPanel from '@/components/nasub/SuppliesPanel.vue'

// 工作台「我的渠道」与后台「渠道管理」页（/nasub/admin/channels）同一个
// 主表面板（SuppliesPanel）：同一套筛选/列/查看配置/批次启停/测试。
// 差异有三处——
//   · 数据面由后端按 Caller 可见集划定：供应商=自己，总代=自己+名下子
//     供应商（家族），与管理页互不越界；
//   · allow-detail=false：渠道明细（子表逐条渠道）只在管理端开放——工作台
//     批次名称不可点、不挂明细弹窗，只看主表汇总；批次配置照旧经「查看」
//     按钮的只读弹窗查阅；
//   · family-filter：总代搜索区多一个归属人下拉（自己/子供应商），可只看
//     单个子代理的批次；普通供应商不渲染。
// 组件 name 与种子菜单一致（keep-alive 依赖）。
defineOptions({ name: 'NaSubPortalChannels' })
</script>
