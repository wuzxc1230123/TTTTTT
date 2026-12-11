<template>
  <PageContainer>
    <LostChannelsPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import LostChannelsPanel from '@/components/nasub/LostChannelsPanel.vue'

// 失联渠道（菜单 9676，NaSubAdminLostChannels）：推送收敛管道的对账页。
// 布局与「渠道管理」页（/nasub/admin/channels）同族但独立面板：列表只收
// 「本地意图与站点现状未收敛」的渠道行（后端 LostSourceExpr 六类来源），
// 意图/站点现状分立两列、失联来源归因到行；整面只读无操作列——处置手段
// 在渠道管理页（行级启停）与密钥管理页（撤下/重推）。一切正常时这里是
// 空的，空态文案即口径。
defineOptions({ name: 'NaSubAdminLostChannels' })
</script>
