<template>
  <div class="dashboard-container">
    <!-- 看板对全部登录角色开放（供应商/总代/子供应商同样可看）。数据是
         worker 写好的平台级缓存包，desc 文案已向供应商说明这是全平台口
         径、名下数据要看结账记录，不会与工作台的账混淆。 -->
    <div class="board-header">
      <h2 class="board-title">{{ $t('dashboard.board.title') }}</h2>
      <p class="board-desc">
        {{ isPortal ? $t('dashboard.board.descPortal') : $t('dashboard.board.desc') }}
      </p>
    </div>
    <BoardPanel />
  </div>
</template>

<script setup lang="ts">
import BoardPanel from './board/BoardPanel.vue'
import { useUserStore } from '@/stores/user'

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

// 供应商（nasub_portal*）的看板是收窄视图：头部说明换成对应文案（与结账
// 记录页同一角色判断）。管理员仍是全平台口径的原文案。
const { roles } = useUserStore()
const isPortal = roles.some(r => r.startsWith('nasub_portal'))
</script>

<style lang="scss" scoped>
.dashboard-container {
  padding: 16px;
}

// 工作台 Hero:把原有的标题区(模板与文案不动)着成深海军蓝渐变横幅。
// 光斑 + 蓝图网格 + 底部波浪都画在 ::before/::after 与背景层,标题文字
// 用白阶压在暗面上,成为登录之后的第一块品牌面。
.board-header {
  position: relative;
  overflow: hidden;
  margin-bottom: 16px;
  padding: 28px 28px 24px;
  border-radius: var(--ga-radius-lg);
  background:
    radial-gradient(ellipse 55% 90% at 82% 10%, rgba(19, 194, 194, 0.20) 0%, transparent 70%),
    radial-gradient(ellipse 60% 120% at 15% 120%, rgba(22, 104, 220, 0.45) 0%, transparent 75%),
    linear-gradient(150deg, var(--ga-navy) 0%, var(--ga-navy-deep) 100%);

  // 蓝图网格:同登录页,蒙版让左下角淡出,文字区保持干净
  &::before {
    content: '';
    position: absolute;
    inset: 0;
    background-image:
      linear-gradient(rgba(255, 255, 255, 0.05) 1px, transparent 1px),
      linear-gradient(90deg, rgba(255, 255, 255, 0.05) 1px, transparent 1px);
    background-size: 24px 24px;
    -webkit-mask-image: radial-gradient(ellipse at 80% 0%, #000 0%, transparent 70%);
    mask-image: radial-gradient(ellipse at 80% 0%, #000 0%, transparent 70%);
    pointer-events: none;
  }

  // 底部单层波浪(data-URI,静态):登录页有动,工作台只留形
  &::after {
    content: '';
    position: absolute;
    left: 0;
    right: 0;
    bottom: 0;
    height: 48px;
    pointer-events: none;
    background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 1200 120' preserveAspectRatio='none'%3E%3Cpath d='M0,60 C150,110 350,10 600,60 C850,110 1050,10 1200,60 L1200,120 L0,120 Z' fill='%23ffffff' fill-opacity='0.08'/%3E%3C/svg%3E");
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
    color: #fff;
  }

  .board-desc {
    position: relative;
    z-index: 1;
    margin: 0;
    color: rgba(255, 255, 255, 0.65);
    font-size: 13px;
  }
}
</style>
