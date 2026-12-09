<template>
  <PageContainer>
    <SubSupplierPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import SubSupplierPanel from '@/components/nasub/SubSupplierPanel.vue'

// 子供应商管理（菜单 9564，NaSubAdminSubSuppliers）：配置与运维目录下，
// 全量口径——所有人的子供应商都列（含供应商在工作台创建的名下账号），
// 创建者一列标归属；编辑/启停覆盖全量，停用即拒登。
defineOptions({ name: 'NaSubAdminSubSuppliers' })
</script>
