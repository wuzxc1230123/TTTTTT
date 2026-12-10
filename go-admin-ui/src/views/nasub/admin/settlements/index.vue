<template>
  <PageContainer>
    <SettlementOrdersPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import SettlementOrdersPanel from '@/components/nasub/SettlementOrdersPanel.vue'

// 结算记录（菜单 9651，NaSubAdminSettlements）：配置与运维目录下，只显示
// 已结算的数据——每行一次「结算」动作（供应商管理页勾选未结账单、按汇率
// 落单）的母表口径；行上「明细」弹窗查看全部明细（母表 + 关联账单 + 逐模
// 型子表），并可重新修改备注与汇率、结算金额。
defineOptions({ name: 'NaSubAdminSettlements' })
</script>
