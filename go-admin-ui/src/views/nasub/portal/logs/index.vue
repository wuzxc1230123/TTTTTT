<template>
  <LogsPanel />
</template>

<script setup lang="ts">
import LogsPanel from '@/components/nasub/LogsPanel.vue'

// 工作台入口：与后台入口渲染同一面板，keep-alive 名各自独立（设计 §5.2）。
defineOptions({ name: 'NaSubPortalLogs' })
</script>
