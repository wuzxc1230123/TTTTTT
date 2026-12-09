<template>
  <PageContainer>
    <KeysPortalPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import KeysPortalPanel from '@/components/nasub/KeysPortalPanel.vue'

// 密钥管理（菜单 9600，NaSubPortalKeys）：工作台「渠道」目录下的家族
// 提交清单——供应商看自己 + 名下子供应商，子供应商只看自己的。name 与
// 播种菜单一致，keep-alive 的 include 按路由名匹配组件名。
defineOptions({ name: 'NaSubPortalKeys' })
</script>
