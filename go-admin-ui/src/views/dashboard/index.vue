<template>
  <div class="dashboard-container">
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
