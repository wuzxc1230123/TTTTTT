<template>
  <PageContainer>
    <ModelConfigPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import ModelConfigPanel from '@/components/nasub/ModelConfigPanel.vue'

// 模型配置（菜单 9545，NaSubAdminModels）：配置与运维目录下，渠道类型 →
// 可选模型目录的维护面；目录数据供上号等场景提示哪些渠道可选哪些模型。
defineOptions({ name: 'NaSubAdminModels' })
</script>
