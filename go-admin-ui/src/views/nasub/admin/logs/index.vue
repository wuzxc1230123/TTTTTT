<template>
  <LogsPanel admin />
</template>

<script setup lang="ts">
import LogsPanel from '@/components/nasub/LogsPanel.vue'

// 后台入口：同一日志面板（渠道页同款 admin 标记）——归属过滤与归属/Token 列
// 仅后台展示，数据范围仍由后端 scope 决定。
defineOptions({ name: 'NaSubAdminLogs' })
</script>
