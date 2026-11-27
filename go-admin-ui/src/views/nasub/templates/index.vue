<template>
  <PageContainer>
    <!-- 薄包装：面板本体在 components/nasub/TemplatesPanel.vue，站点管理的
         「渠道模板」弹窗复用同一份（菜单已隐藏，此页仅作直连路由兜底） -->
    <TemplatesPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import TemplatesPanel from '@/components/nasub/TemplatesPanel.vue'

// Must match the menu_name the backend serves, or keep-alive silently misses
defineOptions({ name: 'NaSubTemplates' })
</script>
