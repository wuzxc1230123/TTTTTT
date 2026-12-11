<template>
  <PageContainer>
    <AnomalyAlertsPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import AnomalyAlertsPanel from '@/components/nasub/AnomalyAlertsPanel.vue'

// 渠道预警（菜单 9680，NaSubAdminAnomalies）：worker 轮次写入的预警台账
// 页——一行 = 一个问题实例（指纹去重、复现涨次数、快照列定格、条件消失
// 自动销警）。与失联渠道页（/nasub/admin/lost-channels，live 对账）同源
// 互补：那边答「现在有什么不一致」，这里答「什么时候开始、复现多少次、
// 是否平息」。整面只读：台账由 worker 写入，处置手段在渠道管理页与密钥
// 管理页。
defineOptions({ name: 'NaSubAdminAnomalies' })
</script>
