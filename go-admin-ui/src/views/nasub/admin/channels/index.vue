<template>
  <PageContainer>
    <SuppliesPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import SuppliesPanel from '@/components/nasub/SuppliesPanel.vue'

// 管理端「上号」页改主表视图：一次上号提交一行（上传主表 + 子表渠道汇总），
// 点批次名称进子表渠道明细弹窗（渠道明细只在管理端开放；工作台同面板
// :allow-detail="false" 收掉），操作列另有查看配置（只读）与测试。
// 工作台 /portal/channels 也复用本面板（family-filter 供总代按子代理收窄，
// 数据面由后端按 Caller 划定）。组件 name 与种子菜单一致（keep-alive 依赖）。
defineOptions({ name: 'NaSubAdminChannels' })
</script>
