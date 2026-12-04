<template>
  <PageContainer>
    <SuppliesPanel lost-only readonly />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import SuppliesPanel from '@/components/nasub/SuppliesPanel.vue'

// 失联渠道（菜单 9536，NaSubAdminLostChannels）：推送收敛管道的对账页。
// 布局与「上号」页（/nasub/admin/channels）同一个主表面板（SuppliesPanel），
// 两处差异：lost-only——列表只收「主表/子表/远端状态未收敛」的批次（后端
// lost 参数，与失联渠道对账同一把尺子）；readonly——主表整面只看（状态退
// 为标签、无测试/修改），点渠道名称进只读明细，同样没有操作。
defineOptions({ name: 'NaSubAdminLostChannels' })
</script>
