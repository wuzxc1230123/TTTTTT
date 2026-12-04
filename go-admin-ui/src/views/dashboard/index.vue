<template>
  <div class="dashboard-container">
    <!-- 看板对全部登录角色开放（供应商/总代/子供应商同样可看）。数据是
         worker 写好的平台级缓存包，desc 文案已向供应商说明这是全平台口
         径、名下数据要看结账记录，不会与工作台的账混淆。 -->
    <div class="board-header">
      <h2 class="board-title">{{ $t('dashboard.board.title') }}</h2>
      <p class="board-desc">
        {{ $t('dashboard.board.desc') }}
      </p>
    </div>
    <BoardPanel />
  </div>
</template>

<script setup lang="ts">
import BoardPanel from './board/BoardPanel.vue'

/**
 * The home page: the platform data board (classic mode). The old welcome
 * page with per-role shortcuts is gone — the board is the whole page. Its
 * numbers come from the backend's cached package (the worker syncs the
 * sites on a timer; the page only ever reads that cache), refreshed by a
 * versioned poll inside BoardPanel.
 *
 * 看板对所有角色可见（含 nasub_portal / nasub_portal_master /
 * nasub_portal_sub）：后端 /board 已不挂 SupplierGuard，portal 角色的
 * Casbin 策略授了 GET；轮询不再持续失败。
 */
defineOptions({ name: 'Dashboard' })
</script>

<style lang="scss" scoped>
.dashboard-container {
  padding: 16px;
}

.board-header {
  margin-bottom: 12px;

  .board-title {
    margin: 0 0 4px;
    font-size: 20px;
    font-weight: 700;
  }

  .board-desc {
    margin: 0;
    color: #909399;
    font-size: 13px;
  }
}
</style>
