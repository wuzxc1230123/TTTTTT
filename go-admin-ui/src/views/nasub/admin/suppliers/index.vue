<template>
  <PageContainer>
    <SupplierPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import SupplierPanel from '@/components/nasub/SupplierPanel.vue'

// 供应商管理（菜单 9580，NaSubAdminSuppliers）：配置与运维目录下，管理员
// 创建自己的后台登录账号——固定挂默认「供应商」角色、创建时必选折扣分组、
// 可登录、停用即拒登。
defineOptions({ name: 'NaSubAdminSuppliers' })
</script>
