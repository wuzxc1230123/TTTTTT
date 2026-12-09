<template>
  <PageContainer>
    <SubSupplierPortalPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import SubSupplierPortalPanel from '@/components/nasub/SubSupplierPortalPanel.vue'

// 子供应商（菜单 9652，NaSubPortalSubSuppliers）：工作台「渠道」目录下的
// 供应商自服务面——发展名下子账号（创建/编辑/启停），各账各结。name 与
// 播种菜单一致，keep-alive 的 include 按路由名匹配组件名。
defineOptions({ name: 'NaSubPortalSubSuppliers' })
</script>
