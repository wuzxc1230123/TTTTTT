<template>
  <PageContainer>
    <PortalKeysPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import PortalKeysPanel from '@/components/nasub/PortalKeysPanel.vue'

// 密钥管理（菜单 9600，NaSubPortalKeys）：工作台「渠道」目录下的提交
// 清单——自己及名下子供应商，供应商用户名可模糊筛选，后端限定可见域。
// name 与播种菜单一致，keep-alive 的 include
// 按路由名匹配组件名。
defineOptions({ name: 'NaSubPortalKeys' })
</script>
