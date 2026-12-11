<template>
  <div class="dashboard-container">
    <!-- 控制台 = 平台数据看板：worker 写好的平台级缓存包，页面只读缓存 -->
    <div class="board-header">
      <h2 class="board-title">{{ $t('dashboard.board.title') }}</h2>
      <p class="board-desc">{{ $t('dashboard.board.desc') }}</p>
    </div>
    <BoardPanel />
  </div>
</template>

<script setup lang="ts">
import BoardPanel from './board/BoardPanel.vue'

/**
 * The home page: the platform data board (classic mode). Its numbers come
 * from the backend's cached package (the worker syncs the sites on a timer;
 * the page only ever reads that cache), refreshed by a versioned poll inside
 * BoardPanel.
 */
defineOptions({ name: 'Dashboard' })
</script>

<style lang="scss" scoped>
.dashboard-container {
  padding: 16px;
}

// 工作台 Hero:把原有的标题区(模板与文案不动)着成浅色活力横幅。
// 品牌双色光斑 + 蓝图网格 + 底部波浪都画在 ::before/::after 与背景层,
// 标题文字用墨水压在浅面上,成为登录之后的第一块品牌面。
.board-header {
  position: relative;
  overflow: hidden;
  margin-bottom: 16px;
  padding: 28px 28px 24px;
  border-radius: var(--ga-radius-lg);
  background:
    radial-gradient(ellipse 55% 90% at 82% 10%, rgba(0, 169, 179, 0.16) 0%, transparent 70%),
    radial-gradient(ellipse 60% 120% at 15% 120%, rgba(62, 164, 236, 0.20) 0%, transparent 75%),
    linear-gradient(150deg, #eaf4fd 0%, #e7f7f7 100%);

  // 蓝图网格:同登录页,墨色细线,蒙版让左下角淡出,文字区保持干净
  &::before {
    content: '';
    position: absolute;
    inset: 0;
    background-image:
      linear-gradient(rgba(15, 30, 55, 0.05) 1px, transparent 1px),
      linear-gradient(90deg, rgba(15, 30, 55, 0.05) 1px, transparent 1px);
    background-size: 24px 24px;
    -webkit-mask-image: radial-gradient(ellipse at 80% 0%, #000 0%, transparent 70%);
    mask-image: radial-gradient(ellipse at 80% 0%, #000 0%, transparent 70%);
    pointer-events: none;
  }

  // 底部单层波浪(data-URI,静态):品牌青染色的形,登录页有动,工作台只留形
  &::after {
    content: '';
    position: absolute;
    left: 0;
    right: 0;
    bottom: 0;
    height: 48px;
    pointer-events: none;
    background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 1200 120' preserveAspectRatio='none'%3E%3Cpath d='M0,60 C150,110 350,10 600,60 C850,110 1050,10 1200,60 L1200,120 L0,120 Z' fill='%2300a9b3' fill-opacity='0.1'/%3E%3C/svg%3E");
    background-repeat: repeat-x;
    background-size: 1200px 100%;
  }

  .board-title {
    position: relative;
    z-index: 1;
    margin: 0 0 4px;
    font-size: 22px;
    font-weight: 700;
    letter-spacing: 0.5px;
    color: #1f2d3d;
  }

  .board-desc {
    position: relative;
    z-index: 1;
    margin: 0;
    color: rgba(15, 30, 55, 0.62);
    font-size: 13px;
  }
}
</style>
