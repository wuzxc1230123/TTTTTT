<template>
  <PageContainer>
    <SettlementsPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import SettlementsPanel from '@/components/nasub/SettlementsPanel.vue'

// 结算记录（菜单 9594，NaSubPortalSettlements）：渠道目录下，工作台账号
// （供应商与子代理）各自看自己的日账单——worker 每天按天按模型从请求日
// 志出账，折扣取站点推送规则；可见面由服务端写死为调用者，本页只读（结
// 算动作在后台，账单只承载消耗，已结行带该次结算金额）。
defineOptions({ name: 'NaSubPortalSettlements' })
</script>
